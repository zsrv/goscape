package account

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// Where players are asked what other people's software may see of their
// characters. The software is the apps registered in the developer portal; the
// rules, and what is stored, are pkg/apiaccess's (consent.go).
//
// It is at the same address as logging in to other sites
// (oidc_authorize.go), and the client that asks says which of the two it is.
// They are kept apart because they say opposite things. A site that people log
// in to is the operator's choice, and is told who the person is. An app is
// anybody's: it is told about one character, which the player picks each time,
// and never who else is theirs, what their address is or which account it is.
//
//	GET/POST /oidc/authorize                          the question
//	POST     /oidc/authorize/character                the player's answer
//	POST     /oidc/token                              grant_type authorization_code and refresh_token
//	POST     /oidc/revoke                             the app lets go of it (RFC 7009)
//	GET      /.well-known/oauth-authorization-server  what is where (RFC 8414)
//	POST     /settings/apps/disconnect                the player ends it

// An app has a token to get for each of its players, every hour. As for its
// own (appTokenLimit), the limit is there so that guessing costs the database
// nothing.
const playerTokenLimit = 600

// consentRequest is an app's request that can be answered.
type consentRequest struct {
	*apiaccess.Applicant
	query     url.Values
	state     string
	scope     string
	challenge string
}

// loginClient is the client that logs people in and that a request names, nil
// when it is no such client's.
func (p *portal) loginClient(id string) *OIDCClient {
	if p.oidc == nil {
		return nil
	}
	return p.oidc.clients[id]
}

// handleAuthorize is the authorization endpoint, for both kinds of clients.
func (p *portal) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	if p.loginClient(r.URL.Query().Get("client_id")) != nil {
		p.handleOIDCAuthorize(w, r)
		return
	}
	q := p.readConsentRequest(w, r, r.URL.Query())
	if q == nil {
		return
	}
	switch {
	case slices.Contains(strings.Fields(q.query.Get("prompt")), "none"):
		p.consentError(w, r, q, oidcError{"consent_required", "the player is always asked"})
	case ctxAccount(r) == nil:
		p.consentLogin(w, r, q)
	default:
		p.askConsent(w, r, q, "", "")
	}
}

// readConsentRequest reads a request, and answers it itself when it returns
// nil. As with a login, one that does not name a client and an address of that
// client is answered with a page and never by sending the person on.
func (p *portal) readConsentRequest(w http.ResponseWriter, r *http.Request, query url.Values) *consentRequest {
	w.Header().Set("Cache-Control", "no-store")
	if len(query["client_id"]) > 1 || len(query["redirect_uri"]) > 1 {
		p.oidcRefuse(w, r, "The request that brought you here names two clients or two addresses (client_id, redirect_uri).")
		return nil
	}
	a, err := apiaccess.Apply(r.Context(), p.store.db, p.now(), query.Get("client_id"), query.Get("redirect_uri"))
	switch {
	case errors.Is(err, apiaccess.ErrClient):
		p.oidcRefuse(w, r, "The site that sent you here is not registered with this server (client_id).")
		return nil
	case errors.Is(err, apiaccess.ErrRedirect):
		p.oidcRefuse(w, r, a.Name+" asked for you to be sent to an address that is not registered for it (redirect_uri).")
		return nil
	case err != nil:
		p.oidcInternal(w, r, "app", err)
		return nil
	}
	q := &consentRequest{Applicant: a, query: query, state: query.Get("state"), challenge: query.Get("code_challenge")}
	if e := q.check(); e != nil {
		p.consentError(w, r, q, *e)
		return nil
	}
	return q
}

