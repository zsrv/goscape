package account

import (
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

// The two endpoints software calls itself, without the person's browser: a
// code is exchanged for an ID token and an access token, and the access token
// for the same facts again.

// clientCredentials reads who a request to the token endpoint says it comes
// from. basic is whether it says so in the header.
func clientCredentials(r *http.Request) (id, secret string, basic bool, e *oidcError) {
	id, secret, basic = r.BasicAuth()
	if !basic {
		return r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), false, nil
	}
	if r.PostForm.Has("client_secret") {
		return "", "", true, &oidcError{"invalid_request", "the client proves itself twice, in the header and in the body"}
	}
	// The standard has both halves percent-encoded, and not every client does
	// it.
	if d, err := url.QueryUnescape(id); err == nil {
		id = d
	}
	if b := r.PostForm.Get("client_id"); b != "" && b != id {
		return "", "", true, &oidcError{"invalid_request", "two different client ids"}
	}
	return id, secret, true, nil
}

// oidcClientOf finds the client a request to the token endpoint comes from
// and checks its secret.
func (p *portal) oidcClientOf(r *http.Request) (*OIDCClient, *oidcError) {
	id, secret, basic, e := clientCredentials(r)
	if e != nil {
		return nil, e
	}
	client := p.oidc.clients[id]
	switch {
	case client == nil:
		return nil, &oidcError{"invalid_client", "unknown client"}
	case client.Public:
		if secret != "" {
			return nil, &oidcError{"invalid_client", "a public client has no secret"}
		}
		return client, nil
	case client.secretIs(secret):
		return client, nil
	}
	if d, err := url.QueryUnescape(secret); basic && err == nil && client.secretIs(d) {
		return client, nil
	}
	return nil, &oidcError{"invalid_client", "the client's secret is not right"}
}

// tokenError answers software that asked for a token, or to be rid of one.
func (p *portal) tokenError(w http.ResponseWriter, e oidcError) {
	status := http.StatusBadRequest
	if e.code == "invalid_client" {
		status = http.StatusUnauthorized
		w.Header().Set("WWW-Authenticate", `Basic realm="goscape"`)
	}
	p.writeJSON(w, status, map[string]string{"error": e.code, "error_description": e.description})
}

