package account

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const sessionCookieName = "goscape_session"

type ctxKey int

const ctxKeyAccount ctxKey = 0

// ctxAccount returns the logged-in account attached by the middleware,
// or nil.
func ctxAccount(r *http.Request) *PortalAccount {
	a, _ := r.Context().Value(ctxKeyAccount).(*PortalAccount)
	return a
}

// csrfToken derives the per-session CSRF token from the RAW session
// cookie value: hex(sha256("goscape-csrf|" + raw)). Stateless and
// session-bound — the server never stores it, and it is worthless
// without the (HttpOnly) session cookie it is derived from.
func csrfToken(rawSessionToken string) string {
	sum := sha256.Sum256([]byte("goscape-csrf|" + rawSessionToken))
	return hex.EncodeToString(sum[:])
}

// public loads the session account (if any) into the request context.
// It deliberately does NOT enforce CSRF: every other middleware is built
// on top of it, and a 403 here would fire before admin()'s group check
// could answer 404 — advertising the existence of an admin-only route to
// any anonymous POST. Public forms opt into CSRF via publicForm();
// authed() and admin() call requireCSRF themselves, after their own
// authorisation decision.
func (p *portal) public(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sessionCookieName); err == nil {
			acct, err := p.store.SessionAccount(r.Context(), HashToken(c.Value), p.cfg.Session)
			switch {
			case err == nil && acct.Status == StatusActive:
				r = r.WithContext(context.WithValue(r.Context(), ctxKeyAccount, acct))
			case err == nil:
				// Disabled account with a live cookie: kill the session.
				_ = p.store.DeleteSession(r.Context(), HashToken(c.Value))
				p.clearSessionCookie(w)
			case errors.Is(err, ErrNotFound):
				p.clearSessionCookie(w)
			default:
				p.log.Error("session load failed", slog.Any("err", err))
			}
		}
		h(w, r)
	}
}

// publicForm is public() plus CSRF: the wrapper for anonymous
// state-changing forms (/register, /login, /forgot-password,
// /reset-password, /verify-email), whose token comes from the
// double-submit cookie render() seeds on the GET form page. Their GET
// siblings stay on plain public().
func (p *portal) publicForm(h http.HandlerFunc) http.HandlerFunc {
	return p.public(func(w http.ResponseWriter, r *http.Request) {
		if !requireCSRF(w, r) {
			return
		}
		h(w, r)
	})
}

const csrfCookieName = "goscape_csrf"

// ensureCSRFCookie returns the anonymous double-submit token for this
// browser, minting and setting the cookie when absent. Used by render()
// for anonymous pages so every public form carries a token the server
// can check against a cookie a cross-site attacker cannot read.
func (p *portal) ensureCSRFCookie(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	raw, err := NewRawToken()
	if err != nil {
		p.log.Error("csrf token mint failed", slog.Any("err", err))
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookieName, Value: raw, Path: "/", MaxAge: 24 * 60 * 60,
		HttpOnly: true, Secure: strings.HasPrefix(p.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode,
	})
	return raw
}

// requireCSRF checks the CSRF token on state-changing methods, writing a
// 403 and returning false if it is missing or wrong. GET/HEAD are exempt.
// Logged-in browsers prove the token is derived from their HttpOnly
// session cookie; anonymous browsers (SEC1 M-8: /login, /register,
// /forgot-password, /reset-password) prove it matches the HttpOnly
// double-submit cookie render() seeded on the form page.
func requireCSRF(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	var want string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		want = csrfToken(c.Value)
	} else if c, err := r.Cookie(csrfCookieName); err == nil {
		want = c.Value
	}
	if want == "" || subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(want)) != 1 {
		http.Error(w, "invalid csrf token", http.StatusForbidden)
		return false
	}
	return true
}

// authed requires a logged-in account and enforces CSRF on
// state-changing methods.
func (p *portal) authed(h http.HandlerFunc) http.HandlerFunc {
	return p.public(func(w http.ResponseWriter, r *http.Request) {
		if ctxAccount(r) == nil {
			http.Redirect(w, r, "/login?msg=Please+log+in", http.StatusFound)
			return
		}
		if !requireCSRF(w, r) {
			return
		}
		h(w, r)
	})
}

