package account

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	yaml "go.yaml.in/yaml/v2"

	"github.com/zsrv/goscape/pkg/problem"
)

// These tests hold openapi.yaml to the code, as modules/hiscore's do for
// that API: every /api/ route the portal registers is in the document and
// the reverse, and what the session call really answers validates against
// the schema, with every property required and none allowed that the document
// lacks, so a field added to or dropped from a reply fails here. The document
// itself leaves objects open, because to whoever uses the API a new field is
// not a change to break on.

type apiSpec map[string]any

// apiTB is the part of *testing.T the schema walk uses, so that a test can
// watch the validator fail without failing itself.
type apiTB interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// driftRecorder notes that the validator complained, and stays green.
type driftRecorder struct {
	*testing.T
	failed bool
}

func (d *driftRecorder) Errorf(string, ...any) { d.failed = true }

func loadAPISpec(t *testing.T) apiSpec {
	t.Helper()
	var raw any
	if err := yaml.Unmarshal(openAPISpec, &raw); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	doc, ok := plainAPIYAML(raw).(map[string]any)
	if !ok {
		t.Fatal("openapi.yaml is not a mapping")
	}
	return doc
}

// plainAPIYAML turns yaml.v2's map[any]any into map[string]any all the way
// down.
func plainAPIYAML(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = plainAPIYAML(val)
		}
		return out
	case []any:
		for i := range x {
			x[i] = plainAPIYAML(x[i])
		}
		return x
	default:
		return v
	}
}

func (s apiSpec) at(t apiTB, keys ...string) map[string]any {
	t.Helper()
	cur := map[string]any(s)
	for i, k := range keys {
		next, ok := cur[k].(map[string]any)
		if !ok {
			t.Fatalf("openapi.yaml has no mapping at %s", strings.Join(keys[:i+1], " > "))
		}
		cur = next
	}
	return cur
}

func (s apiSpec) deref(t apiTB, node map[string]any) map[string]any {
	t.Helper()
	for {
		ref, ok := node["$ref"].(string)
		if !ok {
			return node
		}
		node = s.at(t, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
	}
}

// validate checks a decoded JSON value against a schema, for the part of
// OpenAPI 3.0's schema language this document uses.
func (s apiSpec) validate(t apiTB, where string, schema map[string]any, v any) {
	t.Helper()
	nullable, _ := schema["nullable"].(bool)
	if all, ok := schema["allOf"].([]any); ok {
		if v == nil {
			if !nullable {
				t.Errorf("%s: null, and the schema does not allow null", where)
			}
			return
		}
		for _, part := range all {
			s.validate(t, where, part.(map[string]any), v)
		}
		return
	}
	schema = s.deref(t, schema)
	if v == nil {
		if n, _ := schema["nullable"].(bool); !n && !nullable {
			t.Errorf("%s: null, and the schema does not allow null", where)
		}
		return
	}
	switch typ := schema["type"]; typ {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			t.Errorf("%s: %T, want an object", where, v)
			return
		}
		props, _ := schema["properties"].(map[string]any)
		var required []string
		for _, r := range schema["required"].([]any) {
			required = append(required, r.(string))
		}
		for name := range props {
			if !slices.Contains(required, name) {
				t.Errorf("%s: property %q is not required in the schema; a dropped field would go unnoticed", where, name)
			}
		}
		for _, name := range required {
			if _, ok := obj[name]; !ok {
				t.Errorf("%s: the reply has no %q, which the schema requires", where, name)
			}
		}
		for name, val := range obj {
			sub, ok := props[name].(map[string]any)
			if !ok {
				t.Errorf("%s: the reply has %q, which the schema does not describe", where, name)
				continue
			}
			s.validate(t, where+"."+name, sub, val)
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			t.Errorf("%s: %T, want an array", where, v)
			return
		}
		for i, item := range arr {
			s.validate(t, fmt.Sprintf("%s[%d]", where, i), schema["items"].(map[string]any), item)
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			t.Errorf("%s: %T, want a string", where, v)
			return
		}
		if schema["format"] == "uuid" {
			if id, err := uuid.Parse(str); err != nil || id.String() != str {
				t.Errorf("%s: %q is not a UUID as it is written", where, str)
			}
		}
		if schema["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339, str); err != nil || !strings.HasSuffix(str, "Z") {
				t.Errorf("%s: %q is not an RFC 3339 time in UTC", where, str)
			}
		}
		// An enum that is said to grow is one a new value does not break; we
		// still want each value the code sends to be in it.
		if enum, ok := schema["x-extensible-enum"].([]any); ok && !slices.Contains(enum, any(str)) {
			t.Errorf("%s: %q is not one of %v", where, str, enum)
		}
	case "integer":
		num, ok := v.(json.Number)
		if !ok {
			t.Errorf("%s: %T, want an integer", where, v)
			return
		}
		if _, err := num.Int64(); err != nil {
			t.Errorf("%s: %s is not an integer", where, num)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			t.Errorf("%s: %T, want a boolean", where, v)
		}
	default:
		t.Errorf("%s: the test's validator does not know schema type %v", where, typ)
	}
}

