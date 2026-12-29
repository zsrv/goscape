package developer

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/modules/feed"
	"github.com/zsrv/goscape/modules/hiscore"
	"github.com/zsrv/goscape/modules/playerdata"
	"github.com/zsrv/goscape/pkg/portallogin"
)

func TestCatalogue(t *testing.T) {
	portal := portallogin.New(portallogin.Config{URL: "https://account.example.test"}).Links("")
	if apis, err := catalogue(APIsConfig{}, portal); err != nil || len(apis) != 0 {
		t.Errorf("nothing offered: %v %v", apis, err)
	}
	cfg := testConfig(t).APIs
	cfg.Hiscores.URL, cfg.Feed.URL, cfg.PlayerData.URL = "https://api.example.test/game", "https://feed.example.test", "https://api.example.test/player"
	apis, err := catalogue(cfg, portal)
	if err != nil || len(apis) != 3 {
		t.Fatalf("%v %v", apis, err)
	}
	for i, c := range []struct {
		url, original string
		automatic     bool
		perMinute     int
		operations    []string
		says          []string
	}{
		{cfg.Hiscores.URL, string(hiscore.OpenAPI()), true, 600, []string{"GET /v1/leaderboards/{skill}", "GET /v1/players/{player}", "GET /v1/skills"}, nil},
		{cfg.Feed.URL, string(feed.OpenAPI()), false, 60, []string{"GET /v1/events", "GET /v1/events/stream"}, nil},
		{cfg.PlayerData.URL, string(playerdata.OpenAPI()), false, 120, []string{"GET /v1/player", "GET /v1/player/experience"},
			[]string{`authorizationUrl: "https://account.example.test/oidc/authorize"`, `refreshUrl: "https://account.example.test/oidc/token"`}},
	} {
		a := apis[i]
		for _, want := range append(c.says, `- url: "`+c.url+`"`, `- url: "`+c.url+`/test"`, `tokenUrl: "https://account.example.test/oidc/token"`) {
			if !strings.Contains(string(a.Raw), want) {
				t.Errorf("the document of %s lacks %s", a.ID, want)
			}
		}
		if strings.Contains(string(a.Raw), "localhost") || strings.Contains(c.original, "example.test") {
			t.Errorf("an address in the document of %s is not this deployment's, or the original was written to", a.ID)
		}
		if a.Automatic != c.automatic || a.PerMinute != c.perMinute || a.Doc.Version == "" || !strings.Contains(string(a.Doc.About), `<h2 id="when-to-use-it">When to use it</h2>`) {
			t.Errorf("%+v", a)
		}
		if ops := operations(t, a); !slices.Equal(ops, c.operations) {
			t.Errorf("operations %v, want %v", ops, c.operations)
		}
		var hooks []string
		for _, w := range a.Doc.Webhooks {
			hooks = append(hooks, w.ID)
			if w.Method != "POST" || w.Summary == "" || w.Description == "" || len(w.Parameters) != 4 || len(w.Responses) != 3 || !json.Valid([]byte(w.Example)) {
				t.Errorf("webhook: %+v", w)
			}
		}
		if a.ID == "feed" != slices.Equal(hooks, []string{"deliverEvents"}) || a.ID != "feed" && hooks != nil {
			t.Errorf("the webhooks of %s: %q", a.ID, hooks)
		}
		if !slices.Contains(a.Doc.Codes, "RateLimited") {
			t.Errorf("codes: %v", a.Doc.Codes)
		}
	}

	// Members keep their order, and null and numbers are what they were.
	if ex := apis[0].Doc.Operations[1].Example; strings.Index(ex, `"player"`) > strings.Index(ex, `"profile"`) || !strings.Contains(ex, `"rank": null`) || !strings.Contains(ex, `"level": 1893`) {
		t.Errorf("example: %s", ex)
	}
	if ex := apis[1].Doc.Operations[1].Example; !strings.Contains(ex, "\nid: 48214\ndata: {") {
		t.Errorf("example of a stream: %s", ex)
	}
	if _, err := withAddresses([]byte("openapi: 3.0.3\n"), "a", api{}, portal); err == nil {
		t.Error("a document without the addresses to replace")
	}
}

// operations lists what the reference has, and checks that everything the
// document describes is there.
func operations(t *testing.T, a api) []string {
	t.Helper()
	var paths []string
	for _, op := range a.Doc.Operations {
		paths = append(paths, op.Method+" "+op.Path)
		if op.ID == "" || op.Summary == "" || op.Description == "" || (len(op.Parameters) == 0 && op.ID != "getPlayer") || len(op.Responses) < 5 {
			t.Errorf("%s: %+v", op.Path, op)
		}
		for _, p := range op.Parameters {
			if p.Name == "" || p.In == "" || p.Description == "" {
				t.Errorf("%s: parameter %+v", op.Path, p)
			}
		}
		for _, r := range op.Responses {
			if r.Description == "" {
				t.Errorf("%s: response %+v", op.Path, r)
			}
		}
		if !json.Valid([]byte(op.Example)) && op.ID != "streamEvents" {
			t.Errorf("%s: the example is not JSON: %s", op.Path, op.Example)
		}
	}
	return paths
}