// check reads the rest of a request that has somebody to be told what is wrong
// with it.
func (q *consentRequest) check() *oidcError {
	for name, values := range q.query {
		if len(values) > 1 {
			return &oidcError{"invalid_request", "a parameter is there twice: " + strconv.QuoteToASCII(name)}
		}
	}
	sum, err := base64.RawURLEncoding.DecodeString(q.challenge)
	switch {
	case len(q.query.Encode()) > maxOIDCQuery:
		return &oidcError{"invalid_request", "the request is too long"}
	case q.query.Get("response_type") == "":
		return &oidcError{"invalid_request", "response_type is missing"}
	case q.query.Get("response_type") != "code":
		return &oidcError{"unsupported_response_type", "only response_type=code is supported"}
	case q.query.Has("response_mode") && q.query.Get("response_mode") != "query":
		return &oidcError{"invalid_request", "only response_mode=query is supported"}
	case q.challenge == "":
		return &oidcError{"invalid_request", "PKCE is needed: code_challenge is missing"}
	case q.query.Get("code_challenge_method") != "S256":
		return &oidcError{"invalid_request", "only code_challenge_method=S256 is supported"}
	case err != nil || len(sum) != 32:
		return &oidcError{"invalid_request", "code_challenge is not a SHA-256 hash in base64url"}
	}
	q.scope, err = q.Scope(q.query.Get("scope"))
	if errors.Is(err, apiaccess.ErrOff) {
		return &errAppOff
	}
	if err != nil {
		return &oidcError{"invalid_scope", err.Error()}
	}
	return nil
}

var errAppOff = oidcError{"unauthorized_client", "the app's access is paused; its page in the developer portal says why"}

func (p *portal) consentError(w http.ResponseWriter, r *http.Request, q *consentRequest, e oidcError) {
	p.log.Info("app: request not granted", slog.String("client_id", q.ClientID), slog.String("error", e.code), slog.String("description", e.description))
	p.leave(w, r, backTo(q.RedirectURI, p.cfg.PublicURL, q.state, url.Values{"error": {e.code}, "error_description": {e.description}}))
}

// consentLogin sends the person to the login page and back here.
func (p *portal) consentLogin(w http.ResponseWriter, r *http.Request, q *consentRequest) {
	http.Redirect(w, r, "/login?"+url.Values{
		"returnTo": {oidcAuthorizePath + "?" + q.query.Encode()},
		"msg":      {"Log in to go on to " + q.Name + "."},
	}.Encode(), http.StatusSeeOther)
}

// consentPage is what consent.html shows.
type consentPage struct {
	App      string
	Homepage string
	Host     string // of the address the person goes back to
	Test     bool
	Asks     []string // permissions
	Players  []apiaccess.Player
	Picked   string // the id of the one that was picked before something went wrong
	Request  string // the request, for the form to carry
	Return   string // the request as an address, for the page to come back to
	Err      string
}

func (p *portal) askConsent(w http.ResponseWriter, r *http.Request, q *consentRequest, picked, errMsg string) {
	players, err := apiaccess.Players(r.Context(), p.store.db, q.Environment, ctxAccount(r).ID)
	if err != nil {
		p.oidcInternal(w, r, "characters", err)
		return
	}
	u, _ := url.Parse(q.RedirectURI)
	p.render(w, r, "consent.html", consentPage{
		App: q.Name, Homepage: q.Homepage, Host: u.Host, Test: q.Environment == apiaccess.Test,
		Asks: strings.Fields(q.scope), Players: players, Picked: picked, Err: errMsg,
		Request: q.query.Encode(), Return: oidcAuthorizePath + "?" + q.query.Encode(),
	})
}

// handleConsentAnswer takes the player's answer. The request came along in the
// form and is checked again from the start, so a changed one gains nothing.
func (p *portal) handleConsentAnswer(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.PostFormValue("request"))
	if err != nil {
		p.oidcRefuse(w, r, "That request cannot be read. Go back to the site you came from and try again.")
		return
	}
	acct := ctxAccount(r)
	if acct == nil { // logged out in the meantime
		http.Redirect(w, r, oidcAuthorizePath+"?"+query.Encode(), http.StatusSeeOther)
		return
	}
	if !requireCSRF(w, r) {
		return
	}
	q := p.readConsentRequest(w, r, query)
	if q == nil {
		return
	}
	if r.PostFormValue("answer") != "yes" {
		p.consentError(w, r, q, oidcError{"access_denied", "the player did not agree"})
		return
	}
	id := r.PostFormValue("character")
	code, isNew, err := apiaccess.Agree(r.Context(), p.store.db, p.now(), q.Applicant, acct.ID, id, q.scope, q.challenge)
	if errors.Is(err, apiaccess.ErrPlayer) {
		p.askConsent(w, r, q, id, "pick one of the characters")
		return
	}
	if err != nil {
		p.oidcInternal(w, r, "consent", err)
		return
	}
	if isNew {
		p.auditApp(r, acct, "app.connect", fmt.Sprintf("client=%s; character=%s; scope=%s", q.ClientID, id, q.scope))
		p.tellConnected(r, acct, q, id)
	}
	p.leave(w, r, backTo(q.RedirectURI, p.cfg.PublicURL, q.state, url.Values{"code": {code}}))
}

