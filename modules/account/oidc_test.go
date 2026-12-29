package account

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"html"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	forumSecret = "0123456789abcdef0123456789abcdef"
	forumBack   = "https://forum.test/auth/callback"
	wikiBack    = "https://wiki.test/cb?via=portal"
	appBack     = "http://127.0.0.1:7777/cb"
	verifier    = "a-verifier-that-is-long-enough-to-be-one-0123456789"
)

var testOIDCKeys = sync.OnceValue(func() []*rsa.PrivateKey {
	var out []*rsa.PrivateKey
	for range 2 {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		out = append(out, k)
	}
	return out
})

func writeKey(t *testing.T, k *rsa.PrivateKey, pkcs8 bool) string {
	t.Helper()
	block := &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}
	if pkcs8 {
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		block = &pem.Block{Type: "PRIVATE KEY", Bytes: der}
	}
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func testOIDCConfig(t *testing.T) OIDCConfig {
	return OIDCConfig{
		SigningKeys: []string{writeKey(t, testOIDCKeys()[0], false), writeKey(t, testOIDCKeys()[1], true)},
		Clients: []OIDCClient{
			{ID: "forum", Name: "The Forum", Secret: forumSecret, RedirectURIs: []string{forumBack}, Email: true,
				PostLogoutRedirectURIs: []string{"https://forum.test/bye"}},
			{ID: "wiki", Name: "The Wiki", Secret: forumSecret + "+/%2B", RedirectURIs: []string{wikiBack}},
			{ID: "app", Name: "The App", Public: true, RedirectURIs: []string{appBack}},
		},
	}
}

// oidcWorld is a provider, an account with characters, and a browser that is
// logged in as it.
type oidcWorld struct {
	*testing.T
	p       *portal
	s       *Store
	base    string
	browser *http.Client
	id      int64
	raw     string // the browser's session token
}

func newOIDCWorld(t *testing.T, characters ...string) *oidcWorld {
	t.Helper()
	p, s, _, _, id, raw := authedPortal(t)
	cfg := p.cfg
	cfg.OIDC = testOIDCConfig(t)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	var err error
	if p, err = newPortal(cfg, s, &recordingMailer{}, testLogger(t)); err != nil {
		t.Fatal(err)
	}
	srv, client := portalClient(t, p)
	u, _ := url.Parse(srv.URL)
	client.Jar.SetCookies(u, []*http.Cookie{{Name: sessionCookieName, Value: raw, Path: "/"}})
	for _, name := range characters {
		if _, err := s.CreateCharacter(t.Context(), id, name, 5); err != nil {
			t.Fatal(err)
		}
	}
	return &oidcWorld{T: t, p: p, s: s, base: srv.URL, browser: client, id: id, raw: raw}
}

func (w *oidcWorld) request(more url.Values) url.Values {
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {"forum"}, "redirect_uri": {forumBack}, "response_type": {"code"},
		"scope": {"openid profile email groups offline_access"}, "state": {"st&te"}, "nonce": {"n0nce"},
		"code_challenge": {b64(sum[:])}, "code_challenge_method": {"S256"}}
	for k, v := range more {
		if v == nil {
			q.Del(k)
			continue
		}
		q[k] = v
	}
	return q
}

func (w *oidcWorld) get(path string) (*http.Response, string) {
	w.Helper()
	resp, err := w.browser.Get(w.base + path)
	if err != nil {
		w.Fatal(err)
	}
	return resp, readBody(w.T, resp)
}

func (w *oidcWorld) post(path string, form url.Values) (*http.Response, string) {
	w.Helper()
	f := cloneValues(form)
	if f.Get("csrf") == "" {
		f.Set("csrf", csrfToken(w.raw))
	}
	resp := postForm(w.T, w.browser, w.base+path, f)
	return resp, readBody(w.T, resp)
}

var refreshRE = regexp.MustCompile(`<meta http-equiv="refresh" content="0;url=([^"]*)">`)

// sentTo is where a reply sends the browser, by redirect or by the page that
// goes on by itself; nil when it stays.
func (w *oidcWorld) sentTo(resp *http.Response, body string) *url.URL {
	w.Helper()
	to := resp.Header.Get("Location")
	if m := refreshRE.FindStringSubmatch(body); m != nil {
		to = html.UnescapeString(m[1])
	}
	if to == "" {
		return nil
	}
	u, err := url.Parse(to)
	if err != nil {
		w.Fatal(err)
	}
	return u
}

// authorize asks for a code and answers the question if there is one.
func (w *oidcWorld) authorize(q url.Values) url.Values {
	w.Helper()
	resp, body := w.get("/oidc/authorize?" + q.Encode())
	to := w.sentTo(resp, body)
	if to == nil {
		resp, body = w.answer(q, "yes")
		to = w.sentTo(resp, body)
	}
	if to == nil {
		w.Fatalf("nowhere to go: %d %q", resp.StatusCode, body)
	}
	if back := to.Scheme + "://" + to.Host + to.Path; !strings.HasPrefix(q.Get("redirect_uri"), back) {
		w.Fatalf("sent to %s", to)
	}
	return to.Query()
}

