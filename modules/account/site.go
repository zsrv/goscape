package account

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Sharing the portal's login with the game website.
//
// The portal owns the login: its pages, its session cookie, its second
// factor. A website that wants to know who is looking at it does not log
// anybody in. It sends people to the portal's login page with return_to, and
// asks GET /api/v1/session whose session the browser has. Three things make
// that work, and all three are off until configured:
//
//   - account.website.origins: the website's origins. They may read the
//     session call from the browser (CORS, with credentials), and they are
//     where return_to may point.
//   - account.session.cookie_domain: sets the session cookie for a parent
//     domain, so that the browser sends it to the website's own server too.
//   - return_to on /login and /logout.
//
// The contract is openapi.yaml, which the portal serves and openapi_test.go
// holds the code to.
//
// This is the same-site half of "one login". A website on another site, or
// software that is not the operator's own, cannot be given the session
// cookie; that takes an OpenID Connect provider on top of the same accounts,
// which is not built. What is here is shaped so that one can be added
// without changing it: the session call is what a userinfo endpoint answers,
// account.id is the subject, and website.origins is the first kind of
// registered client.

// openAPISpec is the OpenAPI description of the account API, served as it is
// at GET /api/v1/openapi.yaml.
//
//go:embed openapi.yaml
var openAPISpec []byte

// WebsiteConfig is the account.website section.
type WebsiteConfig struct {
	// Origins are the origins ("https://www.example.com") of the website
	// that shares the portal's login.
	Origins []string `yaml:"origins"`
}

// maxReturnTo bounds a return_to address.
const maxReturnTo = 2048