// tellConnected mails the owner what an app can see from now on. Nothing of
// theirs is given out in the test environment.
func (p *portal) tellConnected(r *http.Request, acct *PortalAccount, q *consentRequest, player string) {
	if q.Environment == apiaccess.Test {
		return
	}
	players, err := apiaccess.Players(r.Context(), p.store.db, q.Environment, acct.ID)
	i := slices.IndexFunc(players, func(c apiaccess.Player) bool { return c.ID == player })
	if err != nil || i < 0 {
		p.log.Warn("the owner is not told about an app", slog.Any("err", err))
		return
	}
	p.tellOwner(r, acct, fmt.Sprintf("The app %q was allowed to see the experience history of your character %s. This also shows when the character was in the game.\r\n\r\n"+
		"It can see it until you disconnect it, under Settings:\r\n\r\n%s/settings/password", q.Name, players[i].Name, p.cfg.PublicURL))
}

func (p *portal) auditApp(r *http.Request, acct *PortalAccount, action, what string) {
	if err := p.store.AppendAudit(r.Context(), acct.ID, action, accountTarget(acct.ID), what+"; ip="+p.clientIP(r)); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
}

// badGrant is the answer to every code and refresh token that is no good.
// Which of these it was is in the log.
var badGrant = oidcError{"invalid_grant", "the code or the refresh token is not good: it is unknown, used or run out, was given out for something else, or the player has ended the app's access"}

// handlePlayerToken is the token endpoint for an app that has a player's code
// or a refresh token.
func (p *portal) handlePlayerToken(w http.ResponseWriter, r *http.Request, fail func(oidcError), internal func(string, error)) {
	if !p.rl.Allow("playertoken:"+p.limitKey(r), playerTokenLimit, appTokenWindow) {
		p.tooManyTokens(w)
		return
	}
	id, secret, _, e := clientCredentials(r)
	if e != nil {
		fail(*e)
		return
	}
	form := r.PostForm
	var t *apiaccess.Token
	var err error
	if form.Get("grant_type") == "refresh_token" {
		if form.Get("refresh_token") == "" {
			fail(oidcError{"invalid_request", "refresh_token is missing"})
			return
		}
		t, err = apiaccess.Refresh(r.Context(), p.store.db, p.now(), id, secret, form.Get("refresh_token"), form.Get("scope"))
	} else {
		for _, name := range []string{"code", "redirect_uri", "code_verifier"} {
			if form.Get(name) == "" {
				fail(oidcError{"invalid_request", name + " is missing"})
				return
			}
		}
		t, err = apiaccess.Redeem(r.Context(), p.store.db, p.now(), id, secret, form.Get("code"), form.Get("redirect_uri"), form.Get("code_verifier"))
	}
	p.answerApp(w, id, t, err, fail, internal)
}

// answerApp answers an app's request for a token.
func (p *portal) answerApp(w http.ResponseWriter, clientID string, t *apiaccess.Token, err error, fail func(oidcError), internal func(string, error)) {
	scope, noScope := errors.AsType[*apiaccess.ScopeError](err)
	grant, noGrant := errors.AsType[*apiaccess.GrantError](err)
	switch {
	case errors.Is(err, apiaccess.ErrClient):
		fail(oidcError{"invalid_client", "no app has this client id and secret"})
	case errors.Is(err, apiaccess.ErrOff):
		fail(errAppOff)
	case noScope:
		fail(oidcError{"invalid_scope", scope.Error()})
	case noGrant:
		p.log.Info("app: no token given out", slog.String("client_id", clientID), slog.String("why", grant.Why))
		fail(badGrant)
	case err != nil:
		internal("app", err)
	default:
		p.log.Debug("token for an app", slog.String("client_id", clientID), slog.String("scope", t.Scope))
		p.writeJSON(w, http.StatusOK, struct {
			AccessToken  string `json:"access_token"`
			TokenType    string `json:"token_type"`
			ExpiresIn    int    `json:"expires_in"`
			Scope        string `json:"scope"`
			RefreshToken string `json:"refresh_token,omitempty"`
		}{t.Raw, "Bearer", int(t.TTL.Seconds()), t.Scope, t.Refresh})
	}
}

