package account

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

// These tests hold openapi.yaml to the code, as modules/hiscore's do for
// that API: every /api/ route the portal registers is in the document and
// the reverse, and what the session call really answers validates against
// the schema (pkg/openapitest).

var apiRouteRE = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) (/api/[^"]*)"`)

// The document and the router name the same /api/ routes.
func TestAccountOpenAPI_DescribesEveryRoute(t *testing.T) {
	src, err := os.ReadFile("portal.go")
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, m := range apiRouteRE.FindAllStringSubmatch(string(src), -1) {
		registered = append(registered, strings.ToLower(m[1])+" "+m[2])
	}
	if len(registered) == 0 {
		t.Fatal("found no /api/ routes in portal.go; the pattern of this test is stale")
	}
	doc := openapitest.Load(t, openAPISpec)
	var documented []string
	for path, ops := range doc.At(t, "paths") {
		for method := range ops.(map[string]any) {
			documented = append(documented, method+" "+path)
		}
	}
	slices.Sort(registered)
	slices.Sort(documented)
	if !slices.Equal(registered, documented) {
		t.Fatalf("routes registered: %v\nroutes documented: %v", registered, documented)
	}
}

// What the session call answers is what the document says it answers:
// for nobody, for an account with characters, two-factor login and the
// admin group, and for a disabled account.
func TestAccountOpenAPI_SessionMatchesTheSchema(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	schema := doc.At(t, "paths", "/api/v1/session", "get", "responses", "200", "content", "application/json", "schema")
	p, s, srv, c := sitePortal(t, nil)

	check := func(name string, wantAccount bool) {
		t.Helper()
		resp, _, body := getSession(t, c, srv.URL, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", name, resp.StatusCode)
		}
		v := openapitest.Decode(t, body)
		doc.Validate(t, name, schema, v)
		if got := v.(map[string]any)["account"] != nil; got != wantAccount {
			t.Errorf("%s: account present = %v, want %v", name, got, wantAccount)
		}
	}
	check("anonymous", false)

	id, cookie := loginTestAccount(t, p, s, "a@example.com")
	u, _ := url.Parse(srv.URL)
	c.Jar.SetCookies(u, []*http.Cookie{cookie})
	check("logged in, no characters", true)
	for _, name := range []string{"zezima", "second_one"} {
		if _, err := s.CreateCharacter(t.Context(), id, name, 5); err != nil {
			t.Fatal(err)
		}
	}
	enableTwoFactor(t, p, s, id)
	if err := s.AddGroupMember(t.Context(), GroupAdmin, id, 0); err != nil {
		t.Fatal(err)
	}
	check("logged in, everything set", true)

	if err := s.SetAccountStatus(t.Context(), id, StatusDisabled); err != nil {
		t.Fatal(err)
	}
	check("disabled account", false)
}

// A portal that cannot read the session says so in the shape the document
// gives an error, with a code from its list.
func TestAccountOpenAPI_ErrorMatchesTheSchema(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	p, s, srv, c := sitePortal(t, nil)
	_, cookie := loginTestAccount(t, p, s, "a@example.com")
	u, _ := url.Parse(srv.URL)
	c.Jar.SetCookies(u, []*http.Cookie{cookie})
	// The session can still be read, the characters cannot.
	if _, err := s.db.ExecContext(t.Context(), `ALTER TABLE portal_character RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	resp, _, body := getSession(t, c, srv.URL, nil)
	if resp.StatusCode != http.StatusInternalServerError || resp.Header.Get("Content-Type") != problem.ContentType || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, %v", resp.StatusCode, resp.Header)
	}
	schema := doc.At(t, "paths", "/api/v1/session", "get", "responses", "500", "content", problem.ContentType, "schema")
	v := openapitest.Decode(t, body)
	doc.Validate(t, "error", schema, v)
	codes := doc.At(t, "components", "schemas", "Problem", "properties", "code")["x-extensible-enum"].([]any)
	if got := v.(map[string]any)["code"]; len(codes) != 1 || got != codes[0] || got != codeInternalError {
		t.Errorf("code = %v, the document has %v", got, codes)
	}
}

func TestAccountOpenAPI_IsServed(t *testing.T) {
	_, _, srv, c := sitePortal(t, nil)
	resp, err := c.Get(srv.URL + "/api/v1/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, resp)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/yaml") {
		t.Fatalf("GET /api/v1/openapi.yaml = %d (%s)", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if body != string(openAPISpec) {
		t.Error("the served document is not the embedded one")
	}
	if doc := openapitest.Load(t, openAPISpec); doc["openapi"] != "3.0.3" {
		t.Errorf("openapi = %v, want 3.0.3", doc["openapi"])
	}
	// The document names the cookie and the settings by their real names.
	for _, want := range []string{sessionCookieName, "account.website.origins", "account.session.cookie_domain", "returnTo"} {
		if !strings.Contains(string(openAPISpec), want) {
			t.Errorf("the document does not mention %s", want)
		}
	}
}