// admin is admin-group membership + CSRF. Anyone who isn't an admin —
// including anonymous visitors — gets 404 rather than the 302 that
// authed() would give a logged-out user: the admin surface itself is
// not advertised. NOTE: this deliberately does not wrap authed(),
// whose login-redirect would leak the existence of an admin-only route
// to anonymous requests before the group check ever runs. For the same
// reason the CSRF check runs AFTER the group check, and public() (which
// runs before both) does not check at all — a 403 ahead of the 404
// would leak just as loudly.
func (p *portal) admin(h http.HandlerFunc) http.HandlerFunc {
	return p.public(func(w http.ResponseWriter, r *http.Request) {
		acct := ctxAccount(r)
		isAdmin := false
		if acct != nil {
			ok, err := p.store.IsGroupMember(r.Context(), GroupAdmin, acct.ID)
			if err != nil {
				p.log.Error("admin check failed", slog.Any("err", err))
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			isAdmin = ok
		}
		if !isAdmin {
			http.NotFound(w, r)
			return
		}
		if p.cfg.TwoFactor.AdminRequired {
			on, err := p.store.TwoFactorEnabled(r.Context(), acct.ID)
			if err != nil {
				p.log.Error("admin two-factor check failed", slog.Any("err", err))
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			if !on {
				http.Redirect(w, r, "/settings/2fa?msg="+url.QueryEscape("The admin pages need two-factor login. Turn it on here first."), http.StatusSeeOther)
				return
			}
		}
		if !requireCSRF(w, r) {
			return
		}
		h(w, r)
	})
}

// sessionCookie builds the session cookie for domain; "" is the portal's
// own host and nothing else.
func (p *portal) sessionCookie(value string, maxAge int, domain string) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		Domain:   domain,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   strings.HasPrefix(p.cfg.PublicURL, "https://"),
		SameSite: http.SameSiteLaxMode,
	}
}

// A cookie set for the portal's host alone and one set for a domain are two
// cookies of one name, and a browser that holds both sends both, the older
// first. So with session.cookie_domain set, setting the cookie also removes
// a host-only one left from before the setting, and clearing clears both.

func (p *portal) setSessionCookie(w http.ResponseWriter, raw string) {
	domain := p.cfg.Session.CookieDomain
	if domain != "" {
		http.SetCookie(w, p.sessionCookie("", -1, ""))
	}
	http.SetCookie(w, p.sessionCookie(raw, int(p.cfg.Session.AbsoluteTTL/time.Second), domain))
}

func (p *portal) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, p.sessionCookie("", -1, ""))
	if domain := p.cfg.Session.CookieDomain; domain != "" {
		http.SetCookie(w, p.sessionCookie("", -1, domain))
	}
}

// rateLimiter is a fixed-window in-memory counter: cheap, per-process,
// good enough for portal abuse control (spec: in-memory token buckets).
type rateLimiter struct {
	mu      sync.Mutex
	windows map[string]*rlWindow
}

type rlWindow struct {
	start  time.Time
	count  int
	window time.Duration // the window duration this entry was created with, for eviction
}

// rlEvictionThreshold bounds rateLimiter.windows: keys come from
// attacker-controlled input (IP/email on anonymous endpoints like
// /login and /register), so without a bound a sustained flood of
// distinct keys grows the map without limit. Once the map reaches this
// size, allow() sweeps every entry whose own window has already
// expired before proceeding — cheap relative to the flood that would
// be needed to keep the map above the threshold.
const rlEvictionThreshold = 4096

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: make(map[string]*rlWindow)}
}

// forget drops a key's count: the limits on wrong codes count the wrong
// ones in a row, so a right one clears them.
func (rl *rateLimiter) forget(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.windows, key)
}

func (rl *rateLimiter) allow(key string, limit int, window time.Duration) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	if len(rl.windows) >= rlEvictionThreshold {
		for k, w := range rl.windows {
			if now.Sub(w.start) >= w.window {
				delete(rl.windows, k)
			}
		}
	}
	w, ok := rl.windows[key]
	if !ok || now.Sub(w.start) >= window {
		rl.windows[key] = &rlWindow{start: now, count: 1, window: window}
		return true
	}
	w.count++
	return w.count <= limit
}