// validateSharedLogin checks session.cookie_domain and website.origins.
func (c *Config) validateSharedLogin() error {
	if c.Session.CookieDomain == "" && len(c.Website.Origins) == 0 {
		return nil
	}
	pub, err := url.Parse(c.PublicURL)
	if err != nil || pub.Hostname() == "" {
		return fmt.Errorf("account: public_url %q must be a URL with a host when session.cookie_domain or website.origins is set", c.PublicURL)
	}
	if d := c.Session.CookieDomain; d != "" {
		host := strings.ToLower(pub.Hostname())
		_, notIP := netip.ParseAddr(d)
		switch {
		case d != strings.ToLower(d) || strings.ContainsAny(d, "/:@ ") || strings.HasPrefix(d, ".") || strings.HasSuffix(d, "."):
			return fmt.Errorf("account: session.cookie_domain must be a bare lower-case domain name such as \"example.com\", got %q", d)
		case notIP == nil || !strings.Contains(d, "."):
			return fmt.Errorf("account: session.cookie_domain must be a domain name with at least two labels, got %q: a browser does not share a cookie across an address or a single label", d)
		case host != d && !strings.HasSuffix(host, "."+d):
			return fmt.Errorf("account: session.cookie_domain %q is not the portal's own host (%s) or a parent of it: a browser would refuse the cookie and nobody could log in", d, host)
		}
	}
	for _, o := range c.Website.Origins {
		u, err := url.Parse(o)
		switch {
		case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
			return fmt.Errorf("account: website.origins entry %q must be an origin such as \"https://www.example.com\"", o)
		case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || o != strings.ToLower(o):
			return fmt.Errorf("account: website.origins entry %q must be a lower-case origin and nothing more: a scheme and a host, no path and no trailing slash", o)
		case strings.Trim(u.Host, "abcdefghijklmnopqrstuvwxyz0123456789-.:[]") != "":
			// A browser never sends such an origin (a name with other
			// letters is sent as xn--...), and the value goes into a header.
			return fmt.Errorf("account: website.origins entry %q has characters no browser sends in an origin; write an international name in its xn-- form", o)
		case (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80"):
			return fmt.Errorf("account: website.origins entry %q must leave the default port out, as browsers do", o)
		case pub.Scheme == "https" && u.Scheme != "https":
			return fmt.Errorf("account: website.origins entry %q must be https, as public_url is: a page served without it can be rewritten on the way and would be reading people's sessions", o)
		}
	}
	return nil
}

// contentSecurityPolicy is the policy every page of the portal is sent with.
//
// form-action names the website's origins beside the portal itself, though
// no form of the portal is sent there: Chromium holds the redirects that
// follow a submitted form to the directive as well, and the login form ends
// in a redirect to return_to. With 'self' alone the person was logged in and
// left standing on the login page.
func (p *portal) contentSecurityPolicy() string {
	formAction := strings.Join(append([]string{"'self'"}, p.cfg.Website.Origins...), " ")
	return "default-src 'self'; form-action " + formAction + "; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"
}

// returnTarget is where a visitor asked to be sent after logging in or out,
// if that is somewhere the portal sends people: a path on the portal itself,
// or an address on one of the website's origins. Anything else is "", and
// the caller falls back to its own page — a login page that redirects
// wherever it is told is a gift to phishing.
func (p *portal) returnTarget(raw string) string {
	if raw == "" || len(raw) > maxReturnTo {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return ""
	}
	if u.Scheme == "" && u.Host == "" {
		// A path on the portal. "//host" and "/\host" are how something
		// that looks like a path leaves the site.
		if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `/\`) {
			return ""
		}
		return raw
	}
	if !slices.Contains(p.cfg.Website.Origins, strings.ToLower(u.Scheme+"://"+u.Host)) {
		return ""
	}
	u.Fragment = ""
	return u.String()
}

// returnOr is the request's return_to when it is allowed, and fallback
// otherwise.
func (p *portal) returnOr(r *http.Request, fallback string) string {
	if to := p.returnTarget(r.FormValue("return_to")); to != "" {
		return to
	}
	return fallback
}

// withReturn carries the request's return_to, when it is allowed, on to
// another page of the portal.
func (p *portal) withReturn(r *http.Request, path string) string {
	to := p.returnTarget(r.FormValue("return_to"))
	if to == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "return_to=" + url.QueryEscape(to)
}

// shareWithWebsite lets a website origin read the reply from the browser.
func (p *portal) shareWithWebsite(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Add("Vary", "Origin")
	if o := r.Header.Get("Origin"); o != "" && slices.Contains(p.cfg.Website.Origins, o) {
		h.Set("Access-Control-Allow-Origin", o)
		h.Set("Access-Control-Allow-Credentials", "true")
	}
}

type apiSession struct {
	Authenticated bool           `json:"authenticated"`
	Account       *apiAccount    `json:"account"`
	Characters    []apiCharacter `json:"characters"`
	CSRFToken     string         `json:"csrf_token"`
	URLs          apiURLs        `json:"urls"`
}

type apiAccount struct {
	ID            int64  `json:"id"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	DisplayName   string `json:"display_name"`
	TwoFactor     bool   `json:"two_factor"`
	Admin         bool   `json:"admin"`
	CreatedAt     string `json:"created_at"`
}

type apiCharacter struct {
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

type apiURLs struct {
	Login     string `json:"login"`
	Logout    string `json:"logout"`
	Register  string `json:"register"`
	Dashboard string `json:"dashboard"`
	Settings  string `json:"settings"`
}

func apiTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// handleAPISession answers GET /api/v1/session: whose session the browser
// has. It runs behind public(), which is what decides that — a session of a
// disabled account is nobody's.
func (p *portal) handleAPISession(w http.ResponseWriter, r *http.Request) {
	p.shareWithWebsite(w, r)
	w.Header().Set("Cache-Control", "no-store")
	base := p.cfg.PublicURL
	out := apiSession{
		Characters: []apiCharacter{},
		URLs: apiURLs{
			Login: base + "/login", Logout: base + "/logout", Register: base + "/register",
			Dashboard: base + "/dashboard", Settings: base + "/settings/password",
		},
	}
	if acct := ctxAccount(r); acct != nil {
		fail := func(what string, err error) {
			p.log.Error("session call: "+what, slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		chars, err := p.store.CharactersByAccount(r.Context(), acct.ID)
		if err != nil {
			fail("characters", err)
			return
		}
		twoFactor, err := p.store.TwoFactorEnabled(r.Context(), acct.ID)
		if err != nil {
			fail("two-factor", err)
			return
		}
		admin, err := p.store.IsGroupMember(r.Context(), GroupAdmin, acct.ID)
		if err != nil {
			fail("admin group", err)
			return
		}
		_, name, err := p.nameChoices(r.Context(), acct.ID)
		if err != nil {
			fail("display name", err)
			return
		}
		out.Authenticated = true
		out.Account = &apiAccount{
			ID: acct.ID, Email: acct.Email, EmailVerified: acct.EmailVerified, DisplayName: name,
			TwoFactor: twoFactor, Admin: admin, CreatedAt: apiTime(acct.CreatedAt),
		}
		for _, c := range chars {
			out.Characters = append(out.Characters, apiCharacter{Name: c.Username, CreatedAt: apiTime(c.CreatedAt)})
		}
		if c, err := r.Cookie(sessionCookieName); err == nil {
			out.CSRFToken = csrfToken(c.Value)
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		p.log.Warn("session call: write", slog.Any("err", err))
	}
}

// handleAPISessionPreflight answers the browser's question before a
// cross-origin call that is not a plain GET.
func (p *portal) handleAPISessionPreflight(w http.ResponseWriter, r *http.Request) {
	p.shareWithWebsite(w, r)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		w.Header().Set("Access-Control-Allow-Methods", "GET")
		w.Header().Set("Access-Control-Max-Age", "600")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *portal) handleAPIOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	if _, err := w.Write(openAPISpec); err != nil {
		p.log.Warn("openapi: write", slog.Any("err", err))
	}
}
