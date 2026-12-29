package account

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The authorization endpoint, for the software that logs people in: it sends a
// person here, and the person is sent back with a code. On the way they log
// in, if they are not, and are asked once per software whether it may be told
// who they are, and by which name. (For apps, which are told something else
// and are asked for something else, see appconsent.go.)
//
// A request that does not name a known client, or an address of that client to
// the letter, is answered with a page and never with a redirect: whoever made
// it up would be choosing where people are sent.

const (
	oidcAuthorizePath = "/oidc/authorize"
	// maxOIDCQuery bounds a request, which has to fit into a returnTo.
	maxOIDCQuery = 3000
	// loginAfterMax is how long ago a person can have been sent to log in
	// for the login to be the answer to that.
	loginAfterMax = time.Hour
	// loginAfterParam is the portal's own addition to a request that it
	// carries through the login pages: when it sent the person there. A
	// session made after that is a login for this request, which is what
	// prompt=login and max_age ask for.
	loginAfterParam = "login_after"
)

// oidcRequest is an authorization request that can be answered.
type oidcRequest struct {
	query       url.Values
	client      *OIDCClient
	redirectURI string
	state       string
	scope       string // what is granted of what was asked for
	nonce       string
	challenge   string
	prompt      []string
	maxAge      time.Duration // -1: not given
	loginAfter  time.Time     // zero: not given, or too long ago
}

// oidcError is an error code of OAuth or OpenID Connect with words for the
// person setting the software up.
type oidcError struct{ code, description string }

// back is the address that takes the person back to the client with params.
func (q *oidcRequest) back(issuer string, params url.Values) string {
	return backTo(q.redirectURI, issuer, q.state, params)
}

// backTo is the address that takes a person back to a client, with params.
func backTo(redirectURI, issuer, state string, params url.Values) string {
	params.Set("iss", issuer)
	if state != "" {
		params.Set("state", state)
	}
	sep := "?"
	if strings.Contains(redirectURI, "?") {
		sep = "&"
	}
	return redirectURI + sep + params.Encode()
}

func (q *oidcRequest) errorURL(issuer string, e oidcError) string {
	return q.back(issuer, url.Values{"error": {e.code}, "error_description": {e.description}})
}

// parseOIDCRequest reads a request. A non-empty page is what to tell the
// person instead of answering; a non-nil error goes back to the client.
func (p *portal) parseOIDCRequest(query url.Values) (q *oidcRequest, page string, e *oidcError) {
	client := p.oidc.clients[query.Get("client_id")]
	if client == nil || len(query["client_id"]) != 1 {
		return nil, "The site that sent you here is not registered with this server (client_id).", nil
	}
	redirect := query.Get("redirect_uri")
	if !slices.Contains(client.RedirectURIs, redirect) || len(query["redirect_uri"]) != 1 {
		return nil, client.Name + " asked for you to be sent to an address that is not registered for it (redirect_uri).", nil
	}
	q = &oidcRequest{query: query, client: client, redirectURI: redirect, state: query.Get("state"), nonce: query.Get("nonce"),
		challenge: query.Get("code_challenge"), prompt: strings.Fields(query.Get("prompt")), maxAge: -1}
	fail := func(code, description string) (*oidcRequest, string, *oidcError) {
		return q, "", &oidcError{code, description}
	}
	for name, values := range query {
		if len(values) > 1 {
			return fail("invalid_request", "a parameter is there twice: "+strconv.QuoteToASCII(name))
		}
	}
	switch {
	case len(query.Encode()) > maxOIDCQuery:
		return fail("invalid_request", "the request is too long")
	case query.Has("request"):
		return fail("request_not_supported", "request objects are not supported")
	case query.Has("request_uri"):
		return fail("request_uri_not_supported", "request objects are not supported")
	case query.Has("registration"):
		return fail("registration_not_supported", "clients are registered in the server's configuration")
	case query.Get("response_type") == "":
		return fail("invalid_request", "response_type is missing")
	case query.Get("response_type") != "code":
		return fail("unsupported_response_type", "only response_type=code is supported")
	case query.Has("response_mode") && query.Get("response_mode") != "query":
		return fail("invalid_request", "only response_mode=query is supported")
	}

	asked := strings.Fields(query.Get("scope"))
	if !slices.Contains(asked, scopeOpenID) {
		return fail("invalid_scope", "the scope must contain openid")
	}
	var scope []string
	for _, s := range oidcScopes {
		if slices.Contains(asked, s) && (s != scopeEmail || client.Email) {
			scope = append(scope, s)
		}
	}
	q.scope = strings.Join(scope, " ")

	method := query.Get("code_challenge_method")
	switch sum, err := base64.RawURLEncoding.DecodeString(q.challenge); {
	case q.challenge == "" && method != "":
		return fail("invalid_request", "code_challenge is missing")
	case q.challenge == "" && client.Public:
		return fail("invalid_request", "a public client has to use PKCE: code_challenge is missing")
	case q.challenge != "" && method != "S256":
		return fail("invalid_request", "only code_challenge_method=S256 is supported")
	case q.challenge != "" && (err != nil || len(sum) != 32):
		return fail("invalid_request", "code_challenge is not a SHA-256 hash in base64url")
	}

	for _, v := range q.prompt {
		if !slices.Contains([]string{"none", "login", "consent", "select_account"}, v) {
			return fail("invalid_request", "unknown prompt value")
		}
	}
	if slices.Contains(q.prompt, "none") && len(q.prompt) > 1 {
		return fail("invalid_request", "prompt=none cannot be combined")
	}
	if v := query.Get("max_age"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n < 0 {
			return fail("invalid_request", "max_age is not a number of seconds")
		}
		q.maxAge = time.Duration(n) * time.Second
	}
	if ms, err := strconv.ParseInt(query.Get(loginAfterParam), 10, 64); err == nil {
		if at := time.UnixMilli(ms); time.Since(at) < loginAfterMax {
			q.loginAfter = at
		}
	}
	return q, "", nil
}

