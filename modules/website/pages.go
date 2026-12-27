package website

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/ratelimit"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

//go:embed templates static
var assetsFS embed.FS

const (
	frontPageNews = 3  // items with their first paragraph on the front page
	frontPageTop  = 10 // players in the front page's table
	newsPerPage   = 20
	boardPerPage  = 25
	// boardMaxPage bounds how deep the tables can be leafed through: a
	// page is found by counting past all the ones before it. The hiscores
	// API's cursor is the way to read a whole board.
	boardMaxPage = 400
)

// site is the pages.
type site struct {
	cfg     Config
	log     *slog.Logger
	pages   map[string]*template.Template
	csp     string
	proxies []netip.Prefix
	rl      *ratelimit.Limiter
	portal  *portalClient // nil on a site nobody logs in to
	news    *news
	online  *online
	scores  *hiscore.Store
	now     func() time.Time
}

func newSite(cfg Config, db *gamedb.DB, log *slog.Logger) (*site, error) {
	proxies, err := clientip.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	now := time.Now
	s := &site{
		cfg: cfg, log: log,
		pages:   map[string]*template.Template{},
		csp:     contentSecurityPolicy(cfg.Portal.URL),
		proxies: proxies,
		rl:      ratelimit.New(),
		portal:  newPortalClient(cfg.Portal, log),
		news:    newNews(cfg.NewsDir, log, now),
		online:  &online{db: db, profile: cfg.Profile, log: log, now: now},
		scores:  hiscore.NewStore(db),
		now:     now,
	}
	files, err := fs.Glob(assetsFS, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	funcs := template.FuncMap{"commas": commas, "day": day, "isoday": isoDay, "skillname": jstring.ToTitleCase}
	for _, f := range files {
		t, err := template.New("").Funcs(funcs).ParseFS(assetsFS, "templates/base.html", f)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f, err)
		}
		s.pages[path.Base(f)] = t
	}
	return s, nil
}

// contentSecurityPolicy lets a page load nothing from anywhere else. The one
// form that leaves the site is the portal's logout.
func contentSecurityPolicy(portal string) string {
	formAction := "'self'"
	if u, err := url.Parse(portal); err == nil && u.Host != "" {
		formAction += " " + u.Scheme + "://" + u.Host
	}
	return "default-src 'self'; form-action " + formAction + "; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"
}

func (s *site) register(mux *http.ServeMux) {
	mux.Handle("GET /{$}", s.page(s.handleHome))
	mux.Handle("GET /news", s.page(s.handleNews))
	mux.Handle("GET /news/{slug}", s.page(s.handleNewsItem))
	mux.Handle("GET /hiscores", s.page(s.handleBoard))
	mux.Handle("GET /hiscores/{skill}", s.page(s.handleBoard))
	mux.Handle("GET /hiscores/player", s.page(s.handlePlayerSearch))
	mux.Handle("GET /hiscores/player/{name}", s.page(s.handlePlayer))
	mux.Handle("GET /static/", s.headers(cacheFor(time.Hour, http.FileServerFS(assetsFS))))
	mux.Handle("GET /", s.page(s.handleNotFound))
}

func (s *site) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := w.Header()
		head.Set("Content-Security-Policy", s.csp)
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.ServeHTTP(w, r)
	})
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(d/time.Second)))
		h.ServeHTTP(w, r)
	})
}

// page wraps every page: the headers, and the limit on how many of them one
// address asks for. A page reads the database and, for somebody logged in,
// asks the portal.
func (s *site) page(h http.HandlerFunc) http.Handler {
	return s.headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.RequestLimit > 0 && !s.rl.Allow(clientip.From(r, s.proxies), s.cfg.RequestLimit, time.Minute) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Too many requests. Wait a minute and try again.", http.StatusTooManyRequests)
			return
		}
		h(w, r)
	}))
}

// pageData is what base.html and every page is given.
type pageData struct {
	Site    string
	PlayURL string
	Section string // which entry of the menu the page belongs to
	Visitor visitor
	Portal  *portalLinks // nil on a site nobody logs in to
	Here    string       // the page's own address, for the way back
	Data    any
}

