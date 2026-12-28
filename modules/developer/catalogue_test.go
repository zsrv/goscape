package developer

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/modules/hiscore"
)

func TestCatalogue(t *testing.T) {
	if apis, err := catalogue(APIsConfig{}, "https://account.example.test/oidc/token"); err != nil || len(apis) != 0 {
		t.Errorf("nothing offered: %v %v", apis, err)
	}
	cfg := testConfig(t).APIs
	cfg.Hiscores.URL = "https://api.example.test/game"
	apis, err := catalogue(cfg, "https://account.example.test/oidc/token")
	if err != nil || len(apis) != 1 {
		t.Fatalf("%v %v", apis, err)
	}
	a := apis[0]
	for _, want := range []string{`- url: "https://api.example.test/game"`, `- url: "https://api.example.test/game/test"`, `tokenUrl: "https://account.example.test/oidc/token"`} {
		if !strings.Contains(string(a.Raw), want) {
			t.Errorf("the document lacks %s", want)
		}
	}
	if strings.Contains(string(a.Raw), "localhost") || strings.Contains(string(hiscore.OpenAPI()), "example.test") {
		t.Error("an address in the document is not this deployment's, or the original was written to")
	}
	if !a.Automatic || a.PerMinute != 600 || a.Doc.Version == "" || !strings.Contains(string(a.Doc.About), "<h2>When to use it</h2>") {
		t.Errorf("%+v", a)
	}

	// The reference has everything the document describes.
	var paths []string
	for _, op := range a.Doc.Operations {
		paths = append(paths, op.Method+" "+op.Path)
		if op.ID == "" || op.Summary == "" || op.Description == "" || len(op.Parameters) == 0 || len(op.Responses) < 5 {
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
		if !json.Valid([]byte(op.Example)) {
			t.Errorf("%s: the example is not JSON: %s", op.Path, op.Example)
		}
	}
	if want := []string{"GET /v1/leaderboards/{skill}", "GET /v1/players/{player}", "GET /v1/skills"}; !slices.Equal(paths, want) {
		t.Errorf("operations %v, want %v", paths, want)
	}
	if !slices.Contains(a.Doc.Codes, "RateLimited") {
		t.Errorf("codes: %v", a.Doc.Codes)
	}
	// Members keep their order, and null and numbers are what they were.
	if ex := a.Doc.Operations[1].Example; strings.Index(ex, `"player"`) > strings.Index(ex, `"profile"`) || !strings.Contains(ex, `"rank": null`) || !strings.Contains(ex, `"level": 1893`) {
		t.Errorf("example: %s", ex)
	}
	if _, err := withAddresses([]byte("openapi: 3.0.3\n"), "a", "b", "c"); err == nil {
		t.Error("a document without the addresses to replace")
	}
}
