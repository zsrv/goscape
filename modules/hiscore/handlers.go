package hiscore

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/middleware"
	"github.com/zsrv/goscape/pkg/problem"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// openAPISpec is the OpenAPI description of this API, served as it is at
// /v1/openapi.yaml. openapi_test.go holds it to the handlers: every route
// here is in it, and what the handlers answer validates against its schemas.
//
//go:embed openapi.yaml
var openAPISpec []byte

// OpenAPI is that description, for the developer portal to show.
func OpenAPI() []byte { return slices.Clone(openAPISpec) }

// Error codes (problem.Details.Code). These are part of the public contract,
// and so are the ones about a token, which are pkg/apiaccess's.
const (
	codeEndpointNotFound = "EndpointNotFound"
	codePlayerNotFound   = "PlayerNotFound"
	codeSkillNotFound    = "SkillNotFound"
	codeInvalidParameter = "InvalidParameter"
	codeRateLimited      = apiaccess.CodeRateLimited
	codeInternalError    = "InternalError"
)

// The details that more than one place answers with.
const (
	detailPlayerNotFound = "No player of that id or name has a standing to show."
	detailInternalError  = "The server failed to answer. Try again later."
)

// api holds the HTTP surface. now is injectable so tests can freeze the
// clock that drives the visibility filter and the limiter. It must
// always yield UTC: modernc.org/sqlite serializes time.Time via
// t.String() with no zone conversion, so a non-UTC clock would corrupt
// every comparison against stored (UTC) timestamps.
type api struct {
	cfg       Config
	env       apiaccess.Environment
	store     *Store
	sourceIPs *middleware.SourceIPExtractor
	limiter   *backstop       // for callers without a token
	gate      *apiaccess.Gate // for registered software
	metrics   *apiaccess.Metrics
	now       func() time.Time
	log       *slog.Logger
}

func newAPI(cfg Config, store *Store, log *slog.Logger) (*api, error) {
	// Always construct the extractor: with header and regex both blank
	// it uses dskit's built-in Forwarded / X-Real-IP / X-Forwarded-For
	// chain, which is the default and is what a gateway populates.
	// NewSourceIPs only errors when exactly one of the pair is set.
	sourceIPs, err := middleware.NewSourceIPs(
		cfg.Server.LogSourceIPsHeader, cfg.Server.LogSourceIPsRegex, cfg.Server.LogSourceIPsFull)
	if err != nil {
		return nil, fmt.Errorf("hiscore: source IP extractor: %w", err)
	}
	m, err := apiaccess.NewMetrics(cfg.Meter, "hiscores")
	if err != nil {
		return nil, fmt.Errorf("hiscore: metrics: %w", err)
	}
	return &api{
		cfg:       cfg,
		env:       apiaccess.Production,
		store:     store,
		sourceIPs: sourceIPs,
		limiter:   newBackstop(cfg.BackstopRate),
		gate:      apiaccess.NewGate(store.db, apiaccess.HiscoresV1, cfg.SharedAppRate, log),
		metrics:   m,
		now:       func() time.Time { return time.Now().UTC() },
		log:       log,
	}, nil
}

// testEnvironment is the same API over store, which has made-up players in
// it (madeup.go). It has an address of its own, testPrefix: were it told
// apart by the token alone, a cache in front of the API could answer one
// environment with what it kept from the other.
func (a *api) testEnvironment(store *Store) *api {
	t := *a
	t.env, t.store = apiaccess.Test, store
	return &t
}

const testPrefix = "/test"

// register wires the routes. Every route goes through guard, which decides
// whether the caller may ask.
func (a *api) register(mux *http.ServeMux) {
	prefix := ""
	if a.env == apiaccess.Test {
		prefix = testPrefix
	}
	mux.HandleFunc("GET "+prefix+"/v1/skills", a.guard(a.handleSkills))
	mux.HandleFunc("GET "+prefix+"/v1/players/{player}", a.guard(a.handlePlayer))
	mux.HandleFunc("GET "+prefix+"/v1/leaderboards/{skill}", a.guard(a.handleLeaderboard))
	mux.HandleFunc("GET "+prefix+"/v1/openapi.yaml", a.guard(a.handleOpenAPI))
	// A catch-all so unmatched paths get the JSON error shape rather
	// than net/http's text 404.
	mux.HandleFunc(prefix+"/", a.guard(func(w http.ResponseWriter, r *http.Request) {
		a.writeError(w, http.StatusNotFound, codeEndpointNotFound,
			"There is nothing to GET at this address. /v1/openapi.yaml describes what there is.")
	}))
}

