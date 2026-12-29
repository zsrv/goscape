// Package portallogin is the half of the shared login that a site of the
// operator's own needs: the game's website, the developer portal.
//
// Such a site logs nobody in. The account portal (modules/account) owns the
// login, its pages and its passwords. The site passes a visitor's session
// cookie on to the portal and is told whose it is; to log in or out, people
// are sent to the portal with the way back. The contract is
// modules/account/openapi.yaml.
//
// The site is sent the cookie when both are on one host, or when the portal
// sets it for a domain that covers both (account.session.cookie_domain).
package portallogin

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// cookieName is the portal's session cookie.
const cookieName = "goscape_session"

const (
	// timeout bounds the question. A page is not held up for longer than
	// this by a portal that does not answer.
	timeout    = 2 * time.Second
	maxSession = 64 << 10
)

// Config names the account portal a site shares its login with.
type Config struct {
	// URL is the portal's public address (its account.public_url): where
	// people are sent to log in, register and log out.
	URL string `yaml:"url"`

	// InternalURL is where this process reaches the portal to ask whose
	// session a visitor has. Empty means URL.
	InternalURL string `yaml:"internal_url"`
}

// RegisterFlags registers the two settings as <section>.portal-url and
// <section>.portal-internal-url. without says what an empty URL means for the
// site.
func (c *Config) RegisterFlags(f *flag.FlagSet, section, without string) {
	f.StringVar(&c.URL, section+".portal-url", "", "Public address of the account portal people log in on (its account.public_url). "+without)
	f.StringVar(&c.InternalURL, section+".portal-internal-url", "", "Address this process reaches the account portal under. Empty means "+section+".portal-url.")
}

// Validate checks the addresses. An empty URL is valid: whether a site can do
// without a login is the site's to say.
func (c *Config) Validate() error {
	if c.URL == "" && c.InternalURL != "" {
		return errors.New("portal.internal_url needs portal.url: that is where people are sent to log in")
	}
	for _, a := range []struct{ name, raw string }{{"portal.url", c.URL}, {"portal.internal_url", c.InternalURL}} {
		if a.raw == "" {
			continue
		}
		if _, err := httpURL(a.name, a.raw); err != nil {
			return err
		}
	}
	return nil
}