// handleToken is the token endpoint: one address for software that logs people
// in, for software that speaks for itself (apptoken.go) and for software that
// players let see something (appconsent.go), as the libraries they all use
// expect.
func (p *portal) handleToken(w http.ResponseWriter, r *http.Request) {
	anyOrigin(w)
	w.Header().Set("Cache-Control", "no-store")
	fail := func(e oidcError) {
		id, _, _ := r.BasicAuth()
		p.log.Info("oidc: no token given out", slog.String("client_id", cmp.Or(id, r.PostForm.Get("client_id"))),
			slog.String("error", e.code), slog.String("description", e.description))
		p.tokenError(w, e)
	}
	internal := func(what string, err error) {
		p.log.Error("oidc token: "+what, slog.Any("err", err))
		p.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
	}
	for _, values := range r.PostForm {
		if len(values) > 1 {
			fail(oidcError{"invalid_request", "a parameter is there twice"})
			return
		}
	}
	id, _, _, e := clientCredentials(r)
	if e != nil {
		fail(*e)
		return
	}
	switch grant := r.PostForm.Get("grant_type"); {
	case grant == "client_credentials":
		p.handleAppToken(w, r, fail, internal)
		return
	case p.loginClient(id) != nil:
		// Somebody who logs people in; the rest of this is theirs.
	case grant == "authorization_code" || grant == "refresh_token":
		p.handlePlayerToken(w, r, fail, internal)
		return
	default:
		fail(oidcError{"unsupported_grant_type", "only authorization_code, refresh_token and client_credentials are supported (the request must be a form)"})
		return
	}
	client, e := p.oidcClientOf(r)
	if e != nil {
		fail(*e)
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
	case "":
		fail(oidcError{"invalid_request", "grant_type is missing (the request must be a form)"})
		return
	default:
		fail(oidcError{"unsupported_grant_type", "only authorization_code and client_credentials are supported"})
		return
	}
	raw := r.PostForm.Get("code")
	if raw == "" {
		fail(oidcError{"invalid_request", "code is missing"})
		return
	}
	hash, now := HashToken(raw), p.now()
	code, err := p.store.OIDCCode(r.Context(), hash)
	if err != nil && !errors.Is(err, ErrNotFound) {
		internal("code", err)
		return
	}
	// One text for all of these: which it was is in the log.
	bad := oidcError{"invalid_grant", "the code is not good: it is unknown, used or run out, or was given out for something else"}
	refuse := func(why string) {
		p.log.Warn("oidc: code refused", slog.String("client_id", client.ID), slog.String("why", why))
		fail(bad)
	}
	if err != nil || code.ClientID != client.ID {
		refuse("unknown, or another client's")
		return
	}
	if code.Used {
		p.revokeOIDC(r, hash)
		refuse("used before; what it gave out is taken back")
		return
	}
	verifier := r.PostForm.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	switch {
	case !now.Before(code.ExpiresAt):
		refuse("run out")
		return
	case r.PostForm.Get("redirect_uri") != code.RedirectURI:
		refuse("redirect_uri is not the one the code was asked for with")
		return
	case code.Challenge == "" && verifier != "":
		// The software uses PKCE and its request arrived without:
		// somebody took it out.
		refuse("code_verifier without a code_challenge before")
		return
	case code.Challenge != "" && subtle.ConstantTimeCompare([]byte(b64(sum[:])), []byte(code.Challenge)) != 1:
		refuse("code_verifier does not fit")
		return
	}
	acct, err := p.store.AccountByID(r.Context(), code.AccountID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		internal("account", err)
		return
	}
	if err != nil || acct.Status != StatusActive {
		refuse("the account is disabled")
		return
	}
	claims, err := p.oidcClaims(r.Context(), acct, code.Scope)
	if err != nil {
		internal("claims", err)
		return
	}
	access, err := NewRawToken()
	if err != nil {
		internal("token", err)
		return
	}
	claims["iss"] = p.oidc.issuer
	claims["aud"] = client.ID
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(oidcTokenTTL).Unix()
	claims["auth_time"] = code.AuthTime.Unix()
	atHash := sha256.Sum256([]byte(access))
	claims["at_hash"] = b64(atHash[:16])
	if code.Nonce != "" {
		claims["nonce"] = code.Nonce
	}
	idToken, err := p.oidc.sign(claims)
	if err != nil {
		internal("signature", err)
		return
	}
	ok, err := p.store.RedeemOIDCCode(r.Context(), hash, code, HashToken(access), now, now.Add(oidcTokenTTL))
	if err != nil {
		internal("redeem", err)
		return
	}
	if !ok { // another request with the same code was faster
		p.revokeOIDC(r, hash)
		refuse("used at the same moment; what it gave out is taken back")
		return
	}
	p.writeJSON(w, http.StatusOK, struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
		IDToken     string `json:"id_token"`
		Scope       string `json:"scope"`
	}{access, "Bearer", int(oidcTokenTTL.Seconds()), idToken, code.Scope})
}

func (p *portal) revokeOIDC(r *http.Request, codeHash string) {
	if err := p.store.RevokeOIDCCode(r.Context(), codeHash); err != nil {
		p.log.Error("oidc: tokens not revoked", slog.Any("err", err))
	}
}

func (p *portal) handleOIDCUserinfo(w http.ResponseWriter, r *http.Request) {
	anyOrigin(w)
	w.Header().Set("Cache-Control", "no-store")
	unauthorized := func(challenge string) {
		w.Header().Set("Access-Control-Expose-Headers", "WWW-Authenticate")
		w.Header().Set("WWW-Authenticate", challenge)
		p.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
	}
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		unauthorized(`Bearer realm="goscape"`)
		return
	}
	const invalid = `Bearer realm="goscape", error="invalid_token", error_description="unknown or run out"`
	accountID, clientID, scope, err := p.store.OIDCToken(r.Context(), HashToken(strings.TrimSpace(token)), p.now())
	if errors.Is(err, ErrNotFound) || (err == nil && p.oidc.clients[clientID] == nil) {
		unauthorized(invalid)
		return
	}
	var acct *PortalAccount
	if err == nil {
		acct, err = p.store.AccountByID(r.Context(), accountID)
	}
	if err == nil && acct.Status != StatusActive {
		unauthorized(invalid)
		return
	}
	var claims map[string]any
	if err == nil {
		claims, err = p.oidcClaims(r.Context(), acct, scope)
	}
	if err != nil {
		p.log.Error("oidc userinfo", slog.Any("err", err))
		p.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	p.writeJSON(w, http.StatusOK, claims)
}