// identify resolves the caller for logging and limiter keying.
func (a *api) identify(r *http.Request) caller {
	c := consumerFromHeaders(r, a.cfg.TrustGatewayHeaders)
	c.IP = a.clientIP(r)
	if app, ok := r.Context().Value(appKey{}).(*apiaccess.App); ok {
		c.App = app.ID
	}
	return c
}

// appKey is the context key of the app a request comes from.
type appKey struct{}

// clientIP prefers the configured proxy header (dskit's extractor,
// which is how the real client IP is recovered from behind a gateway)
// and falls back to the socket peer.
func (a *api) clientIP(r *http.Request) string {
	if a.sourceIPs != nil {
		if ip := a.sourceIPs.Get(r); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// guard lets a request through to h, or answers it. Software that shows a
// token has a limit of its own. The API is public, so it can also be used
// without one, by addresses that keep to a lower limit. A token that is no
// good is refused, and not taken for none: whoever sends it wants to know.
//
// Every reply says when this version of the API ends, once that is decided,
// and from then on it is all that there is to say.
func (a *api) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := a.identify(r)
		over := a.gate.Announce(r.Context(), w.Header())
		token, registered := apiaccess.Bearer(r)
		if !registered {
			if over != nil {
				a.metrics.Request(r.Context(), a.env, false, false)
				a.refuse(w, over)
				return
			}
			ok := a.limiter.allow(c.limiterKey(), a.now())
			a.metrics.Request(r.Context(), a.env, false, ok)
			if !ok {
				a.log.Warn("hiscore: rate limited", callerAttrs(c)...)
				w.Header().Set("Retry-After", "60")
				a.writeError(w, http.StatusTooManyRequests, codeRateLimited,
					"Too many requests. Wait as many seconds as the Retry-After header says.")
				return
			}
			h(w, r)
			return
		}
		app, err := a.gate.Admit(r.Context(), token, a.env, func() bool {
			return a.limiter.allow(c.addressKey(), a.now())
		})
		if refusal, ok := errors.AsType[*apiaccess.Refusal](err); ok {
			a.metrics.Request(r.Context(), a.env, true, false)
			a.log.Debug("hiscore: app refused", append(callerAttrs(c), slog.String("code", refusal.Code))...)
			a.refuse(w, refusal)
			return
		}
		if err != nil {
			a.internal(w, r, "admit app", err)
			return
		}
		a.metrics.Request(r.Context(), a.env, true, true)
		h(w, r.WithContext(context.WithValue(r.Context(), appKey{}, app)))
	}
}

// handleOpenAPI serves the API's own description.
func (a *api) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/yaml; charset=utf-8")
	h.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(a.cfg.CacheMaxAge.Seconds())))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(a.gate.Ending(r.Context()).Document(openAPISpec)); err != nil {
		a.log.Debug("hiscore: writing response", slog.Any("err", err))
	}
}

func (a *api) handleSkills(w http.ResponseWriter, r *http.Request) {
	a.writeJSON(w, r, struct {
		Skills []Skill `json:"skills"`
	}{Skills: Skills()}, time.Time{})
}

// writeJSON encodes v, sets caching headers, and honours If-None-Match.
// lastMod is written as Last-Modified when non-zero; build-static
// responses pass the zero time and carry an ETag only.
func (a *api) writeJSON(w http.ResponseWriter, r *http.Request, v any, lastMod time.Time) {
	body, err := json.Marshal(v)
	if err != nil {
		a.log.Error("hiscore: encoding response", slog.Any("err", err))
		a.writeError(w, http.StatusInternalServerError, codeInternalError, detailInternalError)
		return
	}

	sum := sha256.Sum256(body)
	etag := `"` + base64.RawURLEncoding.EncodeToString(sum[:16]) + `"`

	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("ETag", etag)
	h.Set("Cache-Control", "public, max-age="+strconv.Itoa(int(a.cfg.CacheMaxAge.Seconds())))
	if !lastMod.IsZero() {
		h.Set("Last-Modified", lastMod.UTC().Format(http.TimeFormat))
	}

	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		a.log.Debug("hiscore: writing response", slog.Any("err", err))
	}
}

func (a *api) refuse(w http.ResponseWriter, r *apiaccess.Refusal) {
	if err := r.Write(w); err != nil {
		a.log.Debug("hiscore: writing error response", slog.Any("err", err))
	}
}

func (a *api) writeError(w http.ResponseWriter, status int, code, detail string) {
	if err := problem.Write(w, problem.New(status, code, detail)); err != nil {
		a.log.Debug("hiscore: writing error response", slog.Any("err", err))
	}
}