func (w *oidcWorld) answer(q url.Values, answer string) (*http.Response, string) {
	w.Helper()
	chars, err := w.s.CharactersByAccount(w.Context(), w.id)
	if err != nil {
		w.Fatal(err)
	}
	name := ""
	if len(chars) > 0 {
		name = strconv.FormatInt(chars[0].ID, 10)
	}
	return w.post("/oidc/authorize/answer", url.Values{"request": {q.Encode()}, "answer": {answer}, "name": {name}})
}

type tokenReply struct {
	Status           int
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int    `json:"expires_in"`
	IDToken          string `json:"id_token"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// exchange calls the token endpoint as the forum, or as form and user say.
func (w *oidcWorld) exchange(code string, more url.Values, user ...string) tokenReply {
	w.Helper()
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {forumBack}, "code_verifier": {verifier}}
	for k, v := range more {
		if v == nil {
			form.Del(k)
			continue
		}
		form[k] = v
	}
	req, _ := http.NewRequestWithContext(w.Context(), http.MethodPost, w.base+"/oidc/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user == nil {
		user = []string{"forum", forumSecret}
	}
	if user[0] != "" {
		req.SetBasicAuth(user[0], user[1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.Fatal(err)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		w.Error("a token reply can be cached")
	}
	out := tokenReply{Status: resp.StatusCode}
	if err := json.Unmarshal([]byte(readBody(w.T, resp)), &out); err != nil {
		w.Fatal(err)
	}
	return out
}

func (w *oidcWorld) userinfo(token string) (int, map[string]any) {
	w.Helper()
	req, _ := http.NewRequestWithContext(w.Context(), http.MethodGet, w.base+"/oidc/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(readBody(w.T, resp)), &out); err != nil {
		w.Fatal(err)
	}
	return resp.StatusCode, out
}

// readIDToken checks the signature with the keys the provider publishes, as a
// client does, and returns the claims.
func (w *oidcWorld) readIDToken(raw string) map[string]any {
	w.Helper()
	_, body := w.get("/oidc/jwks.json")
	var set struct{ Keys []jwk }
	if err := json.Unmarshal([]byte(body), &set); err != nil {
		w.Fatal(err)
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		w.Fatalf("not a JWT: %q", raw)
	}
	dec := func(s string) []byte {
		b, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			w.Fatal(err)
		}
		return b
	}
	var head struct{ Alg, Kid string }
	if err := json.Unmarshal(dec(parts[0]), &head); err != nil || head.Alg != "RS256" {
		w.Fatalf("header: %+v %v", head, err)
	}
	i := slices.IndexFunc(set.Keys, func(k jwk) bool { return k.Kid == head.Kid })
	if i < 0 {
		w.Fatalf("the key %q is not published", head.Kid)
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(dec(set.Keys[i].N)), E: int(new(big.Int).SetBytes(dec(set.Keys[i].E)).Int64())}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], dec(parts[2])); err != nil {
		w.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(dec(parts[1]), &claims); err != nil {
		w.Fatal(err)
	}
	return claims
}

func TestOIDC_Login(t *testing.T) {
	w := newOIDCWorld(t, "mod_ash", "ash")
	q := w.request(nil)

	// The first time the owner is asked, and told what the site learns.
	resp, body := w.get("/oidc/authorize?" + q.Encode())
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("authorize: %d", resp.StatusCode)
	}
	for _, want := range []string{"The Forum", "forum.test", "a@example.com", "Mod Ash", ">Ash<", "is staff"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q: %q", want, body)
		}
	}
	chars, _ := w.s.CharactersByAccount(t.Context(), w.id)
	resp, body = w.post("/oidc/authorize/answer", url.Values{"request": {q.Encode()}, "answer": {"yes"}, "name": {strconv.FormatInt(chars[1].ID, 10)}})
	to := w.sentTo(resp, body)
	if resp.StatusCode != http.StatusOK || to == nil || !strings.HasPrefix(to.String(), forumBack+"?") {
		t.Fatalf("answer: %d %v, want a page that goes on to the forum: %q", resp.StatusCode, to, body)
	}
	back := to.Query()
	if back.Get("state") != "st&te" || back.Get("iss") != "http://portal.test" || back.Get("code") == "" {
		t.Fatalf("back with %v", back)
	}

	tok := w.exchange(back.Get("code"), nil)
	if tok.Status != http.StatusOK || tok.TokenType != "Bearer" || tok.ExpiresIn != 3600 || tok.Scope != "openid profile email groups" {
		t.Fatalf("token: %+v", tok)
	}
	claims := w.readIDToken(tok.IDToken)
	sub := strconv.FormatInt(w.id, 10)
	for k, want := range map[string]any{"iss": "http://portal.test", "aud": "forum", "sub": sub, "nonce": "n0nce",
		"name": "Ash", "nickname": "Ash", "preferred_username": "ash", "email": "a@example.com", "email_verified": true} {
		if claims[k] != want {
			t.Errorf("claim %s = %v, want %v", k, claims[k], want)
		}
	}
	atHash := sha256.Sum256([]byte(tok.AccessToken))
	if claims["at_hash"] != b64(atHash[:16]) {
		t.Errorf("at_hash %v", claims["at_hash"])
	}
	now := float64(time.Now().Unix())
	if iat, exp, at := claims["iat"].(float64), claims["exp"].(float64), claims["auth_time"].(float64); iat > now || iat < now-60 || exp != iat+3600 || at > now || at < now-60 {
		t.Errorf("times: %v %v %v", iat, exp, at)
	}
	status, info := w.userinfo(tok.AccessToken)
	if status != http.StatusOK || info["sub"] != sub || info["name"] != "Ash" || info["email"] != "a@example.com" || info["iss"] != nil {
		t.Errorf("userinfo: %d %v", status, info)
	}

	// From then on nobody is asked, and it is a plain redirect.
	resp, body = w.get("/oidc/authorize?" + w.request(url.Values{"prompt": {"none"}}).Encode())
	if to := w.sentTo(resp, body); resp.StatusCode != http.StatusFound || to == nil || to.Query().Get("code") == "" {
		t.Fatalf("the second time: %d %v", resp.StatusCode, to)
	}
	// But for software that asks for more than was agreed to, or asks for it.
	resp, _ = w.get("/oidc/authorize?" + w.request(url.Values{"prompt": {"consent"}}).Encode())
	if resp.StatusCode != http.StatusOK {
		t.Errorf("prompt=consent: %d", resp.StatusCode)
	}
	if a := auditActions(t, w.s, "oidc.connect"); len(a) != 1 || !strings.Contains(a[0].Details, "client=forum") {
		t.Errorf("audit: %+v", a)
	}
}

// What a client is told depends on what it asked for and what it may have.
func TestOIDC_Scopes(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	claimsOf := func(client, secret, back, scope string) (string, map[string]any) {
		t.Helper()
		got := w.authorize(w.request(url.Values{"client_id": {client}, "redirect_uri": {back}, "scope": {scope}}))
		tok := w.exchange(got.Get("code"), url.Values{"redirect_uri": {back}}, client, secret)
		if tok.Status != http.StatusOK {
			t.Fatalf("%s: %+v", client, tok)
		}
		_, info := w.userinfo(tok.AccessToken)
		claims := w.readIDToken(tok.IDToken)
		for k, v := range info {
			if fmt.Sprint(claims[k]) != fmt.Sprint(v) {
				t.Errorf("%s: %v in the ID token, %v at userinfo", k, claims[k], v)
			}
		}
		return tok.Scope, info
	}
	if scope, info := claimsOf("forum", forumSecret, forumBack, "openid"); scope != "openid" || len(info) != 1 {
		t.Errorf("openid alone: %q %v", scope, info)
	}
	// Agreed to openid, asked again for the rest.
	if resp, _ := w.get("/oidc/authorize?" + w.request(nil).Encode()); resp.StatusCode != http.StatusOK {
		t.Errorf("more than was agreed to: %d, want a question", resp.StatusCode)
	}
	// This client is not configured for addresses. Its secret, sent without
	// the percent-encoding the standard asks for, has characters it changes.
	scope, info := claimsOf("wiki", forumSecret+"+/%2B", wikiBack, "openid profile email")
	if _, there := info["email"]; there || scope != "openid profile" || info["name"] != "Ash" {
		t.Errorf("a client that may not have the address: %q %v", scope, info)
	}
	got := w.authorize(w.request(url.Values{"client_id": {"wiki"}, "redirect_uri": {wikiBack}, "scope": {"openid"}}))
	if got.Get("via") != "portal" {
		t.Errorf("the query of the registered address is gone: %v", got)
	}
	if tok := w.exchange(got.Get("code"), url.Values{"redirect_uri": {wikiBack}}, "wiki", url.QueryEscape(forumSecret+"+/%2B")); tok.Status != http.StatusOK {
		t.Errorf("the secret percent-encoded: %+v", tok)
	}
}

// groups is about the character whose name the person goes by, and needs what
// the game needs of a staff character.
func TestOIDC_StaffGroups(t *testing.T) {
	w := newOIDCWorld(t, "mod_ash", "ash")
	setStaffLevel(t, w.s, "mod_ash", 2)
	acct, _ := w.s.AccountByID(t.Context(), w.id)
	chars, _ := w.s.CharactersByAccount(t.Context(), w.id)
	groups := func(as int) string {
		t.Helper()
		if err := w.s.SetDisplayName(t.Context(), w.id, chars[as].ID, time.Now()); err != nil {
			t.Fatal(err)
		}
		claims, err := w.p.oidcClaims(t.Context(), acct, "openid groups")
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(claims["groups"])
	}
	if g := groups(0); g != "[]" {
		t.Errorf("staff without an authenticator app: %s", g)
	}
	enableMailStep(t, w.p, w.id)
	if g := groups(0); g != "[]" {
		t.Errorf("staff with codes by mail: %s", g)
	}
	enableTwoFactor(t, w.p, w.s, w.id)
	if g := groups(0); g != "[staff staff-2]" {
		t.Errorf("staff: %s", g)
	}
	if g := groups(1); g != "[]" {
		t.Errorf("the same person under a personal character's name: %s", g)
	}
}

// Whoever made up the client or the address must not get to choose where
// people are sent.
func TestOIDC_NeverRedirectsToAStranger(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	for name, more := range map[string]url.Values{
		"no client":                {"client_id": nil},
		"unknown client":           {"client_id": {"nobody"}},
		"two clients":              {"client_id": {"forum", "wiki"}},
		"no address":               {"redirect_uri": nil},
		"another address":          {"redirect_uri": {"https://evil.test/"}},
		"another client's address": {"redirect_uri": {wikiBack}},
		"more path":                {"redirect_uri": {forumBack + "/x"}},
		"more query":               {"redirect_uri": {forumBack + "?x=1"}},
		"other case":               {"redirect_uri": {"https://FORUM.test/auth/callback"}},
		"two addresses":            {"redirect_uri": {forumBack, "https://evil.test/"}},
	} {
		q := w.request(more)
		resp, body := w.get("/oidc/authorize?" + q.Encode())
		if to := w.sentTo(resp, body); to != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d, sent to %v", name, resp.StatusCode, to)
		}
		resp, body = w.answer(q, "yes")
		if to := w.sentTo(resp, body); to != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s, in the answer: %d, sent to %v", name, resp.StatusCode, to)
		}
	}
}

func TestOIDC_RequestErrors(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	app := func(more url.Values) url.Values {
		more["client_id"], more["redirect_uri"] = []string{"app"}, []string{appBack}
		return more
	}
	for name, tc := range map[string]struct {
		more url.Values
		want string
	}{
		"no response type":      {url.Values{"response_type": nil}, "invalid_request"},
		"implicit":              {url.Values{"response_type": {"id_token"}}, "unsupported_response_type"},
		"form_post":             {url.Values{"response_mode": {"form_post"}}, "invalid_request"},
		"no openid":             {url.Values{"scope": {"profile"}}, "invalid_scope"},
		"no scope":              {url.Values{"scope": nil}, "invalid_scope"},
		"twice":                 {url.Values{"nonce": {"a", "b"}}, "invalid_request"},
		"request object":        {url.Values{"request": {"x"}}, "request_not_supported"},
		"request uri":           {url.Values{"request_uri": {"https://x"}}, "request_uri_not_supported"},
		"registration":          {url.Values{"registration": {"{}"}}, "registration_not_supported"},
		"plain":                 {url.Values{"code_challenge_method": {"plain"}}, "invalid_request"},
		"plain by default":      {url.Values{"code_challenge_method": nil}, "invalid_request"},
		"method alone":          {url.Values{"code_challenge": nil}, "invalid_request"},
		"not a hash":            {url.Values{"code_challenge": {"abc"}}, "invalid_request"},
		"public without PKCE":   {app(url.Values{"code_challenge": nil, "code_challenge_method": nil}), "invalid_request"},
		"unknown prompt":        {url.Values{"prompt": {"dance"}}, "invalid_request"},
		"none and login":        {url.Values{"prompt": {"none login"}}, "invalid_request"},
		"max_age":               {url.Values{"max_age": {"soon"}}, "invalid_request"},
		"too long":              {url.Values{"state": {strings.Repeat("x", maxOIDCQuery)}}, "invalid_request"},
		"silent, not asked yet": {url.Values{"prompt": {"none"}}, "consent_required"},
	} {
		q := w.request(tc.more)
		resp, body := w.get("/oidc/authorize?" + q.Encode())
		to := w.sentTo(resp, body)
		if to == nil {
			t.Errorf("%s: %d, not sent back", name, resp.StatusCode)
			continue
		}
		got := to.Query()
		if got.Get("error") != tc.want || got.Get("state") != q.Get("state") || got.Get("iss") != "http://portal.test" || got.Has("code") {
			t.Errorf("%s: %v, want %s", name, got, tc.want)
		}
	}
	// The owner says no.
	resp, body := w.answer(w.request(nil), "no")
	if to := w.sentTo(resp, body); to == nil || to.Query().Get("error") != "access_denied" {
		t.Errorf("no: %v", to)
	}
	// The answer needs the page's token: another site cannot agree for them.
	if resp, _ := w.post("/oidc/authorize/answer", url.Values{"csrf": {"x"}, "request": {w.request(nil).Encode()}, "answer": {"yes"}, "name": {"1"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("an answer without the token: %d", resp.StatusCode)
	}
	// And a name that is the person's.
	if resp, body := w.post("/oidc/authorize/answer", url.Values{"request": {w.request(nil).Encode()}, "answer": {"yes"}, "name": {"999"}}); w.sentTo(resp, body) != nil || !strings.Contains(body, "pick one of your characters") {
		t.Errorf("a name that is not theirs: %d %q", resp.StatusCode, body)
	}
	// A request can be posted; the browser sends no session along with that.
	resp, _ = w.post("/oidc/authorize", w.request(nil))
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/oidc/authorize?") {
		t.Errorf("posted: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestOIDC_Token(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	clock := time.Now()
	w.p.now = func() time.Time { return clock }
	code := func(more url.Values) string { t.Helper(); return w.authorize(w.request(more)).Get("code") }
	noPKCE := url.Values{"code_challenge": nil, "code_challenge_method": nil}

	for name, tc := range map[string]struct {
		request url.Values
		form    url.Values
		user    []string
		status  int
		want    string
	}{
		"wrong secret":         {nil, nil, []string{"forum", "x" + forumSecret}, 401, "invalid_client"},
		"no secret":            {nil, url.Values{"client_id": {"forum"}}, []string{"", ""}, 401, "invalid_client"},
		"unknown client":       {nil, nil, []string{"nobody", forumSecret}, 401, "invalid_client"},
		"secret twice":         {nil, url.Values{"client_secret": {forumSecret}}, nil, 400, "invalid_request"},
		"two ids":              {nil, url.Values{"client_id": {"wiki"}}, nil, 400, "invalid_request"},
		"another client":       {nil, nil, []string{"wiki", forumSecret + "+/%2B"}, 400, "invalid_grant"},
		"grant type":           {nil, url.Values{"grant_type": {"password"}}, nil, 400, "unsupported_grant_type"},
		"no grant type":        {nil, url.Values{"grant_type": nil}, nil, 400, "invalid_request"},
		"no code":              {nil, url.Values{"code": nil}, nil, 400, "invalid_request"},
		"unknown code":         {nil, url.Values{"code": {"x"}}, nil, 400, "invalid_grant"},
		"code twice":           {nil, url.Values{"code": {"x", "y"}}, nil, 400, "invalid_request"},
		"another address":      {nil, url.Values{"redirect_uri": {"https://forum.test/"}}, nil, 400, "invalid_grant"},
		"no address":           {nil, url.Values{"redirect_uri": nil}, nil, 400, "invalid_grant"},
		"wrong verifier":       {nil, url.Values{"code_verifier": {verifier + "x"}}, nil, 400, "invalid_grant"},
		"no verifier":          {nil, url.Values{"code_verifier": nil}, nil, 400, "invalid_grant"},
		"PKCE was taken out":   {noPKCE, nil, nil, 400, "invalid_grant"},
		"without PKCE":         {noPKCE, url.Values{"code_verifier": nil}, nil, 200, ""},
		"the secret in a form": {nil, url.Values{"client_id": {"forum"}, "client_secret": {forumSecret}}, []string{"", ""}, 200, ""},
		"the id twice":         {nil, url.Values{"client_id": {"forum"}}, nil, 200, ""},
	} {
		got := w.exchange(code(tc.request), tc.form, tc.user...)
		if got.Status != tc.status || got.Error != tc.want || (got.IDToken != "") != (tc.status == 200) {
			t.Errorf("%s: %+v, want %d %s", name, got, tc.status, tc.want)
		}
	}

	// A public client: no secret, and one it has made up is no better.
	app := url.Values{"client_id": {"app"}, "redirect_uri": {appBack}}
	if got := w.exchange(code(app), app, "", ""); got.Status != 200 {
		t.Errorf("the public client: %+v", got)
	}
	withSecret := url.Values{"client_id": {"app"}, "redirect_uri": {appBack}, "client_secret": {"x"}}
	if got := w.exchange(code(app), withSecret, "", ""); got.Error != "invalid_client" {
		t.Errorf("the public client with a secret: %+v", got)
	}

	// A minute, and once: a second use takes back what the first gave out.
	late := code(nil)
	clock = clock.Add(oidcCodeTTL)
	if got := w.exchange(late, nil); got.Error != "invalid_grant" {
		t.Errorf("a minute later: %+v", got)
	}
	once := code(nil)
	first := w.exchange(once, nil)
	if status, _ := w.userinfo(first.AccessToken); status != 200 {
		t.Fatalf("userinfo: %d", status)
	}
	if got := w.exchange(once, nil); got.Error != "invalid_grant" {
		t.Errorf("a second time: %+v", got)
	}
	if status, _ := w.userinfo(first.AccessToken); status != 401 {
		t.Errorf("the first token after the code came a second time: %d", status)
	}

	// The access token has an end.
	tok := w.exchange(code(nil), nil)
	clock = clock.Add(oidcTokenTTL)
	if status, _ := w.userinfo(tok.AccessToken); status != 401 {
		t.Errorf("an hour later: %d", status)
	}
	if status, _ := w.userinfo("nonsense"); status != 401 {
		t.Errorf("nonsense: %d", status)
	}
}

// Of many requests with one code at the same moment at most one gets a token,
// and since the code is then known to be about, that one is taken back too.
func TestOIDC_CodeIsSingleUseAtOnce(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	code := w.authorize(w.request(nil)).Get("code")
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		got []string
	)
	for range 8 {
		wg.Go(func() {
			if tok := w.exchange(code, nil); tok.AccessToken != "" {
				mu.Lock()
				got = append(got, tok.AccessToken)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(got) > 1 {
		t.Fatalf("%d tokens for one code", len(got))
	}
	for _, tok := range got {
		if status, _ := w.userinfo(tok); status != 401 {
			t.Errorf("the token of a code used many times: %d", status)
		}
	}
}

// What was given out ends with what it was given out on.
func TestOIDC_TokensEndWithTheLogin(t *testing.T) {
	for name, end := range map[string]func(w *oidcWorld){
		"password changed": func(w *oidcWorld) {
			w.post("/settings/password", url.Values{"current": {"hunter22!"}, "password": {"plinth-otter-9"}, "password2": {"plinth-otter-9"}})
		},
		"logged out elsewhere": func(w *oidcWorld) { w.post("/settings/sessions/end-others", nil) },
		"disconnected":         func(w *oidcWorld) { w.post("/settings/sites/disconnect", url.Values{"client": {"forum"}}) },
		"disabled": func(w *oidcWorld) {
			if err := w.s.SetAccountStatus(w.Context(), w.id, StatusDisabled); err != nil {
				w.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOIDCWorld(t, "ash")
			tok := w.exchange(w.authorize(w.request(nil)).Get("code"), nil)
			pending := w.authorize(w.request(nil)).Get("code")
			end(w)
			if status, _ := w.userinfo(tok.AccessToken); status != 401 {
				t.Errorf("the access token goes on: %d", status)
			}
			if got := w.exchange(pending, nil); got.Error != "invalid_grant" {
				t.Errorf("a code on its way: %+v", got)
			}
		})
	}
}

func TestOIDC_SettingsListsSites(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	if _, body := w.get("/settings/password"); strings.Contains(body, "Sites you use") {
		t.Error("a list of no sites")
	}
	w.authorize(w.request(nil))
	if _, body := w.get("/settings/password"); !strings.Contains(body, "The Forum") {
		t.Errorf("not listed: %q", body)
	}
	w.post("/settings/sites/disconnect", url.Values{"client": {"forum"}})
	if _, body := w.get("/settings/password"); strings.Contains(body, "The Forum") {
		t.Error("still listed")
	}
	if resp, _ := w.get("/oidc/authorize?" + w.request(nil).Encode()); resp.StatusCode != http.StatusOK {
		t.Errorf("after disconnecting: %d, want the question again", resp.StatusCode)
	}
	if a := auditActions(t, w.s, "oidc.disconnect"); len(a) != 1 {
		t.Errorf("audit: %+v", a)
	}
}

// login walks the login pages from to and returns where they lead.
func (w *oidcWorld) login(c *http.Client, to *url.URL) *url.URL {
	w.Helper()
	if to == nil || to.Path != "/login" {
		w.Fatalf("not sent to log in: %v", to)
	}
	resp, _ := c.Get(w.base + to.String())
	if body := readBody(w.T, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, `name="password"`) {
		w.Fatalf("no login form: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	form := url.Values{"email": {"a@example.com"}, "password": {"hunter22!"}, "returnTo": {to.Query().Get("returnTo")}}
	u, _ := url.Parse(w.base)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == sessionCookieName {
			form.Set("csrf", csrfToken(ck.Value))
		}
	}
	resp = postForm(w.T, c, w.base+"/login", form)
	return w.sentTo(resp, readBody(w.T, resp))
}

// Software sends a person who is not logged in: they log in and are asked, in
// one go. After the login form it is a page and not a redirect that takes them
// on (see leave).
func TestOIDC_ThroughTheLoginPage(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	_, c := portalClient(t, w.p)
	get := func(path string) (*http.Response, string) {
		resp, _ := c.Get(w.base + path)
		return resp, readBody(t, resp)
	}
	resp, body := get("/oidc/authorize?" + w.request(url.Values{"prompt": {"none"}}).Encode())
	if to := w.sentTo(resp, body); to == nil || to.Query().Get("error") != "login_required" {
		t.Errorf("silent: %v", to)
	}
	resp, body = get("/oidc/authorize?" + w.request(nil).Encode())
	to := w.login(c, w.sentTo(resp, body))
	if to == nil || to.Path != "/oidc/authorize" {
		t.Fatalf("after the login: %v", to)
	}
	resp, body = get(to.String())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Log in to The Forum") {
		t.Fatalf("the question: %d %q", resp.StatusCode, body)
	}
}

// prompt=login and max_age: a new login, once, and not for ever.
func TestOIDC_LogInAgain(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	w.authorize(w.request(nil)) // agreed
	for name, more := range map[string]url.Values{
		"prompt=login":          {"prompt": {"login"}},
		"prompt=select_account": {"prompt": {"select_account"}},
		"max_age=0":             {"max_age": {"0"}},
		// A stale or made-up mark of the portal's own does not help.
		"an old mark": {"prompt": {"login"}, "login_after": {strconv.FormatInt(time.Now().Add(-2*time.Hour).UnixMilli(), 10)}},
	} {
		time.Sleep(2 * time.Millisecond)
		resp, body := w.get("/oidc/authorize?" + w.request(more).Encode())
		to := w.login(w.browser, w.sentTo(resp, body))
		if to == nil || to.Path != "/oidc/authorize" {
			t.Fatalf("%s: after the login: %v", name, to)
		}
		resp, body = w.get(to.String())
		if to := w.sentTo(resp, body); to == nil || to.Query().Get("code") == "" {
			t.Errorf("%s: after logging in again: %d %v", name, resp.StatusCode, to)
		}
	}
	resp, body := w.get("/oidc/authorize?" + w.request(url.Values{"max_age": {"3600"}}).Encode())
	if to := w.sentTo(resp, body); to == nil || to.Query().Get("code") == "" {
		t.Errorf("max_age an hour after a login just now: %v", to)
	}
	silent := w.request(url.Values{"max_age": {"0"}, "prompt": {"none"}})
	time.Sleep(2 * time.Millisecond)
	resp, body = w.get("/oidc/authorize?" + silent.Encode())
	if to := w.sentTo(resp, body); to == nil || to.Query().Get("error") != "login_required" {
		t.Errorf("silent with max_age=0: %v", to)
	}
}

// An account without characters has no name to go by yet.
func TestOIDC_NoCharacterYet(t *testing.T) {
	w := newOIDCWorld(t)
	resp, body := w.get("/oidc/authorize?" + w.request(nil).Encode())
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "you have none yet") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if resp, body := w.answer(w.request(nil), "yes"); w.sentTo(resp, body) != nil {
		t.Fatal("a code for an account without a name")
	}
	m := regexp.MustCompile(`href="(/characters/new\?returnTo=[^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no way to a character")
	}
	_, body = w.get(html.UnescapeString(m[1]))
	m = regexp.MustCompile(`name="returnTo" value="([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("the form forgets where the person came from: %q", body)
	}
	resp, body = w.post("/characters/new", url.Values{"name": {"ash"}, "returnTo": {html.UnescapeString(m[1])}})
	to := w.sentTo(resp, body)
	if to == nil || to.Path != "/oidc/authorize" {
		t.Fatalf("after making one: %d %v", resp.StatusCode, to)
	}
	if _, body = w.get(to.String()); !strings.Contains(body, ">Ash</option>") {
		t.Errorf("the question: %q", body)
	}
}

func TestOIDC_Logout(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	tok := w.exchange(w.authorize(w.request(nil)).Get("code"), nil)
	path := func(q url.Values) string { return "/oidc/logout?" + q.Encode() }
	loggedIn := func() bool {
		resp, _ := w.get("/dashboard")
		return resp.StatusCode == http.StatusOK
	}
	const bye = "https://forum.test/bye"
	broken := []byte(tok.IDToken)
	broken[len(broken)-10] ^= 1
	for name, q := range map[string]url.Values{
		"an address of nobody's": {"post_logout_redirect_uri": {bye}},
		"an unknown address":     {"client_id": {"forum"}, "post_logout_redirect_uri": {"https://evil.test/"}},
		"another client's token": {"client_id": {"wiki"}, "id_token_hint": {tok.IDToken}},
		"a broken token":         {"id_token_hint": {string(broken)}},
		"an unknown client":      {"client_id": {"nobody"}},
	} {
		if resp, body := w.get(path(q)); resp.StatusCode != http.StatusBadRequest || w.sentTo(resp, body) != nil {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// Without a token that is about this person they are asked.
	q := url.Values{"client_id": {"forum"}, "post_logout_redirect_uri": {bye}, "state": {"s&1"}}
	resp, body := w.get(path(q))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Log out?") || !loggedIn() {
		t.Fatalf("without a token: %d", resp.StatusCode)
	}
	resp, body = w.post("/oidc/logout/confirm", url.Values{"request": {q.Encode()}})
	if to := w.sentTo(resp, body); to == nil || to.String() != bye+"?state=s%261" || loggedIn() {
		t.Fatalf("confirmed: %v, logged in %v", to, loggedIn())
	}
	// Nobody is logged in: straight on.
	resp, body = w.get(path(q))
	if to := w.sentTo(resp, body); to == nil || to.Host != "forum.test" {
		t.Errorf("nobody logged in: %v", to)
	}
}

// With an ID token about the person who is logged in, however old, it is done
// at once.
func TestOIDC_LogoutWithTheToken(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	clock := time.Now().Add(-48 * time.Hour)
	w.p.now = func() time.Time { return clock }
	tok := w.exchange(w.authorize(w.request(nil)).Get("code"), nil)
	resp, body := w.get("/oidc/logout?" + url.Values{"id_token_hint": {tok.IDToken}, "post_logout_redirect_uri": {"https://forum.test/bye"}}.Encode())
	if to := w.sentTo(resp, body); resp.StatusCode != http.StatusFound || to == nil || to.String() != "https://forum.test/bye" {
		t.Errorf("with the token: %d %v", resp.StatusCode, to)
	}
	if resp, _ := w.get("/dashboard"); resp.StatusCode == http.StatusOK {
		t.Error("still logged in")
	}
}

func TestOIDC_DiscoveryAndKeys(t *testing.T) {
	w := newOIDCWorld(t, "ash")
	resp, body := w.get("/.well-known/openid-configuration")
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%v %v", err, resp.Header)
	}
	if doc["issuer"] != "http://portal.test" {
		t.Errorf("issuer %v", doc["issuer"])
	}
	// Every address in it is served.
	for k, v := range doc {
		u, ok := v.(string)
		if !ok || (!strings.HasSuffix(k, "_endpoint") && k != "jwks_uri") {
			continue
		}
		path := strings.TrimPrefix(u, "http://portal.test")
		method := http.MethodGet
		if k == "token_endpoint" {
			method = http.MethodPost
		}
		rec := httptest.NewRecorder()
		w.p.routes().ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code == http.StatusNotFound || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("%s: %s %s answers %d", k, method, path, rec.Code)
		}
	}
	_, body = w.get("/oidc/jwks.json")
	var set struct{ Keys []map[string]string }
	if err := json.Unmarshal([]byte(body), &set); err != nil || len(set.Keys) != 2 {
		t.Fatalf("%v %+v", err, set)
	}
	for _, k := range set.Keys {
		if k["kty"] != "RSA" || k["alg"] != "RS256" || k["use"] != "sig" || k["kid"] == "" || k["e"] != "AQAB" || k["d"] != "" {
			t.Errorf("key %v", k)
		}
	}

	// Without clients there is none of it. (Asking is there for apps:
	// TestConsent_Flow.)
	p, _ := newTestPortal(t)
	srv, c := portalClient(t, p)
	for _, path := range []string{"/.well-known/openid-configuration", "/oidc/jwks.json", "/oidc/userinfo", "/oidc/logout"} {
		if resp, _ := c.Get(srv.URL + path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s without clients: %d", path, resp.StatusCode)
		}
	}
}

func TestOIDCConfig(t *testing.T) {
	base := func() Config {
		c := defaultConfig(t)
		c.Enable, c.PublicURL = true, "https://account.example.com"
		c.OIDC = OIDCConfig{SigningKeys: []string{"k"}, Clients: []OIDCClient{
			{ID: "forum", Name: "F", Secret: forumSecret, RedirectURIs: []string{forumBack}}}}
		return c
	}
	for name, tc := range map[string]struct {
		edit func(*Config, *OIDCClient)
		want string
	}{
		"fine":     {func(*Config, *OIDCClient) {}, ""},
		"public":   {func(_ *Config, c *OIDCClient) { c.Public, c.Secret = true, "" }, ""},
		"loopback": {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"http://localhost:9/x", "http://[::1]/x"} }, ""},
		"http under http": {func(cfg *Config, c *OIDCClient) {
			cfg.PublicURL, c.RedirectURIs = "http://p.test", []string{"http://f.test/x"}
		}, ""},
		"no key":         {func(cfg *Config, _ *OIDCClient) { cfg.OIDC.SigningKeys = nil }, "signing_keys"},
		"no id":          {func(_ *Config, c *OIDCClient) { c.ID = "" }, "id must be"},
		"odd id":         {func(_ *Config, c *OIDCClient) { c.ID = "a:b" }, "id must be"},
		"no name":        {func(_ *Config, c *OIDCClient) { c.Name = " " }, "name must be set"},
		"twice":          {func(cfg *Config, c *OIDCClient) { cfg.OIDC.Clients = append(cfg.OIDC.Clients, *c) }, "there twice"},
		"short secret":   {func(_ *Config, c *OIDCClient) { c.Secret = "short" }, "at least 32"},
		"no secret":      {func(_ *Config, c *OIDCClient) { c.Secret = "" }, "at least 32"},
		"public, secret": {func(_ *Config, c *OIDCClient) { c.Public = true }, "no secret"},
		"no address":     {func(_ *Config, c *OIDCClient) { c.RedirectURIs = nil }, "redirect_uris"},
		"http":           {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"http://f.test/x"} }, "must be https"},
		"wildcard":       {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"https://*.f.test/x"} }, "wildcards"},
		"fragment":       {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"https://f.test/x#"} }, "#fragment"},
		"path":           {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"/x"} }, "complete address"},
		"scheme":         {func(_ *Config, c *OIDCClient) { c.RedirectURIs = []string{"javascript://f/x"} }, "complete address"},
		"logout address": {func(_ *Config, c *OIDCClient) { c.PostLogoutRedirectURIs = []string{"http://f.test/"} }, "must be https"},
	} {
		c := base()
		tc.edit(&c, &c.OIDC.Clients[0])
		err := c.Validate()
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}

	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	notKey := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(notKey, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{writeKey(t, small, false): "1024 bits", notKey: "not a PEM", "/no/such/file": "no such file"} {
		if _, err := readOIDCKey(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
}
