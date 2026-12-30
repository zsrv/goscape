package feed

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/openapitest"
	"github.com/zsrv/goscape/pkg/problem"
	"github.com/zsrv/goscape/pkg/webhook"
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
	w := newWorld(t, testDB(t), func(c *Config) { c.StreamsPerApp = 1 })
	doc := openapitest.Load(t, openAPISpec)
	w.exec(`INSERT INTO account (username, password, registration_ip, public_id) VALUES ('gone', 'x', '127.0.0.1', '00000000-0000-4000-a000-000000000001')`)
	w.up(1, 20)
	w.up(3, 30)
	tx, err := w.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// So long ago that it is announced the next time.
	if err := events.Deleted(t.Context(), w.db, tx, 3, time.Now().Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := events.Tidy(t.Context(), w.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := short(w.list("/v1/events").Events); got != "Zezima=20 - " {
		t.Fatalf("one of each type: %q", got)
	}
	done, refusal := w.apis[apiaccess.Production].streams.add(t.Context(), &apiaccess.App{ClientID: "production"})
	if refusal != nil {
		t.Fatal(refusal)
	}
	defer done()
	prod := w.tokens[apiaccess.Production]
	for _, c := range []struct {
		path, target, token string
		status              int
	}{
		{"/v1/events", "/v1/events", prod, 200},
		{"/v1/events", "/v1/events?limit=1", prod, 200},
		{"/v1/events", "/test/v1/events?limit=500", w.tokens[apiaccess.Test], 200},
		{"/v1/events", "/v1/events?limit=0", prod, 400},
		{"/v1/events", "/v1/events", "", 401},
		{"/v1/events", "/v1/events", "x", 401},
		{"/v1/events", "/v1/events", w.tokens[apiaccess.Test], 403},
		{"/v1/events/stream", "/v1/events/stream?cursor=x", prod, 400},
		{"/v1/events/stream", "/v1/events/stream", "", 401},
		{"/v1/events/stream", "/test/v1/events/stream", prod, 403},
		{"/v1/events/stream", "/v1/events/stream", prod, 429},
	} {
		r := w.do(request(c.target, c.token))
		contentType := "application/json"
		if c.status >= 400 {
			contentType = problem.ContentType
		}
		if r.Code != c.status || !strings.HasPrefix(r.Header().Get("Content-Type"), contentType) {
			t.Errorf("%s: %d %v", c.target, r.Code, r.Header())
			continue
		}
		doc.Validate(t, c.target, doc.Response(t, c.path, c.status, contentType), openapitest.Decode(t, r.Body.Bytes()))
	}

	// Every reason that the document gives is one of the code's, and the
	// reverse.
	inDoc := doc.At(t, "components", "schemas", "Problem", "properties", "code")["x-extensible-enum"].([]any)
	inCode := []any{apiaccess.CodeAppPaused, codeCursorExpired, codeEndpointNotFound, codeInternalError, codeInvalidParameter, apiaccess.CodeInvalidToken,
		apiaccess.CodePermissionMissing, apiaccess.CodeRateLimited, codeServerFull, apiaccess.CodeTokenRequired, codeTooManyStreams, apiaccess.CodeVersionRetired, apiaccess.CodeWrongEnvironment}
	if !slices.Equal(inDoc, inCode) {
		t.Errorf("codes: %v\ndocumented: %v", inCode, inDoc)
	}
	types := doc.At(t, "components", "schemas", "Event", "properties", "type")["x-extensible-enum"].([]any)
	if fmt.Sprint(types) != fmt.Sprint(events.Types) {
		t.Errorf("types: %v, documented: %v", events.Types, types)
	}
}

// What a stream sends is an event as the list has it, and what ends one is an
// error like the others.
func TestOpenAPI_Stream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLive(t, nil)
		doc := openapitest.Load(t, openAPISpec)
		s := l.listen("/v1/events/stream", l.tokens[apiaccess.Production], "")
		l.up(1, 20)
		time.Sleep(pollEvery)
		m := <-s.got
		doc.Validate(t, "event", doc.At(t, "components", "schemas", "Event"), openapitest.Decode(t, []byte(m.data)))
		if want := l.list("/v1/events"); m.id != want.NextCursor || !strings.Contains(l.get("/v1/events").Body.String(), m.data) {
			t.Errorf("%+v is not what the list has: %+v", m, want)
		}
		l.exec(`UPDATE developer_app SET paused_at = ?`, time.Now().UTC())
		m = <-s.got
		doc.Validate(t, "end", doc.At(t, "components", "schemas", "Problem"), openapitest.Decode(t, []byte(m.data)))
	})
}

// The figures that the text gives are the ones in the code.
func TestOpenAPI_StatesTheDefaults(t *testing.T) {
	cfg := defaultConfig()
	text := strings.Join(strings.Fields(string(openAPISpec)), " ")
	if cfg.StreamsPerApp != 3 || events.Keep != 7*24*time.Hour || events.MinLevel != 15 || beatEvery != 15*time.Second || maxPlayers != 100 ||
		apiaccess.TestPerMinute != 60 || apiaccess.TokenTTL != time.Hour || madeUpEvery != 5*time.Second || (leaverGoes-leaverLevels)*madeUpEvery != 150*time.Second || (leaverRenamed-leaverLevels)*madeUpEvery != 75*time.Second ||
		batchMost != 100 || webhook.Within != 15*time.Second || apiaccess.WebhookGivesUp != 72*time.Hour || apiaccess.OldSecretFor != 24*time.Hour || apiaccess.TestWebhookFor != 24*time.Hour ||
		!slices.Equal(waits, []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour}) {
		t.Error("a figure has changed: change openapi.yaml, and then this test")
	}
	for _, s := range []string{
		"You may have 3 streams open at once", "Events are kept for 7 days", "Only levels from 15 on", "About every 15 seconds without an event", "up to 100. A name",
		"and allows 60 requests a minute", "which is after an hour", "There is an event every 5 seconds", "`Renamed` and the number 75 seconds later", "deleted 75 seconds after that",
		"with up to 100 events at a time", "there are up to 100 of them", "from 200 to 299 within 15 seconds", "after 5 seconds, 30 seconds, 2, 10 and 30 minutes, and from then on every hour",
		"After 3 days without success", "For 24 hours each delivery is signed with both", "is turned off a day after",
	} {
		if !strings.Contains(text, s) {
			t.Errorf("openapi.yaml does not say %q any more", s)
		}
	}
	limit := openapitest.Load(t, openAPISpec).At(t, "paths", "/v1/events", "get")["parameters"].([]any)[1].(map[string]any)["schema"].(map[string]any)
	if limit["default"] != defaultLimit || limit["maximum"] != maxLimit {
		t.Errorf("limit: %v", limit)
	}
}

func TestOpenAPI_IsServed(t *testing.T) {
	w := newWorld(t, testDB(t), nil)
	for _, target := range []string{"/v1/openapi.yaml", "/test/v1/openapi.yaml"} {
		r := w.do(request(target, ""))
		if r.Code != http.StatusOK || r.Body.String() != string(openAPISpec) || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/yaml") {
			t.Errorf("%s: %d %v", target, r.Code, r.Header())
		}
	}
}
