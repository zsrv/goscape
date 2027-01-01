package developer

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"strconv"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/portallogin"
	"github.com/zsrv/goscape/pkg/ratelimit"
)

//go:embed templates static
var assetsFS embed.FS

// maxForm bounds a posted form. The longest field is an app's description.
const maxForm = 32 << 10

// site is the pages.
type site struct {
	cfg     Config
	log     *slog.Logger
	pages   map[string]*template.Template
	csp     string
	proxies []netip.Prefix
	rl      *ratelimit.Limiter
	portal  *portallogin.Client
	store   *store
	apis    []api
	// sameOrigin refuses what another site has a browser post here. The
	// token in the forms does as well, but the account portal hands that
	// token to every site that shares its login; this does not depend on
	// all of them being careful with it.
	sameOrigin *http.CrossOriginProtection
}

func newSite(cfg Config, store *store, log *slog.Logger) (*site, error) {
	proxies, err := clientip.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, err
	}
	s := &site{
		cfg: cfg, log: log,
		pages:      map[string]*template.Template{},
		csp:        portallogin.ContentSecurityPolicy(cfg.Portal.URL),
		proxies:    proxies,
		rl:         ratelimit.New(),
		portal:     portallogin.New(cfg.Portal),
		store:      store,
		sameOrigin: http.NewCrossOriginProtection(),
	}
	// Behind a proxy the request may not name the host the browser knows.
	if err := s.sameOrigin.AddTrustedOrigin(cfg.PublicURL); err != nil {
		return nil, err
	}
	if s.apis, err = catalogue(cfg.APIs, s.portal.Links("")); err != nil {
		return nil, err
	}
	files, err := fs.Glob(assetsFS, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	funcs := template.FuncMap{"day": day, "isoday": isoDay, "moment": moment, "isotime": isoTime, "num": grouped}
	for _, f := range files {
		t, err := template.New("").Funcs(funcs).ParseFS(assetsFS, "templates/base.html", f)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", f, err)
		}
		s.pages[path.Base(f)] = t
	}
	return s, nil
}

func (s *site) register(mux *http.ServeMux) {
	mux.Handle("GET /{$}", s.page(s.handleHome))
	mux.Handle("GET /static/", s.headers(cacheFor(time.Hour, http.FileServerFS(assetsFS))))
	mux.Handle("GET /", s.page(func(w http.ResponseWriter, r *http.Request) { s.problem(w, r, errNoPage) }))

	mux.Handle("POST /teams", s.member(s.handleCreateTeam))
	mux.Handle("GET /teams/{team}", s.member(s.handleTeam))
	mux.Handle("POST /teams/{team}/rename", s.member(s.handleRenameTeam))
	mux.Handle("POST /teams/{team}/delete", s.member(s.handleDeleteTeam))
	mux.Handle("POST /teams/{team}/invitations", s.member(s.handleCreateInvitation))
	mux.Handle("POST /teams/{team}/invitations/{invitation}/delete", s.member(s.handleRevokeInvitation))
	mux.Handle("POST /teams/{team}/members/{member}/role", s.member(s.handleSetRole))
	mux.Handle("POST /teams/{team}/members/{member}/delete", s.member(s.handleRemoveMember))
	mux.Handle("GET /invitations/{token}", s.member(s.handleInvitation))
	mux.Handle("POST /invitations/{token}", s.member(s.handleAcceptInvitation))

	mux.Handle("GET /teams/{team}/apps/new", s.member(s.handleNewApp))
	mux.Handle("POST /teams/{team}/apps", s.member(s.handleCreateApp))
	mux.Handle("GET /apps/{app}", s.member(s.handleApp))
	mux.Handle("GET /apps/{app}/edit", s.member(s.handleEditApp))
	mux.Handle("POST /apps/{app}/edit", s.member(s.handleUpdateApp))
	mux.Handle("POST /apps/{app}/delete", s.member(s.handleDeleteApp))
	mux.Handle("POST /apps/{app}/secrets", s.member(s.handleCreateSecret))
	mux.Handle("POST /apps/{app}/secrets/{secret}/delete", s.member(s.handleDeleteSecret))
	mux.Handle("POST /apps/{app}/addresses", s.member(s.handleAddAddress))
	mux.Handle("POST /apps/{app}/addresses/{address}/delete", s.member(s.handleDeleteAddress))
	mux.Handle("POST /apps/{app}/webhooks", s.member(s.handleCreateHook))
	mux.Handle("GET /apps/{app}/webhooks/{webhook}", s.member(s.handleHook))
	mux.Handle("POST /apps/{app}/webhooks/{webhook}/on", s.member(s.handleTurnOnHook))
	mux.Handle("POST /apps/{app}/webhooks/{webhook}/off", s.member(s.handleTurnOffHook))
	mux.Handle("POST /apps/{app}/webhooks/{webhook}/secret", s.member(s.handleRenewHookSecret))
	mux.Handle("POST /apps/{app}/webhooks/{webhook}/delete", s.member(s.handleDeleteHook))
	mux.Handle("GET /apps/{app}/usage", s.member(s.handleUsage))
	mux.Handle("POST /apps/{app}/access", s.member(s.handleAsk))
	mux.Handle("POST /apps/{app}/access/{request}/delete", s.member(s.handleWithdraw))

	mux.Handle("GET /apis", s.page(s.handleAPIs))
	mux.Handle("GET /apis/{api}", s.page(s.handleAPI))
	mux.Handle("GET /apis/{api}/openapi.yaml", s.page(s.handleDocument))

	mux.Handle("GET /admin", s.admin(s.handleAdmin))
	mux.Handle("POST /admin/requests/{request}", s.admin(s.handleDecide))
	mux.Handle("GET /admin/apis/{api}", s.admin(s.handleAdminAPI))
	mux.Handle("POST /admin/apis/{api}/deprecate", s.admin(s.handleDeprecate))
	mux.Handle("POST /admin/apis/{api}/end", s.admin(s.handleMoveEnding))
	mux.Handle("POST /admin/apis/{api}/retire", s.admin(s.handleRetire))
	mux.Handle("GET /admin/apps/{app}", s.admin(s.handleAdminApp))
	mux.Handle("POST /admin/apps/{app}/limit", s.admin(s.handleSetLimit))
	mux.Handle("POST /admin/apps/{app}/pause", s.admin(s.handlePause))
	mux.Handle("POST /admin/apps/{app}/resume", s.admin(s.handleResume))
}