// player is how a response names a character, everywhere it names one. ID is
// for software to remember them by (account.public_id): a name may change.
type player struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// skillEntry is one row of a player card. Pointer fields are null in
// JSON when the player has no row for that stat — the write path
// exports a stat only at base level >= 15, so a card is deliberately
// sparse. Every enabled stat is still listed, so a consumer can render
// a fixed table without special-casing absence.
type skillEntry struct {
	Type      int        `json:"type"`
	Name      string     `json:"name"`
	Ranked    bool       `json:"ranked"`
	Rank      *int64     `json:"rank"`
	Level     *int       `json:"level"`
	XP        *int64     `json:"xp"`
	UpdatedAt *time.Time `json:"updatedAt"`
}

type playerResponse struct {
	Player  player       `json:"player"`
	Profile string       `json:"profile"`
	Overall *skillEntry  `json:"overall"`
	Skills  []skillEntry `json:"skills"`
}

// wholeXP converts the stored fixed-point tenths to whole XP. This is
// the ONLY place the x10 representation is divided out.
func wholeXP(valueX10 int64) int64 { return valueX10 / 10 }

// lookup finds the character a path names, by id or by name. The two cannot
// be confused: an id is longer than any name can be.
func (a *api) lookup(r *http.Request, idOrName string, now time.Time) (Account, error) {
	if id, err := uuid.Parse(idOrName); err == nil {
		return a.store.LookupAccountByPublicID(r.Context(), id.String(), now)
	}
	safeName := jstring.ToSafeName(idOrName)
	if safeName == "" {
		return Account{}, ErrNotFound
	}
	return a.store.LookupAccountByName(r.Context(), safeName, now)
}

func (a *api) handlePlayer(w http.ResponseWriter, r *http.Request) {
	profile := a.profileParam(r)
	now := a.now()
	acct, err := a.lookup(r, r.PathValue("player"), now)
	if errors.Is(err, ErrNotFound) {
		a.writeError(w, http.StatusNotFound, codePlayerNotFound, detailPlayerNotFound)
		return
	}
	if err != nil {
		a.internal(w, r, "lookup account", err)
		return
	}

	card, err := a.store.PlayerCard(r.Context(), profile, acct.ID, now)
	if err != nil {
		a.internal(w, r, "player card", err)
		return
	}
	// A visible account that has never been exported is reported the
	// same as an unknown one: there is no standing to show.
	if card.Overall == nil && len(card.Skills) == 0 {
		a.writeError(w, http.StatusNotFound, codePlayerNotFound, detailPlayerNotFound)
		return
	}

	byType := make(map[int]Entry, len(card.Skills))
	var newest time.Time
	for _, e := range card.Skills {
		byType[e.Type] = e
		if e.UpdatedAt.After(newest) {
			newest = e.UpdatedAt
		}
	}

	resp := playerResponse{
		Player:  player{ID: acct.PublicID, Name: jstring.ToDisplayName(acct.Username)},
		Profile: profile,
		Skills:  make([]skillEntry, 0, len(Skills())),
	}
	if card.Overall != nil {
		e := entryToJSON(0, SkillOverall, *card.Overall)
		resp.Overall = &e
		if card.Overall.UpdatedAt.After(newest) {
			newest = card.Overall.UpdatedAt
		}
	}
	for _, s := range Skills() {
		if e, ok := byType[s.Type]; ok {
			resp.Skills = append(resp.Skills, entryToJSON(s.Type, s.Name, e))
			continue
		}
		resp.Skills = append(resp.Skills, skillEntry{Type: s.Type, Name: s.Name, Ranked: false})
	}

	a.writeJSON(w, r, resp, newest)
}

func entryToJSON(typ int, name string, e Entry) skillEntry {
	rank, level, xp, at := e.Rank, e.Level, wholeXP(e.ValueX10), e.UpdatedAt
	return skillEntry{
		Type: typ, Name: name, Ranked: true,
		Rank: &rank, Level: &level, XP: &xp, UpdatedAt: &at,
	}
}

// profileParam returns the requested profile, defaulting to config.
func (a *api) profileParam(r *http.Request) string {
	if p := r.URL.Query().Get("profile"); p != "" {
		return p
	}
	return a.cfg.Profile
}

// internal logs the real cause and returns an opaque 500. Callers never
// see SQL, table names, or account ids. The caller's identity is logged
// alongside the error — see callerAttrs — since an internal-error spike
// tied to one consumer or IP is the diagnostic case this exists for.
func (a *api) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	attrs := append([]any{slog.Any("err", err)}, callerAttrs(a.identify(r))...)
	a.log.Error("hiscore: "+what, attrs...)
	a.writeError(w, http.StatusInternalServerError, codeInternalError, detailInternalError)
}

