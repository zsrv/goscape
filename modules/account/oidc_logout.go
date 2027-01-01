package account

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Logout started by the software (OpenID Connect RP-Initiated Logout): it logs
// the person out of itself, and sends them here to be logged out of the portal
// as well. Any site can send people here, so without proof that it is about
// the person who is logged in, they are asked.

// oidcLogoutRequest is what a logout request comes down to.
type oidcLogoutRequest struct {
	client *OIDCClient // nil: not said
	to     string      // where to send the person afterwards; "" for nowhere
	// account is whom the ID token that came along is about, 0 without one.
	account int64
}

// parseOIDCLogout reads a logout request. A non-empty page is what to tell the
// person instead of doing it.
func (p *portal) parseOIDCLogout(query url.Values) (q oidcLogoutRequest, page string) {
	id := query.Get("client_id")
	if hint := query.Get("id_token_hint"); hint != "" {
		account, client, ok := p.oidc.ownIDToken(hint)
		if !ok || (id != "" && id != client) {
			return q, "The site that sent you here to log out made a mistake (id_token_hint)."
		}
		q.account, id = account, client
	}
	if id != "" {
		if q.client = p.oidc.clients[id]; q.client == nil {
			return q, "The site that sent you here is not registered with this server (client_id)."
		}
	}
	to := query.Get("post_logout_redirect_uri")
	if to == "" {
		return q, ""
	}
	if q.client == nil || !slices.Contains(q.client.PostLogoutRedirectURIs, to) {
		return q, "The site that sent you here asked for you to be sent to an address that is not registered for it (post_logout_redirect_uri)."
	}
	if state := query.Get("state"); state != "" {
		sep := "?"
		if strings.Contains(to, "?") {
			sep = "&"
		}
		to += sep + "state=" + url.QueryEscape(state)
	}
	q.to = to
	return q, ""
}

// oidcLogoutPage is what oidc_logout.html shows.
type oidcLogoutPage struct {
	Client  string
	Request string
	To      string // where "stay logged in" leads
}

func (p *portal) handleOIDCLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q, page := p.parseOIDCLogout(r.URL.Query())
	if page != "" {
		p.oidcRefuse(w, r, page)
		return
	}
	acct := ctxAccount(r)
	if acct == nil {
		p.leave(w, r, q.after())
		return
	}
	if q.account == acct.ID {
		if !p.endSession(w, r) {
			return
		}
		p.leave(w, r, q.after())
		return
	}
	data := oidcLogoutPage{Request: r.URL.RawQuery, To: q.to}
	if q.client != nil {
		data.Client = q.client.Name
	}
	if data.To == "" {
		data.To = "/dashboard"
	}
	p.render(w, r, "oidc_logout.html", data)
}

func (q oidcLogoutRequest) after() string {
	if q.to != "" {
		return q.to
	}
	return "/?msg=Logged+out"
}

func (p *portal) handleOIDCLogoutConfirm(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.PostFormValue("request"))
	if err != nil {
		p.oidcRefuse(w, r, "That request cannot be read. Go back to the site you came from and try again.")
		return
	}
	if !requireCSRF(w, r) {
		return
	}
	q, page := p.parseOIDCLogout(query)
	if page != "" {
		p.oidcRefuse(w, r, page)
		return
	}
	if !p.endSession(w, r) {
		return
	}
	p.leave(w, r, q.after())
}

// endSession logs the browser out, or answers the request and reports false: a
// session that is still there is not to be told of as ended, and the browser
// keeps its cookie to try again with.
func (p *portal) endSession(w http.ResponseWriter, r *http.Request) bool {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if err := p.store.DeleteSession(r.Context(), HashToken(c.Value)); err != nil {
			p.log.Error("session not ended", slog.Any("err", err))
			http.Error(w, "you are still logged in: something went wrong here — try again", http.StatusInternalServerError)
			return false
		}
	}
	p.clearSessionCookie(w)
	return true
}