func (s *site) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head := w.Header()
		head.Set("Content-Security-Policy", s.csp)
		head.Set("X-Content-Type-Options", "nosniff")
		// An invitation's address is all it takes to use it.
		head.Set("Referrer-Policy", "same-origin")
		h.ServeHTTP(w, r)
	})
}

func cacheFor(d time.Duration, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(int(d/time.Second)))
		h.ServeHTTP(w, r)
	})
}

type ctxKey struct{}

// who is the person logged in, nil when nobody is.
func who(r *http.Request) *portallogin.Session {
	sess, _ := r.Context().Value(ctxKey{}).(*portallogin.Session)
	return sess
}

// page wraps every page: the headers, the limit on how many of them one
// address asks for, and the question who is looking at it.
func (s *site) page(h http.HandlerFunc) http.Handler {
	return s.headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.RequestLimit > 0 && !s.rl.Allow(clientip.LimitKey(r, s.proxies), s.cfg.RequestLimit, time.Minute) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Too many requests. Wait a minute and try again.", http.StatusTooManyRequests)
			return
		}
		sess, err := s.portal.Session(r)
		if err != nil {
			if r.Context().Err() == nil {
				s.log.Error("nobody can use the developer portal", slog.Any("err", err))
			}
			s.problem(w, r, errPortal)
			return
		}
		if sess != nil {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, sess))
		}
		h(w, r)
	}))
}

var (
	errNoPage    = &refusal{http.StatusNotFound, "There is no page at this address."}
	errPortal    = &refusal{http.StatusServiceUnavailable, "The site cannot find out who is logged in right now. Try again in a moment."}
	errLoggedOut = &refusal{http.StatusForbidden, "You are not logged in any more, so nothing was done. Log in and try again."}
	errForm      = &refusal{http.StatusForbidden, "The form was not sent from this site, or you have logged in again since you opened it. Go back, reload the page and try again."}
	errTooLong   = &refusal{http.StatusBadRequest, "The form could not be read. It may be too long."}
)

// member wraps a page for people who are logged in and may use the portal,
// and every form.
func (s *site) member(h http.HandlerFunc) http.Handler {
	return s.page(func(w http.ResponseWriter, r *http.Request) {
		sess := who(r)
		post := r.Method == http.MethodPost
		switch {
		case sess == nil && post:
			s.problem(w, r, errLoggedOut)
			return
		case sess == nil:
			http.Redirect(w, r, s.portal.Links(s.here(r)).Login, http.StatusSeeOther)
			return
		}
		if post {
			r.Body = http.MaxBytesReader(w, r.Body, maxForm)
			if err := r.ParseForm(); err != nil {
				s.problem(w, r, errTooLong)
				return
			}
			if s.sameOrigin.Check(r) != nil || sess.CSRF == "" ||
				subtle.ConstantTimeCompare([]byte(r.PostForm.Get("csrf")), []byte(sess.CSRF)) != 1 {
				s.problem(w, r, errForm)
				return
			}
		}
		if m := missing(sess); m.Any() {
			s.render(w, r, http.StatusForbidden, "missing.html", m)
			return
		}
		h(w, r)
	})
}

// admin wraps the administrators' pages and forms. For everybody else they
// are not there, as in the account portal, whose administrators they are.
func (s *site) admin(h http.HandlerFunc) http.Handler {
	return s.member(func(w http.ResponseWriter, r *http.Request) {
		ok, err := s.store.isAdmin(r.Context(), who(r).AccountID)
		if err == nil && !ok {
			err = errNoPage
		}
		if err != nil {
			s.problem(w, r, err)
			return
		}
		h(w, r)
	})
}

// requirements is what somebody has to do before they can use the portal.
type requirements struct {
	Email, TwoFactor bool
}

func (m requirements) Any() bool { return m.Email || m.TwoFactor }