type boardEntry struct {
	Rank      int64     `json:"rank"`
	Player    player    `json:"player"`
	Level     int       `json:"level"`
	XP        int64     `json:"xp"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type leaderboardResponse struct {
	Skill   string       `json:"skill"`
	Profile string       `json:"profile"`
	Entries []boardEntry `json:"entries"`
	// NextCursor is empty when the page reached the end of the board.
	// Bulk readers should follow it rather than incrementing offset:
	// OFFSET is O(offset), so an offset walk of the whole board is
	// quadratic while a cursor walk is linear.
	NextCursor string `json:"nextCursor"`
}

func (a *api) handleLeaderboard(w http.ResponseWriter, r *http.Request) {
	skill, ok := SkillByName(r.PathValue("skill"))
	if !ok {
		a.writeError(w, http.StatusNotFound, codeSkillNotFound,
			"There is no board of that name. /v1/skills lists the names; overall is one too.")
		return
	}

	q := r.URL.Query()
	profile := a.profileParam(r)

	limit, err := a.intParam(q, "limit", a.cfg.DefaultLimit)
	if err != nil || limit < 1 || limit > a.cfg.MaxLimit {
		a.writeError(w, http.StatusBadRequest, codeInvalidParameter,
			fmt.Sprintf("limit must be a whole number from 1 to %d.", a.cfg.MaxLimit))
		return
	}

	rawCursor := q.Get("cursor")
	// Presence, not value: an offset param supplied but left empty is
	// still "supplied" for the mutual-exclusivity check, even though
	// intParam (matching profileParam's convention) treats an empty
	// value as absent when actually parsing it below. This is
	// deliberate — ?offset=&cursor=... is ambiguous about which mode
	// the caller wants, and rejecting it is safer than silently
	// guessing which one they meant.
	hasOffset := q.Has("offset")
	if rawCursor != "" && hasOffset {
		a.writeError(w, http.StatusBadRequest, codeInvalidParameter,
			"Send offset or cursor, not both.")
		return
	}

	now := a.now()
	var rows []Row

	if rawCursor != "" {
		cur, cerr := DecodeCursor(rawCursor)
		if cerr != nil {
			a.writeError(w, http.StatusBadRequest, codeInvalidParameter, "cursor must be the nextCursor of an earlier page, unchanged. Start again without it.")
			return
		}
		rows, err = a.store.LeaderboardByCursor(r.Context(), profile, skill.Type, cur, limit, now)
	} else {
		offset, oerr := a.intParam(q, "offset", 0)
		if oerr != nil || offset < 0 {
			a.writeError(w, http.StatusBadRequest, codeInvalidParameter,
				"offset must be a whole number, 0 or more.")
			return
		}
		// Overflow-free form of offset+limit > LeaderboardMaxRank: both
		// operands are already bounded (limit <= a.cfg.MaxLimit, offset
		// >= 0), so offset+limit itself is never computed and cannot
		// wrap past math.MaxInt64 into a falsely-passing negative.
		if offset > a.cfg.LeaderboardMaxRank-limit {
			a.writeError(w, http.StatusBadRequest, codeInvalidParameter,
				fmt.Sprintf("offset and limit together must not exceed %d. Page with cursor to read further.",
					a.cfg.LeaderboardMaxRank))
			return
		}
		rows, err = a.store.LeaderboardByOffset(r.Context(), profile, skill.Type, offset, limit, now)
	}
	if err != nil {
		a.internal(w, r, "leaderboard", err)
		return
	}

	resp := leaderboardResponse{
		Skill:   skill.Name,
		Profile: profile,
		Entries: make([]boardEntry, 0, len(rows)),
	}
	var newest time.Time
	for _, row := range rows {
		resp.Entries = append(resp.Entries, boardEntry{
			Rank:      row.Rank,
			Player:    player{ID: row.PublicID, Name: jstring.ToDisplayName(row.Username)},
			Level:     row.Level,
			XP:        wholeXP(row.ValueX10),
			UpdatedAt: row.UpdatedAt,
		})
		if row.UpdatedAt.After(newest) {
			newest = row.UpdatedAt
		}
	}

	// A short page means the board is exhausted; only hand out a cursor
	// when there is plausibly more to read.
	if len(rows) == limit {
		last := rows[len(rows)-1]
		resp.NextCursor = Cursor{
			ValueX10:  last.ValueX10,
			UpdatedAt: last.UpdatedAt,
			PlayerID:  last.PublicID,
			Rank:      last.Rank + 1,
		}.Encode()
	}

	a.writeJSON(w, r, resp, newest)
}

// intParam parses an optional integer query parameter. A present but
// empty value is treated as absent.
func (a *api) intParam(q url.Values, name string, def int) (int, error) {
	raw := q.Get(name)
	if raw == "" {
		return def, nil
	}
	return strconv.Atoi(raw)
}