// render writes a page. It is built whole before any of it is sent, so a
// template that fails is an error page and not half a page.
func (s *site) render(w http.ResponseWriter, r *http.Request, status int, page, section string, data any) {
	here := s.cfg.PublicURL + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		here += "?" + r.URL.RawQuery
	}
	d := pageData{
		Site: s.cfg.Title, PlayURL: s.cfg.PlayURL, Section: section,
		Visitor: s.portal.visitor(r), Here: here, Data: data,
	}
	if s.portal != nil {
		d.Portal = new(s.portal.links(here))
	}
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "base", d); err != nil {
		s.log.Error("render", slog.String("page", page), slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	head := w.Header()
	head.Set("Content-Type", "text/html; charset=utf-8")
	// The header of every page says who is logged in, so no page is one for
	// everybody, and one with a name in it is kept nowhere.
	head.Add("Vary", "Cookie")
	if d.Visitor.LoggedIn {
		head.Set("Cache-Control", "private, no-store")
	} else {
		head.Set("Cache-Control", "private, no-cache")
	}
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Debug("write", slog.String("page", page), slog.Any("err", err))
	}
}

// problem is the page for a request that has no other.
type problem struct {
	Title, Text string
}

func (s *site) notFound(w http.ResponseWriter, r *http.Request, section, text string) {
	s.render(w, r, http.StatusNotFound, "problem.html", section, problem{Title: "Not found", Text: text})
}

func (s *site) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.notFound(w, r, "", "There is no page at this address.")
}

func (s *site) internal(w http.ResponseWriter, r *http.Request, section, what string, err error) {
	if r.Context().Err() == nil {
		s.log.Error(what, slog.String("path", r.URL.Path), slog.Any("err", err))
	}
	s.render(w, r, http.StatusInternalServerError, "problem.html", section,
		problem{Title: "Something went wrong", Text: "This page cannot be shown right now. Try again in a moment."})
}

type homeData struct {
	News        []newsItem
	MoreNews    bool
	Worlds      []worldCount
	Players     int
	OnlineKnown bool
	Top         []boardRow
}

func (s *site) handleHome(w http.ResponseWriter, r *http.Request) {
	d := homeData{News: s.news.published()}
	if len(d.News) > frontPageNews {
		d.News, d.MoreNews = d.News[:frontPageNews], true
	}
	d.Worlds, d.OnlineKnown = s.online.counts(r.Context())
	for _, c := range d.Worlds {
		d.Players += c.Players
	}
	// The front page stands without its table.
	rows, err := s.scores.LeaderboardByOffset(r.Context(), s.cfg.Profile, 0, 0, frontPageTop, s.now())
	if err != nil && r.Context().Err() == nil {
		s.log.Error("front page hiscores", slog.Any("err", err))
	}
	d.Top = boardRows(rows)
	s.render(w, r, http.StatusOK, "home.html", "home", d)
}

type newsData struct {
	Items      []newsItem
	Prev, Next int // page numbers; 0 for none
}

func (s *site) handleNews(w http.ResponseWriter, r *http.Request) {
	items := s.news.published()
	page, ok := pageParam(r)
	from := (page - 1) * newsPerPage
	// The first page is there even without news to put on it.
	if !ok || page > 1 && from >= len(items) {
		s.notFound(w, r, "news", "There is no such page of news.")
		return
	}
	d := newsData{Items: items[from:min(from+newsPerPage, len(items))]}
	if page > 1 {
		d.Prev = page - 1
	}
	if from+newsPerPage < len(items) {
		d.Next = page + 1
	}
	s.render(w, r, http.StatusOK, "news.html", "news", d)
}

func (s *site) handleNewsItem(w http.ResponseWriter, r *http.Request) {
	it, ok := s.news.bySlug(r.PathValue("slug"))
	if !ok {
		s.notFound(w, r, "news", "There is no such news item.")
		return
	}
	s.render(w, r, http.StatusOK, "news_item.html", "news", it)
}

// boardRow is a line of a hiscores table.
type boardRow struct {
	Rank  int64
	Name  string
	Slug  string
	Level int
	XP    int64
}

func boardRows(rows []hiscore.Row) []boardRow {
	out := make([]boardRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, boardRow{
			Rank: r.Rank, Name: jstring.ToDisplayName(r.Username), Slug: r.Username,
			Level: r.Level, XP: wholeXP(r.ValueX10),
		})
	}
	return out
}

// wholeXP is stored experience, in tenths, as the game shows it.
func wholeXP(x10 int64) int64 { return x10 / 10 }