func decodeAPIJSON(t *testing.T, body []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("reply is not JSON: %v; body %s", err, body)
	}
	return v
}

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
	doc := loadAPISpec(t)
	var documented []string
	for path, ops := range doc.at(t, "paths") {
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
	doc := loadAPISpec(t)
	schema := doc.at(t, "paths", "/api/v1/session", "get", "responses", "200", "content", "application/json", "schema")
	p, s, srv, c := sitePortal(t, nil)

	check := func(name string, wantAccount bool) {
		t.Helper()
		resp, _, body := getSession(t, c, srv.URL, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", name, resp.StatusCode)
		}
		v := decodeAPIJSON(t, body)
		doc.validate(t, name, schema, v)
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
	doc := loadAPISpec(t)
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
	schema := doc.at(t, "paths", "/api/v1/session", "get", "responses", "500", "content", problem.ContentType, "schema")
	v := decodeAPIJSON(t, body)
	doc.validate(t, "error", schema, v)
	codes := doc.at(t, "components", "schemas", "Problem", "properties", "code")["x-extensible-enum"].([]any)
	if got := v.(map[string]any)["code"]; len(codes) != 1 || got != codes[0] || got != codeInternalError {
		t.Errorf("code = %v, the document has %v", got, codes)
	}
}

// The validator itself notices what it is there to notice.
func TestAccountOpenAPI_ValidatorCatchesDrift(t *testing.T) {
	doc := loadAPISpec(t)
	schema := doc.at(t, "components", "schemas", "Session")
	good := `{"authenticated":true,"account":{"id":1,"email":"a@example.com","emailVerified":true,"displayName":"Zezima","twoFactor":false,"twoFactorMethod":"None","admin":false,"createdAt":"2026-12-23T00:00:00Z"},
	          "characters":[{"id":"6f1c0f7e-3a52-4d5b-9a35-1b0d5c2f8e41","name":"zezima","createdAt":"2026-12-23T00:00:00Z"}],"csrfToken":"x",
	          "urls":{"login":"l","logout":"o","register":"r","dashboard":"d","settings":"s"}}`
	for name, edit := range map[string]func(string) string{
		"":                       func(s string) string { return s },
		"a field the doc lacks":  func(s string) string { return strings.Replace(s, `"csrfToken":"x"`, `"csrfToken":"x","extra":1`, 1) },
		"a dropped field":        func(s string) string { return strings.Replace(s, `"csrfToken":"x",`, ``, 1) },
		"a nested dropped field": func(s string) string { return strings.Replace(s, `"admin":false,`, ``, 1) },
		"a value the doc lacks":  func(s string) string { return strings.Replace(s, `"None"`, `"Pigeon"`, 1) },
		"a wrong type":           func(s string) string { return strings.Replace(s, `"id":1`, `"id":"1"`, 1) },
		"an id that is no UUID":  func(s string) string { return strings.Replace(s, `"id":"6f1c0f7e-`, `"id":"6f1c0f7e`, 1) },
		"a time not in UTC":      func(s string) string { return strings.Replace(s, `00:00:00Z"}]`, `00:00:00+01:00"}]`, 1) },
		"null where none allowed": func(s string) string {
			return strings.Replace(s, `"name":"zezima"`, `"name":null`, 1)
		},
	} {
		rec := &driftRecorder{T: t}
		doc.validate(rec, "x", schema, decodeAPIJSON(t, []byte(edit(good))))
		if rec.failed != (name != "") {
			t.Errorf("case %q: validator complained = %v", name, rec.failed)
		}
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
	if doc := loadAPISpec(t); doc["openapi"] != "3.0.3" {
		t.Errorf("openapi = %v, want 3.0.3", doc["openapi"])
	}
	// The document names the cookie and the settings by their real names.
	for _, want := range []string{sessionCookieName, "account.website.origins", "account.session.cookie_domain", "returnTo"} {
		if !strings.Contains(string(openAPISpec), want) {
			t.Errorf("the document does not mention %s", want)
		}
	}
}