// ValidateSite checks the address a site is reached under, its public_url: a
// lower-case scheme and host and nothing more, which is how a browser writes
// an origin and how account.website.origins has to name the site.
func ValidateSite(raw string) error {
	u, err := httpURL("public_url", raw)
	if err != nil {
		return err
	}
	switch {
	case u.Path != "" || raw != strings.ToLower(raw):
		return fmt.Errorf("public_url %q must be a lower-case scheme and host and nothing more, such as \"https://www.example.com\"", raw)
	case (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80"):
		return fmt.Errorf("public_url %q must leave the default port out, as browsers do", raw)
	}
	return nil
}

// ValidateAddress checks a base address that people or software are pointed
// to: http or https, a host, perhaps a path, no trailing slash. name is the
// setting, for the error.
func ValidateAddress(name, raw string) error {
	_, err := httpURL(name, raw)
	return err
}

// httpURL parses a base address: http or https, a host, no trailing slash
// and nothing after the path.
func httpURL(name, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(raw, "/") {
		return nil, fmt.Errorf("%s %q must be an address such as \"https://account.example.com\", without a trailing slash", name, raw)
	}
	// The value goes into a response header (ContentSecurityPolicy).
	if strings.ContainsAny(u.Host, " ;,'\"") {
		return nil, fmt.Errorf("%s %q has characters that do not belong in a host name", name, raw)
	}
	return u, nil
}

// Hints says what about a site's address and the portal's settings keeps the
// two from sharing a login, in words for the log. It is for a process that
// runs both: neither module sees the other's settings on its own, and each
// half looks complete by itself.
func (c *Config) Hints(site string, portalOrigins []string, cookieDomain string) []string {
	if c.URL == "" {
		return nil
	}
	pub, err1 := url.Parse(site)
	portal, err2 := url.Parse(c.URL)
	if err1 != nil || err2 != nil {
		return nil
	}
	var hints []string
	if !slices.Contains(portalOrigins, site) {
		hints = append(hints, fmt.Sprintf("account.website.origins does not name %s: the portal will not send people back there after they log in or out", site))
	}
	host := pub.Hostname()
	shared := host == portal.Hostname() ||
		cookieDomain != "" && (host == cookieDomain || strings.HasSuffix(host, "."+cookieDomain))
	if !shared {
		hints = append(hints, fmt.Sprintf("account.session.cookie_domain %q does not cover %s: the site is never sent the session and will take everybody for logged out", cookieDomain, host))
	}
	return hints
}

// ContentSecurityPolicy lets a page load nothing from anywhere else. The one
// form that leaves the site is the portal's logout; portal is its address, or
// "" on a site without one.
func ContentSecurityPolicy(portal string) string {
	formAction := "'self'"
	if u, err := url.Parse(portal); err == nil && u.Host != "" {
		formAction += " " + u.Scheme + "://" + u.Host
	}
	return "default-src 'self'; form-action " + formAction + "; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"
}

// Links are the portal's pages. Login and Register lead back to the page they
// were followed from. Token is for software and not for people: where an app
// exchanges its secret for a token.
type Links struct {
	Login, Register, Logout, Dashboard, Settings, TwoFactor, Authorize, Token, Metadata string
}

// Session is somebody who is logged in.
type Session struct {
	AccountID     int64
	EmailVerified bool
	DisplayName   string // "" while they have not picked one
	// TwoFactorApp is whether the account's logins ask for a code of an
	// authenticator app. A code by mail does not count.
	TwoFactorApp bool
	Characters   []string // names, as the game keeps them
	CSRF         string   // bound to the session; also what the portal's logout form takes
}

// Client asks one portal.
type Client struct {
	public, internal string
	http             *http.Client
}

// New is nil when cfg names no portal; a nil Client knows nobody.
func New(cfg Config) *Client {
	if cfg.URL == "" {
		return nil
	}
	internal := cfg.InternalURL
	if internal == "" {
		internal = cfg.URL
	}
	return &Client{
		public: cfg.URL, internal: internal,
		http: &http.Client{
			Timeout: timeout,
			// The call answers with the session or not at all; the cookie
			// goes nowhere it was not sent.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Links are the portal's pages for somebody who is at the address here.
func (c *Client) Links(here string) Links {
	return Links{
		Login:     c.public + "/login?returnTo=" + url.QueryEscape(here),
		Register:  c.public + "/register",
		Logout:    c.public + "/logout",
		Dashboard: c.public + "/dashboard",
		Settings:  c.public + "/settings/password",
		TwoFactor: c.public + "/settings/2fa",
		Authorize: c.public + "/oidc/authorize",
		Token:     c.public + "/oidc/token",
		Metadata:  c.public + "/.well-known/oauth-authorization-server",
	}
}

// Session asks the portal whose session r carries: nil when it is nobody's.
// A visitor without the cookie costs no call. An error means that the portal
// could not say.
func (c *Client) Session(r *http.Request) (*Session, error) {
	if c == nil {
		return nil, nil
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil || cookie.Value == "" {
		return nil, nil
	}
	s, err := c.ask(r.Context(), cookie.Value)
	if err != nil {
		return nil, fmt.Errorf("ask the account portal who is logged in: %w", err)
	}
	return s, nil
}

func (c *Client) ask(ctx context.Context, token string) (*Session, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.internal+"/api/v1/session", nil)
	if err != nil {
		return nil, err
	}
	req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var body struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrfToken"`
		Account       struct {
			ID              int64  `json:"id"`
			EmailVerified   bool   `json:"emailVerified"`
			DisplayName     string `json:"displayName"`
			TwoFactorMethod string `json:"twoFactorMethod"`
		} `json:"account"`
		Characters []struct {
			Name string `json:"name"`
		} `json:"characters"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSession)).Decode(&body); err != nil {
		return nil, fmt.Errorf("read the reply: %w", err)
	}
	if !body.Authenticated {
		return nil, nil
	}
	s := &Session{
		AccountID: body.Account.ID, EmailVerified: body.Account.EmailVerified, DisplayName: body.Account.DisplayName,
		TwoFactorApp: body.Account.TwoFactorMethod == "App", CSRF: body.CSRFToken,
	}
	for _, ch := range body.Characters {
		s.Characters = append(s.Characters, ch.Name)
	}
	return s, nil
}