// loginIsRecent reports whether a login at authTime answers the request.
func (q *oidcRequest) loginIsRecent(authTime time.Time) bool {
	if !q.loginAfter.IsZero() && !authTime.Before(q.loginAfter) {
		return true
	}
	if slices.Contains(q.prompt, "login") || slices.Contains(q.prompt, "select_account") {
		return false
	}
	return q.maxAge < 0 || time.Since(authTime) <= q.maxAge
}

// oidcRefuse answers a request that cannot be answered to the client.
func (p *portal) oidcRefuse(w http.ResponseWriter, r *http.Request, msg string) {
	p.log.Warn("oidc: a request was refused", slog.String("why", msg),
		slog.String("client_id", r.FormValue("client_id")), slog.String("redirect_uri", r.FormValue("redirect_uri")))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	p.render(w, r, "message.html", msg)
}

// readOIDCRequest parses query and answers the request itself when it returns
// nil.
func (p *portal) readOIDCRequest(w http.ResponseWriter, r *http.Request, query url.Values) *oidcRequest {
	w.Header().Set("Cache-Control", "no-store")
	q, page, e := p.parseOIDCRequest(query)
	if page != "" {
		p.oidcRefuse(w, r, page)
		return nil
	}
	if e != nil {
		p.oidcError(w, r, q, *e)
		return nil
	}
	return q
}

// oidcError sends the person back to the client with an error.
func (p *portal) oidcError(w http.ResponseWriter, r *http.Request, q *oidcRequest, e oidcError) {
	p.log.Info("oidc: request not granted", slog.String("client_id", q.client.ID), slog.String("error", e.code), slog.String("description", e.description))
	p.leave(w, r, q.errorURL(p.oidc.issuer, e))
}

// leave sends the person to another site. After a form it does so with a page
// that goes on by itself: a browser holds the redirects that follow a form to
// the page's form-action (see contentSecurityPolicy), all of them, the ones
// the other site adds included, and those the portal cannot know.
func (p *portal) leave(w http.ResponseWriter, r *http.Request, to string) {
	if r.Method == http.MethodGet {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, r, "continue.html", to)
}

// goOn sends the person on to a page of the portal, or to an address that
// passed returnTarget, after a form. A login for another site ends there, and
// leaves by the authorization endpoint; see leave.
func (p *portal) goOn(w http.ResponseWriter, r *http.Request, to string) {
	if strings.HasPrefix(to, oidcAuthorizePath+"?") {
		p.leave(w, r, to)
		return
	}
	http.Redirect(w, r, to, http.StatusFound)
}

// oidcLogin sends the person to the login page and back here.
func (p *portal) oidcLogin(w http.ResponseWriter, r *http.Request, q *oidcRequest) {
	q.query.Set(loginAfterParam, strconv.FormatInt(time.Now().UnixMilli(), 10))
	to := url.Values{"returnTo": {oidcAuthorizePath + "?" + q.query.Encode()}, "msg": {"Log in to go on to " + q.client.Name + "."}}
	if ctxAccount(r) != nil {
		to.Set("again", "1")
	}
	http.Redirect(w, r, "/login?"+to.Encode(), http.StatusSeeOther)
}

// oidcAuthTime is when the browser's session was logged in.
func (p *portal) oidcAuthTime(r *http.Request) (time.Time, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return time.Time{}, err
	}
	return p.store.SessionCreatedAt(r.Context(), HashToken(c.Value))
}

// oidcAskPage is what authorize.html shows.
type oidcAskPage struct {
	Client  string
	Host    string // of the address the person goes back to
	Email   string // "" when the client is not told it
	Staff   bool   // the client asks whether the person is staff
	Names   []nameChoice
	Request string // the request, for the form to carry
	Return  string // the request as an address, for the page to come back to
	Err     string
}

func (p *portal) askOIDC(w http.ResponseWriter, r *http.Request, q *oidcRequest, names []nameChoice, errMsg string) {
	u, _ := url.Parse(q.redirectURI)
	scope := strings.Fields(q.scope)
	page := oidcAskPage{
		Client: q.client.Name, Host: u.Host, Names: names, Err: errMsg,
		Staff:   slices.Contains(scope, scopeGroups),
		Request: q.query.Encode(), Return: oidcAuthorizePath + "?" + q.query.Encode(),
	}
	if slices.Contains(scope, scopeEmail) {
		page.Email = ctxAccount(r).Email
	}
	p.render(w, r, "authorize.html", page)
}

