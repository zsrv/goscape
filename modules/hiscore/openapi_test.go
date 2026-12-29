package hiscore

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
)

// These tests hold openapi.yaml to the code. A description that is only
// written by hand goes stale without anyone noticing, so:
//
//   - every route the API registers is in the document, and the reverse;
//   - what each handler really answers — success and every error — validates
//     against the schema the document gives for that path and status
//     (pkg/openapitest);
//   - the limits the document quotes are the configuration defaults.

// The document and the router name the same routes.
func TestOpenAPI_DescribesEveryRoute(t *testing.T) {
	src, err := os.ReadFile("handlers.go")
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) "\+prefix\+"(/[^"]*)"`).FindAllStringSubmatch(string(src), -1) {
		if m[1] != http.MethodGet {
			t.Errorf("route %s %s: the document describes GET operations only", m[1], m[2])
		}
		registered = append(registered, m[2])
	}
	slices.Sort(registered)
	if len(registered) < 3 {
		t.Fatalf("found only %v in handlers.go; the route scan is broken", registered)
	}

	doc := openapitest.Load(t, openAPISpec)
	var documented []string
	for path, item := range doc.At(t, "paths") {
		documented = append(documented, path)
		for method := range item.(map[string]any) {
			if method != "get" {
				t.Errorf("openapi.yaml documents %s %s; the API serves GET only", strings.ToUpper(method), path)
			}
		}
	}
	slices.Sort(documented)
	if !slices.Equal(registered, documented) {
		t.Errorf("routes registered in handlers.go: %v\nroutes in openapi.yaml:           %v", registered, documented)
	}
}

// What the handlers answer is what the document says they answer.
func TestOpenAPI_ResponsesMatchTheSchemas(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	a, db := newTestAPI(t)
	zezima := insertAccount(t, db, "zezima", 0, nil)
	insertHiscore(t, db, "hiscore_large", zezima, "main", 0, 1893, 130_344_310, testClock)
	insertHiscore(t, db, "hiscore", zezima, "main", 1, 99, 130_344_310, testClock)
	second := insertAccount(t, db, "second", 0, nil)
	insertHiscore(t, db, "hiscore", second, "main", 1, 50, 1_014_750, testClock)
	// An account that exists and has no standing: the card's overall is null.
	skiller := insertAccount(t, db, "skiller", 0, nil)
	insertHiscore(t, db, "hiscore", skiller, "main", 8, 40, 372_240, testClock)

	for _, tc := range []struct {
		name   string
		path   string // the document's path
		target string // the request
		status int
	}{
		{"skills", "/v1/skills", "/v1/skills", 200},
		{"player", "/v1/players/{player}", "/v1/players/Zezima", 200},
		{"player without an overall standing", "/v1/players/{player}", "/v1/players/skiller", 200},
		{"player by id", "/v1/players/{player}", "/v1/players/" + publicID(t, db, zezima), 200},
		{"player unknown", "/v1/players/{player}", "/v1/players/nobody", 404},
		{"leaderboard full page", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?limit=1", 200},
		{"leaderboard last page", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?limit=50", 200},
		{"leaderboard overall", "/v1/leaderboards/{skill}", "/v1/leaderboards/overall", 200},
		{"leaderboard empty profile", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?profile=none", 200},
		{"leaderboard unknown skill", "/v1/leaderboards/{skill}", "/v1/leaderboards/nosuch", 404},
		{"leaderboard limit too large", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?limit=101", 400},
		{"leaderboard limit zero", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?limit=0", 400},
		{"leaderboard offset negative", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?offset=-1", 400},
		{"leaderboard offset too deep", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?offset=500000", 400},
		{"leaderboard offset and cursor", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?offset=0&cursor=x", 400},
		{"leaderboard malformed cursor", "/v1/leaderboards/{skill}", "/v1/leaderboards/attack?cursor=!!", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doGET(t, a, tc.target)
			if rec.Code != tc.status {
				t.Fatalf("GET %s = %d, want %d; body %s", tc.target, rec.Code, tc.status, rec.Body.String())
			}
			contentType := "application/json"
			if tc.status >= 400 {
				contentType = problem.ContentType
			}
			schema := doc.Response(t, tc.path, tc.status, contentType)
			if schema == nil {
				t.Fatalf("openapi.yaml documents no body for GET %s %d", tc.path, tc.status)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, contentType) {
				t.Errorf("Content-Type = %q, the document says %s", ct, contentType)
			}
			doc.Validate(t, "body", schema, openapitest.Decode(t, rec.Body.Bytes()))
		})
	}

	// A name that is nothing once normalised, or that no player can have, is
	// nobody's.
	t.Run("no name at all", func(t *testing.T) {
		for _, target := range []string{"/v1/players/%20", "/v1/players/%2A", "/v1/players/" + strings.Repeat("z", 40)} {
			rec := doGET(t, a, target)
			if rec.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404", target, rec.Code)
				continue
			}
			doc.Validate(t, "body", doc.Response(t, "/v1/players/{player}", 404, problem.ContentType), openapitest.Decode(t, rec.Body.Bytes()))
		}
	})

	t.Run("not modified", func(t *testing.T) {
		for path, target := range map[string]string{
			"/v1/skills":               "/v1/skills",
			"/v1/players/{player}":     "/v1/players/zezima",
			"/v1/leaderboards/{skill}": "/v1/leaderboards/attack",
		} {
			etag := doGET(t, a, target).Header().Get("ETag")
			mux := http.NewServeMux()
			a.register(mux)
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set("If-None-Match", etag)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
				t.Errorf("GET %s with its ETag = %d with %d body bytes, want 304 and none", target, rec.Code, rec.Body.Len())
			}
			if doc.Response(t, path, http.StatusNotModified, "application/json") != nil {
				t.Errorf("openapi.yaml gives GET %s 304 a body; it has none", path)
			}
		}
	})
}

// The two errors that need a broken server: too many requests, and a database
// that is gone.
func TestOpenAPI_RateLimitAndInternalErrorMatchTheSchemas(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)

	cfg := defaultConfig(t)
	cfg.BackstopRate = 1
	limited, err := newAPI(cfg, NewStore(createTestDB(t)), noopLogger())
	if err != nil {
		t.Fatalf("newAPI: %v", err)
	}
	limited.now = func() time.Time { return testClock }
	doGET(t, limited, "/v1/skills")
	for path, target := range map[string]string{
		"/v1/skills":               "/v1/skills",
		"/v1/players/{player}":     "/v1/players/zezima",
		"/v1/leaderboards/{skill}": "/v1/leaderboards/attack",
		"/v1/openapi.yaml":         "/v1/openapi.yaml",
	} {
		rec := doGET(t, limited, target)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("GET %s over the limit = %d, want 429", target, rec.Code)
		}
		doc.Validate(t, target+" 429", doc.Response(t, path, 429, problem.ContentType), openapitest.Decode(t, rec.Body.Bytes()))
		if _, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil {
			t.Errorf("GET %s 429: Retry-After = %q, the document says an integer", target, rec.Header().Get("Retry-After"))
		}
	}

	broken, db := newTestAPI(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for path, target := range map[string]string{
		"/v1/players/{player}":     "/v1/players/zezima",
		"/v1/leaderboards/{skill}": "/v1/leaderboards/attack",
	} {
		rec := doGET(t, broken, target)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s with the database closed = %d, want 500", target, rec.Code)
		}
		doc.Validate(t, target+" 500", doc.Response(t, path, 500, problem.ContentType), openapitest.Decode(t, rec.Body.Bytes()))
	}
}

// The error codes in the document are the ones the code can send.
func TestOpenAPI_ErrorCodes(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	code := doc.At(t, "components", "schemas", "Problem", "properties", "code")
	var got []string
	for _, c := range code["x-extensible-enum"].([]any) {
		got = append(got, c.(string))
	}
	slices.Sort(got)
	want := []string{codeEndpointNotFound, codeInternalError, codeInvalidParameter, codePlayerNotFound, codeRateLimited, codeSkillNotFound,
		apiaccess.CodeInvalidToken, apiaccess.CodeAppPaused, apiaccess.CodeWrongEnvironment, apiaccess.CodePermissionMissing, apiaccess.CodeVersionRetired}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("error codes in openapi.yaml = %v, in the code = %v", got, want)
	}
}

// The limits the document quotes are the configuration defaults.
func TestOpenAPI_QuotesTheDefaults(t *testing.T) {
	doc := openapitest.Load(t, openAPISpec)
	cfg := defaultConfig(t)

	params := map[string]map[string]any{}
	for _, p := range doc.At(t, "paths", "/v1/leaderboards/{skill}", "get")["parameters"].([]any) {
		param := doc.Deref(t, p.(map[string]any))
		params[param["name"].(string)] = param
	}
	limit := params["limit"]["schema"].(map[string]any)
	if limit["default"] != cfg.DefaultLimit || limit["maximum"] != cfg.MaxLimit || limit["minimum"] != 1 {
		t.Errorf("limit in openapi.yaml: default %v, maximum %v, minimum %v; the defaults are %d, %d and 1",
			limit["default"], limit["maximum"], limit["minimum"], cfg.DefaultLimit, cfg.MaxLimit)
	}
	if desc := params["offset"]["description"].(string); !strings.Contains(desc, strconv.Itoa(cfg.LeaderboardMaxRank)) {
		t.Errorf("the offset description does not quote the default depth limit %d: %q", cfg.LeaderboardMaxRank, desc)
	}
	cache := doc.At(t, "components", "headers", "CacheControl")["description"].(string)
	if want := fmt.Sprintf("%d seconds", int(cfg.CacheMaxAge.Seconds())); !strings.Contains(cache, want) {
		t.Errorf("the Cache-Control description does not quote the default lifetime (%s): %q", want, cache)
	}
	server := doc["servers"].([]any)[0].(map[string]any)["url"].(string)
	if want := ":" + strconv.Itoa(cfg.Server.HTTPListenPort); !strings.HasSuffix(server, want) {
		t.Errorf("the server URL %q does not use the default port %s", server, want)
	}
	if test := doc["servers"].([]any)[1].(map[string]any)["url"].(string); test != server+testPrefix {
		t.Errorf("the test environment is said to be at %q", test)
	}
	about := doc.At(t, "info")["description"].(string)
	for _, want := range []string{
		fmt.Sprintf("%d a minute", cfg.BackstopRate), fmt.Sprintf("%d requests a minute", apiaccess.TestPerMinute),
		fmt.Sprintf("%d players", madeUpPlayers), fmt.Sprintf("`Tester %03d` and `Tester %03d`", tieAhead, tieBehind),
	} {
		if !strings.Contains(strings.Join(strings.Fields(about), " "), want) {
			t.Errorf("the introduction does not say %q", want)
		}
	}
}

// The API serves its own description.
func TestOpenAPI_IsServed(t *testing.T) {
	a, _ := newTestAPI(t)
	rec := doGET(t, a, "/v1/openapi.yaml")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/openapi.yaml = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/yaml") {
		t.Errorf("Content-Type = %q, want application/yaml", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), openAPISpec) {
		t.Errorf("the served document is not the embedded one")
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.HasPrefix(cc, "public, max-age=") {
		t.Errorf("Cache-Control = %q, want it public", cc)
	}
	if doc := openapitest.Load(t, openAPISpec); doc["openapi"] != "3.0.3" {
		t.Errorf("openapi = %v, want 3.0.3", doc["openapi"])
	}
}
