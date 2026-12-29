package playerdata

import (
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

// These tests hold openapi.yaml to the code, as modules/hiscore's do.

func TestOpenAPI_DescribesEveryRoute(t *testing.T) {
	src, err := os.ReadFile("handlers.go")
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("GET "\+prefix\+"(/[^"]+)"`).FindAllStringSubmatch(string(src), -1) {
		registered = append(registered, m[1])
	}
	if n := strings.Count(string(src), "mux.HandleFunc("); n != len(registered)+1 { // and the one for all else
		t.Fatalf("%d of %d routes found: %v", len(registered), n-1, registered)
	}
	var documented []string
	for path, item := range openapitest.Load(t, openAPISpec).At(t, "paths") {
		documented = append(documented, path)
		if ops := item.(map[string]any); len(ops) != 1 || ops["get"] == nil {
			t.Errorf("%s has %d operations; the API serves GET only", path, len(ops))
		}
	}
	slices.Sort(registered)
	slices.Sort(documented)
	if !slices.Equal(registered, documented) {
		t.Errorf("routes: %v\ndocumented: %v", registered, documented)
	}
}

// Every answer, those of both environments, is the one described.
func TestOpenAPI_ResponsesMatchTheSchemas(t *testing.T) {
	w := newWorld(t, testDB(t), func(c *Config) { c.BackstopRate = 7 })
	doc := openapitest.Load(t, openAPISpec)
	w.gain(1, "mining", clock, 175, 100175)
	const player, history = "/v1/player", "/v1/player/experience"
	for _, c := range []struct {
		path, target, token string
		status              int
	}{
		{player, player, "Zezima", 200},
		{player, "/test" + player, "Tester 001", 200},
		{player, player, "none", 401},
		{player, player, "made up", 401},
		{player, player, "", 403},
		{history, history, "Zezima", 200},
		{history, history + "?limit=1", "Durial321", 200},
		{history, "/test" + history + "?interval=Day", "Tester 001", 200},
		{history, "/test" + history, "Tester 120", 200},
		{history, history + "?limit=0", "Zezima", 400},
		{history, history, "none", 401},
		{history, history, "Tester 001", 403},
		{history, history, "a made-up one", 401},
		{history, history, "one too many", 429},
	} {
		token, known := w.tokens[c.token]
		if !known && c.token != "none" {
			token = c.token
		}
		r := w.do(c.target, token)
		contentType := "application/json"
		if c.status >= 400 {
			contentType = problem.ContentType
		}
		if r.Code != c.status || !strings.HasPrefix(r.Header().Get("Content-Type"), contentType) {
			t.Errorf("%s with %q: %d %v", c.target, c.token, r.Code, r.Header())
			continue
		}
		doc.Validate(t, c.target, doc.Response(t, c.path, c.status, contentType), openapitest.Decode(t, r.Body.Bytes()))
	}

	// Every reason that the document gives is one of the code's, and the
	// reverse.
	inDoc := doc.At(t, "components", "schemas", "Problem", "properties", "code")["x-extensible-enum"].([]any)
	inCode := []any{apiaccess.CodeAppPaused, apiaccess.CodeConsentMissing, codeEndpointNotFound, codeInternalError, codeInvalidParameter, apiaccess.CodeInvalidToken,
		apiaccess.CodePermissionMissing, apiaccess.CodeRateLimited, apiaccess.CodeTokenRequired, apiaccess.CodeVersionRetired, apiaccess.CodeWrongEnvironment}
	if !slices.Equal(inDoc, inCode) {
		t.Errorf("codes: %v\ndocumented: %v", inCode, inDoc)
	}
	scopes := doc.At(t, "components", "securitySchemes", "player", "flows", "authorizationCode", "scopes")
	if len(scopes) != 1 || scopes[apiaccess.ExperienceRead] == nil {
		t.Errorf("scopes: %v", scopes)
	}
}

// The figures that the text gives are the ones in the code.
func TestOpenAPI_StatesTheDefaults(t *testing.T) {
	text := strings.Join(strings.Fields(string(openAPISpec)), " ")
	if apiaccess.TestPerMinute != 60 || apiaccess.TokenTTL != time.Hour || apiaccess.CodeTTL != time.Minute || apiaccess.ConsentLapses != 90*24*time.Hour ||
		experience.Keep != 365*24*time.Hour || playsFrom != 18 || playsTo != 22 {
		t.Error("a figure has changed: change openapi.yaml, and then this test")
	}
	for _, s := range []string{
		"allows 60 requests a minute", "`access_token`, good for an hour", "good for one minute, and once", "have not used the refresh token for 90 days",
		"goes back up to 365 days", "plays from 18:00 to 22:00 UTC", "begin on 2026-01-01",
	} {
		if !strings.Contains(text, s) {
			t.Errorf("openapi.yaml does not say %q any more", s)
		}
	}
	for _, p := range apiaccess.MadeUpPlayers {
		if !strings.Contains(text, "`"+p.Name+"`") {
			t.Errorf("openapi.yaml does not tell of %s", p.Name)
		}
	}
	params := openapitest.Load(t, openAPISpec).At(t, "paths", "/v1/player/experience", "get")["parameters"].([]any)
	i := slices.IndexFunc(params, func(p any) bool { return p.(map[string]any)["name"] == "limit" })
	if limit := params[i].(map[string]any)["schema"].(map[string]any); limit["default"] != defaultLimit || limit["maximum"] != maxLimit {
		t.Errorf("limit: %v", limit)
	}
}

func TestOpenAPI_IsServed(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	for _, target := range []string{"/v1/openapi.yaml", "/test/v1/openapi.yaml"} {
		r := w.do(target, "")
		if r.Code != http.StatusOK || r.Body.String() != string(openAPISpec) || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/yaml") {
			t.Errorf("%s: %d %v", target, r.Code, r.Header())
		}
	}
}
