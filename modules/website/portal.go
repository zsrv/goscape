package website

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// The website logs nobody in. The account portal owns the login, and this
// file is the website's half of sharing it: it passes a visitor's session
// cookie on to the portal and is told whose it is (the contract is
// modules/account/openapi.yaml). Pages, forms and passwords of an account
// are the portal's; the website only links there.

// sessionCookieName is the portal's session cookie. The website is sent it
// when both are on one host, or when the portal sets it for a domain that
// covers both (account.session.cookie_domain).
const sessionCookieName = "goscape_session"

const (
	// portalTimeout bounds the question. A page is not held up for longer
	// than this by a portal that does not answer.
	portalTimeout = 2 * time.Second
	maxSession    = 64 << 10
)

// visitor is who is looking at a page.
type visitor struct {
	LoggedIn   bool
	Name       string // the name they go by, "" when they have not picked one
	Characters []character
	CSRF       string // for the portal's logout form
}

type character struct {
	Name string // as shown
	Slug string // as in the address of its hiscores
}

// portalLinks are the portal's pages, with the way back to the page they
// are on.
type portalLinks struct {
	Login, Register, Logout, Dashboard string
}

type portalClient struct {
	public, internal string
	log              *slog.Logger
	http             *http.Client
}

// newPortalClient is nil when the site has no portal.
func newPortalClient(cfg PortalConfig, log *slog.Logger) *portalClient {
	if cfg.URL == "" {
		return nil
	}
	internal := cfg.InternalURL
	if internal == "" {
		internal = cfg.URL
	}
	return &portalClient{
		public: cfg.URL, internal: internal, log: log,
		http: &http.Client{
			Timeout: portalTimeout,
			// The call answers with the session or not at all; the cookie
			// goes nowhere it was not sent.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (c *portalClient) links(here string) portalLinks {
	back := "?return_to=" + url.QueryEscape(here)
	return portalLinks{
		Login:     c.public + "/login" + back,
		Register:  c.public + "/register",
		Logout:    c.public + "/logout",
		Dashboard: c.public + "/dashboard",
	}
}

// visitor asks the portal whose session r carries. A visitor without the
// cookie costs no call. When the portal cannot say, the page is served as
// to somebody who is not logged in: the news and the hiscores do not depend
// on it.
func (c *portalClient) visitor(r *http.Request) visitor {
	if c == nil {
		return visitor{}
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return visitor{}
	}
	v, err := c.session(r.Context(), cookie.Value)
	if err != nil {
		if r.Context().Err() == nil {
			c.log.Warn("the account portal did not say who is logged in", slog.Any("err", err))
		}
		return visitor{}
	}
	return v
}

func (c *portalClient) session(ctx context.Context, token string) (visitor, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.internal+"/api/v1/session", nil)
	if err != nil {
		return visitor{}, err
	}
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	resp, err := c.http.Do(req)
	if err != nil {
		return visitor{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return visitor{}, fmt.Errorf("status %d", resp.StatusCode)
	}
	var body struct {
		Authenticated bool   `json:"authenticated"`
		CSRFToken     string `json:"csrf_token"`
		Account       struct {
			DisplayName string `json:"display_name"`
		} `json:"account"`
		Characters []struct {
			Name string `json:"name"`
		} `json:"characters"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSession)).Decode(&body); err != nil {
		return visitor{}, fmt.Errorf("read the reply: %w", err)
	}
	if !body.Authenticated {
		return visitor{}, nil
	}
	v := visitor{LoggedIn: true, Name: body.Account.DisplayName, CSRF: body.CSRFToken}
	for _, ch := range body.Characters {
		v.Characters = append(v.Characters, character{Name: jstring.ToDisplayName(ch.Name), Slug: jstring.ToSafeName(ch.Name)})
	}
	return v, nil
}