// missing says what sess still lacks. An app's credentials speak for the app,
// so getting at them takes more than a password: an authenticator app, as for
// everything else that asks for a second factor. A code by mail does not do.
func missing(sess *portallogin.Session) requirements {
	return requirements{Email: !sess.EmailVerified, TwoFactor: !sess.TwoFactorApp}
}

// here is the address of the page asked for, as the browser knows it.
func (s *site) here(r *http.Request) string {
	here := s.cfg.PublicURL + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		here += "?" + r.URL.RawQuery
	}
	return here
}

// pageData is what base.html and every page is given.
type pageData struct {
	Site   string
	Home   string               // the site's own address, where logging out leads
	Who    *portallogin.Session // nil for nobody
	Portal portallogin.Links
	APIs   []api
	Notice string
	Data   any
}

// notices are what a page says about what was just done. The address of the
// page has the key and never the words: a link must not be able to put words
// on a page here.
var notices = map[string]string{
	"team-created":       "The team is there. Register its first app, or invite people to it.",
	"team-renamed":       "The team has its new name.",
	"team-deleted":       "The team is deleted, with its apps and their secrets.",
	"team-joined":        "You are in the team now.",
	"team-left":          "You are not in the team any more.",
	"invitation-deleted": "The invitation is taken back. Its link does nothing any more.",
	"member-removed":     "They are not in the team any more. They may still know the secrets of its apps: replace those they had.",
	"role-changed":       "The role is changed.",
	"app-created":        "The app is registered. Create a secret for the environment you want to use.",
	"app-updated":        "The changes are saved.",
	"app-deleted":        "The app is deleted, with its secrets.",
	"secret-deleted":     "The secret is deleted. Software that still uses it is refused within seconds.",
	"address-added":      "Players can come back to the address now.",
	"address-deleted":    "The address is deleted. Players who are sent here with it see an error.",
	"webhook-off":        "The webhook is off, within seconds.",
	"webhook-deleted":    "The webhook is deleted. Nothing more is sent to its address.",
	"access-given":       "Your app has access. Use its production credentials.",
	"access-asked":       "An administrator will look at your request. The answer appears on this page.",
	"access-withdrawn":   "The request is taken back.",
	"request-approved":   "The request is approved. The app has access within seconds.",
	"request-declined":   "The request is declined. The team sees your answer on the app's page.",
	"limit-set":          "The limit is changed, within seconds.",
	"app-paused":         "The app is paused, within seconds. Its team sees the reason on its page.",
	"app-resumed":        "The app can go on, within seconds.",
	"api-deprecated":     "The version is deprecated. Its replies say so within seconds, and the leads of the teams that use it get a mail within the hour.",
	"ending-changed":     "The changes are saved. If the day is another one, the leads of the teams that use the version get a mail.",
	"api-retired":        "The version is retired. The access to it is deleted.",
}

// done leads to a page that says what was done.
func (s *site) done(w http.ResponseWriter, r *http.Request, to, notice string) {
	http.Redirect(w, r, to+"?done="+notice, http.StatusSeeOther)
}

// render writes a page. It is built whole before any of it is sent, so a
// template that fails is an error page and not half a page.
func (s *site) render(w http.ResponseWriter, r *http.Request, status int, page string, data any) {
	d := pageData{
		Site: s.cfg.Title, Home: s.cfg.PublicURL + "/", Who: who(r), Portal: s.portal.Links(s.here(r)), APIs: s.apis,
		Notice: notices[r.URL.Query().Get("done")], Data: data,
	}
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "base", d); err != nil {
		s.log.Error("render", slog.String("page", page), slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	head := w.Header()
	head.Set("Content-Type", "text/html; charset=utf-8")
	head.Add("Vary", "Cookie")
	// A page can have a secret on it, and every page says who is logged in.
	head.Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		s.log.Debug("write", slog.String("page", page), slog.Any("err", err))
	}
}

// problem is the page for a request that has no other: a refusal in its own
// words, any other error in none.
func (s *site) problem(w http.ResponseWriter, r *http.Request, err error) {
	ref := asRefusal(err)
	if ref == nil {
		if r.Context().Err() == nil {
			s.log.Error("request failed", slog.String("method", r.Method), slog.String("pattern", r.Pattern), slog.Any("err", err))
		}
		ref = &refusal{http.StatusInternalServerError, "Something went wrong on our side. Try again in a moment."}
	}
	title := "That did not work"
	switch ref.status {
	case http.StatusNotFound:
		title = "Not found"
	case http.StatusInternalServerError, http.StatusServiceUnavailable:
		title = "Something went wrong"
	}
	s.render(w, r, ref.status, "problem.html", struct{ Title, Text string }{title, ref.text})
}

// grouped is a number for people to read: 12,345.
func grouped(n any) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func day(t time.Time) string    { return t.UTC().Format("2 January 2006") }
func isoDay(t time.Time) string { return t.UTC().Format(time.DateOnly) }

// moment is for what is a matter of hours and not of days.
func moment(t time.Time) string  { return t.UTC().Format("2 January 2006, 15:04 UTC") }
func isoTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }
