package account

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The portal as an OpenID Connect provider: software that is not the
// operator's own website (a forum, a wiki, a chat server) logs people in with
// their portal account. It never sees the password; it is told who the person
// is, by a signed statement and at the userinfo endpoint.
//
// What is built is the part such software uses: the authorization code flow
// with PKCE, RS256 ID tokens, opaque access tokens that are good for userinfo
// and nothing else, and logout started by the software. The software is
// registered in the configuration (account.oidc.clients) and cannot register
// itself. There are no refresh tokens: a site keeps its own session, and asks
// again when it wants to know again.
//
//	GET      /.well-known/openid-configuration  what is where
//	GET      /oidc/jwks.json                    the signing keys
//	GET/POST /oidc/authorize                    oidc_authorize.go
//	POST     /oidc/authorize/answer             the owner's answer on that page
//	POST     /oidc/token                        oidc_token.go; for apps appconsent.go and apptoken.go
//	GET/POST /oidc/userinfo                     oidc_token.go
//	GET/POST /oidc/logout                       oidc_logout.go
//
// The subject is the portal account's id, which never changes and is never
// given out again. The name is that of the character the owner picked
// (displayname.go): it can change, so software has to key on the subject.

// OIDCConfig is the account.oidc section. Without clients there is no
// provider.
type OIDCConfig struct {
	// SigningKeys are PEM files with RSA private keys of at least 2048 bits.
	// The first one signs. The others are only published, so that a key can
	// be replaced without a moment at which software knows neither: add the
	// new one behind the old one, swap them after a day, drop the old one
	// another day later.
	SigningKeys []string `yaml:"signing_keys"`
	// Clients is the software that may log people in.
	Clients []OIDCClient `yaml:"clients"`
}

// OIDCClient is one piece of software that logs people in with their portal
// account.
type OIDCClient struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"` // what people are asked about
	// Secret is what the software proves itself with. Public software has
	// none, because it runs where people can read it (in their browser, on
	// their machine); it has to use PKCE instead.
	Secret string `yaml:"secret"`
	Public bool   `yaml:"public"`
	// RedirectURIs is where people are sent back to, to the letter.
	RedirectURIs []string `yaml:"redirect_uris"`
	// PostLogoutRedirectURIs is where they may be sent after logging out.
	PostLogoutRedirectURIs []string `yaml:"post_logout_redirect_uris"`
	// Email lets the software be told the person's address, when it asks.
	Email bool `yaml:"email"`
}

const (
	minOIDCSecret  = 32
	minOIDCKeyBits = 2048
	oidcCodeTTL    = time.Minute
	oidcTokenTTL   = time.Hour
)

// The scopes. Everything else asked for is left out of the answer.
const (
	scopeOpenID  = "openid"
	scopeProfile = "profile"
	scopeEmail   = "email"
	scopeGroups  = "groups"
)

var oidcScopes = []string{scopeOpenID, scopeProfile, scopeEmail, scopeGroups}

func (c *Config) validateOIDC() error {
	if len(c.OIDC.Clients) == 0 {
		return nil
	}
	if len(c.OIDC.SigningKeys) == 0 {
		return errors.New("account: oidc.signing_keys must name an RSA key file when oidc.clients is set (openssl genrsa -out oidc.pem 2048)")
	}
	seen := map[string]bool{}
	for i, cl := range c.OIDC.Clients {
		if cl.ID == "" || len(cl.ID) > 64 || strings.Trim(cl.ID, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.") != "" {
			return fmt.Errorf("account: oidc.clients[%d].id must be 1 to 64 letters, digits, dashes, dots and underscores, got %q", i, cl.ID)
		}
		bad := func(format string, args ...any) error {
			return fmt.Errorf("account: oidc client %q: "+format, append([]any{cl.ID}, args...)...)
		}
		switch {
		case seen[cl.ID]:
			return bad("the id is there twice")
		case strings.TrimSpace(cl.Name) == "":
			return bad("name must be set: people are asked whether to log in to it")
		case cl.Public && cl.Secret != "":
			return bad("a public client has no secret; leave out one of the two")
		case !cl.Public && len(cl.Secret) < minOIDCSecret:
			return bad("secret must be at least %d characters (openssl rand -hex 32), or public must be true", minOIDCSecret)
		case len(cl.RedirectURIs) == 0:
			return bad("redirect_uris must name at least one address")
		}
		seen[cl.ID] = true
		for _, u := range slices.Concat(cl.RedirectURIs, cl.PostLogoutRedirectURIs) {
			if err := c.checkClientURI(u); err != nil {
				return bad("%v", err)
			}
		}
	}
	return nil
}

// checkClientURI checks an address people are sent to with something in it
// that must not be read on the way.
func (c *Config) checkClientURI(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return fmt.Errorf("%q must be a complete address such as \"https://forum.example.com/auth/oidc/callback\"", raw)
	case u.Fragment != "" || strings.Contains(raw, "#") || u.User != nil:
		return fmt.Errorf("%q must have neither a #fragment nor a user name", raw)
	case strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r >= 0x7f || strings.ContainsRune("\"'<>\\*", r) }):
		return fmt.Errorf("%q has characters that do not belong in an address; it must be written out, without wildcards", raw)
	case u.Scheme == "http" && strings.HasPrefix(c.PublicURL, "https://") && !loopbackHost(u.Hostname()):
		return fmt.Errorf("%q must be https, as public_url is: over http anybody on the way can log in as the person", raw)
	}
	return nil
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// oidcProvider is the configured provider; nil when there is none.
type oidcProvider struct {
	issuer  string
	keys    []oidcKey // the first one signs
	clients map[string]*OIDCClient
}

type oidcKey struct {
	id  string
	key *rsa.PrivateKey
}

func newOIDCProvider(cfg Config) (*oidcProvider, error) {
	if len(cfg.OIDC.Clients) == 0 {
		return nil, nil
	}
	o := &oidcProvider{issuer: cfg.PublicURL, clients: map[string]*OIDCClient{}}
	for _, path := range cfg.OIDC.SigningKeys {
		key, err := readOIDCKey(path)
		if err != nil {
			return nil, fmt.Errorf("account: oidc.signing_keys: %s: %w", path, err)
		}
		o.keys = append(o.keys, oidcKey{id: keyID(&key.PublicKey), key: key})
	}
	if len(o.keys) == 0 {
		return nil, errors.New("account: oidc.signing_keys is empty")
	}
	for _, c := range cfg.OIDC.Clients {
		o.clients[c.ID] = &c
	}
	return o, nil
}

func readOIDCKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("not a PEM file")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		var any any
		if any, err = x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			key, _ = any.(*rsa.PrivateKey)
		}
	default:
		return nil, fmt.Errorf("a PEM file with a %q, want an unencrypted RSA private key", block.Type)
	}
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, errors.New("not an RSA key")
	}
	if n := key.N.BitLen(); n < minOIDCKeyBits {
		return nil, fmt.Errorf("a key of %d bits, want at least %d (the game's login key is too small for this)", n, minOIDCKeyBits)
	}
	return key, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	Kid string `json:"kid,omitempty"`
	N   string `json:"n"`
	E   string `json:"e"`
}

func publicJWK(k *rsa.PublicKey) jwk {
	return jwk{Kty: "RSA", N: b64(k.N.Bytes()), E: b64(big.NewInt(int64(k.E)).Bytes())}
}

// keyID is the key's RFC 7638 thumbprint: the same for the same key,
// whichever process loads it.
func keyID(k *rsa.PublicKey) string {
	j := publicJWK(k)
	sum := sha256.Sum256(fmt.Appendf(nil, `{"e":"%s","kty":"RSA","n":"%s"}`, j.E, j.N))
	return b64(sum[:])
}

// sign makes a JWT of claims.
func (o *oidcProvider) sign(claims map[string]any) (string, error) {
	k := o.keys[0]
	head, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": k.id})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	text := b64(head) + "." + b64(body)
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return text + "." + b64(sig), nil
}

// ownIDToken reads an ID token this provider made, however old: whom it is
// about and which client it was for.
func (o *oidcProvider) ownIDToken(raw string) (accountID int64, clientID string, ok bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return 0, "", false
	}
	var (
		bin  [3][]byte
		head struct{ Alg, Kid string }
		body struct{ Iss, Sub, Aud string }
	)
	for i, p := range parts {
		b, err := base64.RawURLEncoding.DecodeString(p)
		if err != nil {
			return 0, "", false
		}
		bin[i] = b
	}
	if json.Unmarshal(bin[0], &head) != nil || head.Alg != "RS256" {
		return 0, "", false
	}
	i := slices.IndexFunc(o.keys, func(k oidcKey) bool { return k.id == head.Kid })
	if i < 0 {
		return 0, "", false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&o.keys[i].key.PublicKey, crypto.SHA256, sum[:], bin[2]) != nil {
		return 0, "", false
	}
	if json.Unmarshal(bin[1], &body) != nil || body.Iss != o.issuer {
		return 0, "", false
	}
	accountID, err := strconv.ParseInt(body.Sub, 10, 64)
	return accountID, body.Aud, err == nil
}

// secretIs compares in constant time; a hash first, so that not even the
// length shows.
func (c *OIDCClient) secretIs(s string) bool {
	a, b := sha256.Sum256([]byte(s)), sha256.Sum256([]byte(c.Secret))
	return !c.Public && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func (p *portal) oidcRoutes(mux *http.ServeMux) {
	// Also without clients: these are for apps as well (apptoken.go,
	// appconsent.go).
	mux.HandleFunc("GET "+oidcAuthorizePath, p.public(p.handleAuthorize))
	mux.HandleFunc("POST "+oidcAuthorizePath, formToQuery)
	mux.HandleFunc("POST /oidc/authorize/character", p.public(p.handleConsentAnswer))
	mux.HandleFunc("POST /oidc/token", p.handleToken)
	mux.HandleFunc("OPTIONS /oidc/token", preflight)
	mux.HandleFunc("POST /oidc/revoke", p.handleRevoke)
	mux.HandleFunc("OPTIONS /oidc/revoke", preflight)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", p.handleOAuthMetadata)
	mux.HandleFunc("POST /settings/apps/disconnect", p.authed(p.handleAppDisconnect))
	if p.oidc == nil {
		return
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", p.handleOIDCDiscovery)
	mux.HandleFunc("GET /oidc/jwks.json", p.handleOIDCKeys)
	mux.HandleFunc("POST /oidc/authorize/answer", p.public(p.handleOIDCAnswer))
	mux.HandleFunc("GET /oidc/userinfo", p.handleOIDCUserinfo)
	mux.HandleFunc("POST /oidc/userinfo", p.handleOIDCUserinfo)
	mux.HandleFunc("GET /oidc/logout", p.public(p.handleOIDCLogout))
	mux.HandleFunc("POST /oidc/logout", formToQuery)
	mux.HandleFunc("POST /oidc/logout/confirm", p.public(p.handleOIDCLogoutConfirm))
	mux.HandleFunc("OPTIONS /oidc/userinfo", preflight)
	mux.HandleFunc("POST /settings/sites/disconnect", p.authed(p.handleSiteDisconnect))
}

// preflight lets scripts of every site send the request they are asking about.
func preflight(w http.ResponseWriter, _ *http.Request) {
	anyOrigin(w)
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

// formToQuery turns a request posted by another site into a GET. The browser
// does not send the session cookie with such a post, so answering it would be
// answering a stranger.
func formToQuery(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, r.URL.Path+"?"+r.PostForm.Encode(), http.StatusSeeOther)
}

// anyOrigin lets scripts of every site read the reply. It is for the
// endpoints that go by what the request itself carries and never by a cookie.
func anyOrigin(w http.ResponseWriter) { w.Header().Set("Access-Control-Allow-Origin", "*") }

func (p *portal) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		p.log.Warn("json reply: write", slog.Any("err", err))
	}
}

func (p *portal) handleOIDCDiscovery(w http.ResponseWriter, _ *http.Request) {
	base := p.oidc.issuer
	anyOrigin(w)
	w.Header().Set("Cache-Control", "public, max-age=300")
	p.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + "/oidc/authorize",
		"token_endpoint":                                 base + "/oidc/token",
		"userinfo_endpoint":                              base + "/oidc/userinfo",
		"jwks_uri":                                       base + "/oidc/jwks.json",
		"end_session_endpoint":                           base + "/oidc/logout",
		"scopes_supported":                               oidcScopes,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "client_credentials"},
		"subject_types_supported":                        []string{"public"},
		"id_token_signing_alg_values_supported":          []string{"RS256"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "client_secret_post", "none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"prompt_values_supported":                        []string{"none", "login", "consent", "select_account"},
		"claims_supported":                               []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "at_hash", "name", "nickname", "preferred_username", "email", "email_verified", "groups"},
		"authorization_response_iss_parameter_supported": true,
		"claims_parameter_supported":                     false,
		"request_parameter_supported":                    false,
		"request_uri_parameter_supported":                false,
	})
}

func (p *portal) handleOIDCKeys(w http.ResponseWriter, _ *http.Request) {
	keys := []jwk{}
	for _, k := range p.oidc.keys {
		j := publicJWK(&k.key.PublicKey)
		j.Use, j.Alg, j.Kid = "sig", "RS256", k.id
		keys = append(keys, j)
	}
	anyOrigin(w)
	w.Header().Set("Cache-Control", "public, max-age=300")
	p.writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// oidcClaims is what a client is told about an account: the same in the ID
// token and at the userinfo endpoint, since software reads one or the other.
//
// groups says that the person is staff, for a forum to give them its own
// moderator's rights. It is about the character whose name they go by and no
// other: a staff member who goes by the name of a personal character is
// nobody special there, as in the game. It also needs what the game needs of
// a staff character, an authenticator app on the account.
func (p *portal) oidcClaims(ctx context.Context, acct *PortalAccount, scope string) (map[string]any, error) {
	has := strings.Fields(scope)
	claims := map[string]any{"sub": strconv.FormatInt(acct.ID, 10)}
	ch, err := p.store.DisplayName(ctx, acct.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if slices.Contains(has, scopeProfile) && ch != nil {
		claims["preferred_username"] = ch.Username
		claims["name"] = shownName(ch.Username)
		claims["nickname"] = shownName(ch.Username)
	}
	if slices.Contains(has, scopeEmail) {
		claims["email"] = acct.Email
		claims["email_verified"] = acct.EmailVerified
	}
	if slices.Contains(has, scopeGroups) {
		groups := []string{}
		if ch != nil {
			level, err := p.store.StaffLevel(ctx, ch.GameAccountID)
			if err != nil {
				return nil, err
			}
			if level > 0 && !slices.Contains(p.staffWithoutTwoFactor(ctx, acct.ID), ch.Username) {
				groups = append(groups, "staff", fmt.Sprintf("staff-%d", level))
			}
		}
		claims["groups"] = groups
	}
	return claims, nil
}

// connectedSite is a client an owner agreed to, as Settings lists it.
type connectedSite struct {
	ID       string
	Name     string
	Since    time.Time
	LastUsed time.Time
}

func (p *portal) connectedSites(ctx context.Context, accountID int64) []connectedSite {
	if p.oidc == nil {
		return nil
	}
	grants, err := p.store.OIDCGrants(ctx, accountID)
	if err != nil {
		p.log.Warn("connected sites not read", slog.Any("err", err))
	}
	var out []connectedSite
	for _, g := range grants {
		s := connectedSite{ID: g.ClientID, Name: g.ClientID, Since: g.GrantedAt, LastUsed: g.LastUsedAt}
		if c := p.oidc.clients[g.ClientID]; c != nil {
			s.Name = c.Name
		}
		out = append(out, s)
	}
	return out
}

func (p *portal) handleSiteDisconnect(w http.ResponseWriter, r *http.Request) {
	acct, id := ctxAccount(r), r.FormValue("client")
	found, err := p.store.DeleteOIDCGrant(r.Context(), acct.ID, id)
	if err != nil {
		p.log.Error("site not disconnected", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if found {
		p.auditOIDC(r, acct, "oidc.disconnect", id)
	}
	p.sessionsDone(w, r, "Disconnected. That site asks for your permission again the next time you log in to it. If you are logged in there now, log out there too.")
}

func (p *portal) auditOIDC(r *http.Request, acct *PortalAccount, action, clientID string) {
	if err := p.store.AppendAudit(r.Context(), acct.ID, action, accountTarget(acct.ID),
		fmt.Sprintf("client=%s; ip=%s", clientID, p.clientIP(r))); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
}