func (p *portal) tooManyTokens(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	p.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "temporarily_unavailable",
		"error_description": "too many requests for tokens; a token is good for an hour, so keep it and use it again"})
}

// handleRevoke is what an app calls when its user disconnects there. As the
// standard has it, a token that is not known is no error: it is gone, which is
// what was asked for.
func (p *portal) handleRevoke(w http.ResponseWriter, r *http.Request) {
	anyOrigin(w)
	w.Header().Set("Cache-Control", "no-store")
	if !p.rl.Allow("playertoken:"+p.limitKey(r), playerTokenLimit, appTokenWindow) {
		p.tooManyTokens(w)
		return
	}
	id, secret, _, e := clientCredentials(r)
	if e == nil && r.PostForm.Get("token") == "" {
		e = &oidcError{"invalid_request", "token is missing (the request must be a form)"}
	}
	var ended bool
	if e == nil {
		var err error
		ended, err = apiaccess.Revoke(r.Context(), p.store.db, id, secret, r.PostForm.Get("token"))
		if errors.Is(err, apiaccess.ErrClient) {
			e = &oidcError{"invalid_client", "no app has this client id and secret"}
		} else if err != nil {
			p.log.Error("app: token not revoked", slog.Any("err", err))
			p.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
			return
		}
	}
	if e != nil {
		p.tokenError(w, *e)
		return
	}
	if ended {
		p.log.Info("an app ended a player's consent", slog.String("client_id", id))
	}
	w.WriteHeader(http.StatusOK)
}

// handleOAuthMetadata says to an app's OAuth library what is where. What a
// site that logs people in needs is in its own document
// (handleOIDCDiscovery).
func (p *portal) handleOAuthMetadata(w http.ResponseWriter, _ *http.Request) {
	base := p.cfg.PublicURL
	auth := []string{"client_secret_basic", "client_secret_post"}
	anyOrigin(w)
	w.Header().Set("Cache-Control", "public, max-age=300")
	p.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + oidcAuthorizePath,
		"token_endpoint":                                 base + "/oidc/token",
		"revocation_endpoint":                            base + "/oidc/revoke",
		"scopes_supported":                               apiaccess.Permissions(),
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token", "client_credentials"},
		"token_endpoint_auth_methods_supported":          auth,
		"revocation_endpoint_auth_methods_supported":     auth,
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// connectedApp is a consent as Settings lists it.
type connectedApp struct {
	ID        int64
	App       string
	Homepage  string
	Test      bool
	Character string
	Sees      []string // permissions
	Since     time.Time
	LastUsed  time.Time
}

func (p *portal) connectedApps(r *http.Request, accountID int64) []connectedApp {
	list, err := apiaccess.Consents(r.Context(), p.store.db, p.now(), accountID)
	if err != nil {
		p.log.Warn("connected apps not read", slog.Any("err", err))
	}
	var out []connectedApp
	for _, k := range list {
		out = append(out, connectedApp{ID: k.ID, App: k.App, Homepage: k.Homepage, Test: k.Environment == apiaccess.Test,
			Character: k.Player, Sees: k.Scope, Since: k.Since, LastUsed: k.LastUsed})
	}
	return out
}

// handleAppDisconnect asks for nothing but the session: the safe way to be
// wrong is that the app has to ask again.
func (p *portal) handleAppDisconnect(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "no such app", http.StatusBadRequest)
		return
	}
	found, err := apiaccess.EndConsent(r.Context(), p.store.db, acct.ID, id)
	if err != nil {
		p.log.Error("app not disconnected", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if found {
		p.auditApp(r, acct, "app.disconnect", fmt.Sprintf("consent=%d", id))
	}
	p.sessionsDone(w, r, "Disconnected: within ten seconds the app can see nothing more of that character. It may still have what it saw before: ask whoever makes it.")
}