type boardData struct {
	Skill      string
	Skills     []hiscore.Skill
	Rows       []boardRow
	Page       int
	Prev, Next int // page numbers; 0 for none
}

func (s *site) handleBoard(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("skill")
	if name == "" {
		name = hiscore.SkillOverall
	}
	skill, ok := hiscore.SkillByName(name)
	if !ok {
		s.notFound(w, r, "hiscores", "There is no such skill.")
		return
	}
	page, ok := pageParam(r)
	if !ok || page > boardMaxPage {
		s.notFound(w, r, "hiscores", fmt.Sprintf("The tables here end at rank %s.", commas(boardMaxPage*boardPerPage)))
		return
	}
	// One more than the page holds says whether there is a next one.
	rows, err := s.scores.LeaderboardByOffset(r.Context(), s.cfg.Profile, skill.Type, (page-1)*boardPerPage, boardPerPage+1, s.now())
	if err != nil {
		s.internal(w, r, "hiscores", "hiscores table", err)
		return
	}
	d := boardData{Skill: skill.Name, Skills: hiscore.Skills(), Page: page}
	if page > 1 {
		d.Prev = page - 1
	}
	if len(rows) > boardPerPage {
		rows = rows[:boardPerPage]
		if page < boardMaxPage {
			d.Next = page + 1
		}
	}
	d.Rows = boardRows(rows)
	s.render(w, r, http.StatusOK, "hiscores.html", "hiscores", d)
}

// handlePlayerSearch sends the search form on to the player's own address.
func (s *site) handlePlayerSearch(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		http.Redirect(w, r, "/hiscores", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/hiscores/player/"+url.PathEscape(jstring.ToSafeName(name)), http.StatusSeeOther)
}

type playerData struct {
	Name    string
	Overall *playerRow
	Skills  []playerRow
}

// playerRow is a player's place in one skill. Rank 0 is no place: a skill is
// ranked from level 15 on.
type playerRow struct {
	Skill string
	Rank  int64
	Level int
	XP    int64
}

func (s *site) handlePlayer(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	acct, err := s.scores.LookupAccountByName(r.Context(), jstring.ToSafeName(r.PathValue("name")), now)
	if errors.Is(err, hiscore.ErrNotFound) {
		// The same words for a name nobody has and one that is not shown.
		s.notFound(w, r, "hiscores", "There is no player of that name in the hiscores.")
		return
	}
	if err != nil {
		s.internal(w, r, "hiscores", "look up a player", err)
		return
	}
	card, err := s.scores.PlayerCard(r.Context(), s.cfg.Profile, acct.ID, now)
	if err != nil {
		s.internal(w, r, "hiscores", "a player's hiscores", err)
		return
	}
	if card.Overall == nil && len(card.Skills) == 0 {
		s.notFound(w, r, "hiscores", "There is no player of that name in the hiscores.")
		return
	}
	d := playerData{Name: jstring.ToDisplayName(acct.Username)}
	if card.Overall != nil {
		d.Overall = new(playerRowOf(hiscore.SkillOverall, *card.Overall))
	}
	byType := make(map[int]hiscore.Entry, len(card.Skills))
	for _, e := range card.Skills {
		byType[e.Type] = e
	}
	for _, sk := range hiscore.Skills() {
		row := playerRow{Skill: sk.Name}
		if e, ok := byType[sk.Type]; ok {
			row = playerRowOf(sk.Name, e)
		}
		d.Skills = append(d.Skills, row)
	}
	s.render(w, r, http.StatusOK, "player.html", "hiscores", d)
}

func playerRowOf(skill string, e hiscore.Entry) playerRow {
	return playerRow{Skill: skill, Rank: e.Rank, Level: e.Level, XP: wholeXP(e.ValueX10)}
}

// pageParam is the page a list is asked for, from 1. ok is false for
// anything that is not a page number.
func pageParam(r *http.Request) (page int, ok bool) {
	raw := r.URL.Query().Get("page")
	if raw == "" {
		return 1, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 1_000_000 {
		return 0, false
	}
	return n, true
}

// commas writes a number with a comma between thousands.
func commas(n any) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func day(t time.Time) string    { return t.Format("2 January 2006") }
func isoDay(t time.Time) string { return t.Format(time.DateOnly) }