func (p *portal) handleOIDCAuthorize(w http.ResponseWriter, r *http.Request) {
	q := p.readOIDCRequest(w, r, r.URL.Query())
	if q == nil {
		return
	}
	silent := slices.Contains(q.prompt, "none")
	acct := ctxAccount(r)
	var authTime time.Time
	if acct != nil {
		var err error
		if authTime, err = p.oidcAuthTime(r); err != nil {
			p.oidcInternal(w, r, "session time", err)
			return
		}
	}
	if acct == nil || !q.loginIsRecent(authTime) {
		if silent {
			p.oidcError(w, r, q, oidcError{"login_required", "the person is not logged in"})
			return
		}
		p.oidcLogin(w, r, q)
		return
	}
	names, current, err := p.nameChoices(r.Context(), acct.ID)
	if err != nil {
		p.oidcInternal(w, r, "names", err)
		return
	}
	agreed, err := p.store.OIDCGrantScope(r.Context(), acct.ID, q.client.ID)
	if err != nil {
		p.oidcInternal(w, r, "grant", err)
		return
	}
	covered := agreed != ""
	for s := range strings.FieldsSeq(q.scope) {
		covered = covered && slices.Contains(strings.Fields(agreed), s)
	}
	if covered && current != "" && !slices.Contains(q.prompt, "consent") {
		p.grantOIDC(w, r, q, authTime)
		return
	}
	if silent {
		p.oidcError(w, r, q, oidcError{"consent_required", "the person has not agreed to log in to this site yet"})
		return
	}
	p.askOIDC(w, r, q, names, "")
}

// handleOIDCAnswer takes the owner's answer. The request came along in the
// form and is checked again from the start, so a changed one gains nothing.
func (p *portal) handleOIDCAnswer(w http.ResponseWriter, r *http.Request) {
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
	q := p.readOIDCRequest(w, r, query)
	if q == nil {
		return
	}
	authTime, err := p.oidcAuthTime(r)
	if err != nil {
		p.oidcInternal(w, r, "session time", err)
		return
	}
	if !q.loginIsRecent(authTime) {
		p.oidcLogin(w, r, q)
		return
	}
	if r.PostFormValue("answer") != "yes" {
		p.oidcError(w, r, q, oidcError{"access_denied", "the person did not agree"})
		return
	}
	if !p.pickDisplayName(w, r, func(msg string) {
		names, _, err := p.nameChoices(r.Context(), acct.ID)
		if err != nil {
			p.oidcInternal(w, r, "names", err)
			return
		}
		p.askOIDC(w, r, q, names, msg)
	}) {
		return
	}
	agreed, err := p.store.OIDCGrantScope(r.Context(), acct.ID, q.client.ID)
	if err != nil {
		p.oidcInternal(w, r, "grant", err)
		return
	}
	all := strings.Fields(agreed)
	for s := range strings.FieldsSeq(q.scope) {
		if !slices.Contains(all, s) {
			all = append(all, s)
		}
	}
	if err := p.store.PutOIDCGrant(r.Context(), acct.ID, q.client.ID, strings.Join(all, " "), p.now()); err != nil {
		p.oidcInternal(w, r, "grant", err)
		return
	}
	if len(all) != len(strings.Fields(agreed)) {
		p.auditOIDC(r, acct, "oidc.connect", q.client.ID)
	}
	p.grantOIDC(w, r, q, authTime)
}

// grantOIDC gives the client its code.
func (p *portal) grantOIDC(w http.ResponseWriter, r *http.Request, q *oidcRequest, authTime time.Time) {
	raw, err := NewRawToken()
	if err != nil {
		p.oidcInternal(w, r, "code", err)
		return
	}
	now := p.now()
	if err := p.store.CreateOIDCCode(r.Context(), HashToken(raw), oidcCode{
		AccountID: ctxAccount(r).ID, ClientID: q.client.ID, RedirectURI: q.redirectURI, Scope: q.scope,
		Nonce: q.nonce, Challenge: q.challenge, AuthTime: authTime, ExpiresAt: now.Add(oidcCodeTTL),
	}, now); err != nil {
		p.oidcInternal(w, r, "code", err)
		return
	}
	p.leave(w, r, q.back(p.oidc.issuer, url.Values{"code": {raw}}))
}

func (p *portal) oidcInternal(w http.ResponseWriter, _ *http.Request, what string, err error) {
	if errors.Is(err, ErrNotFound) || errors.Is(err, http.ErrNoCookie) {
		// The session ended between the middleware and here.
		http.Error(w, "you were logged out in the meantime — go back and try again", http.StatusForbidden)
		return
	}
	p.log.Error("oidc: "+what, slog.Any("err", err))
	http.Error(w, "internal error", http.StatusInternalServerError)
}
