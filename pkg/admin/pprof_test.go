package admin

import (
	"flag"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func get(t *testing.T, s *Server, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// The profiler is not served unless it is asked for: a listener wired for
// probes alone must not hand out heap and goroutine dumps.
func TestPprofIsOffByDefault(t *testing.T) {
	var c Config
	fset := flag.NewFlagSet("", flag.PanicOnError)
	c.RegisterFlagsAndApplyDefaults(fset)
	if c.Pprof {
		t.Fatal("default admin.pprof = true, want false")
	}
	if f := fset.Lookup("admin.pprof"); f == nil || f.DefValue != "false" {
		t.Fatalf("flag admin.pprof missing or its default is not false: %+v", f)
	}

	s := NewServer("127.0.0.1:0", readyFunc(true, "", nil))
	for _, path := range []string{"/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/goroutine", "/debug/pprof/profile", "/debug/pprof/trace", "/debug/pprof/symbol", "/debug/pprof/cmdline"} {
		if rec := get(t, s, http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with pprof off = %d, want 404", path, rec.Code)
		}
	}
}

// Turned on, the listener serves the index and the named profiles, and the
// probes keep working beside them.
func TestPprofServesTheProfiles(t *testing.T) {
	s := NewServer("127.0.0.1:0", readyFunc(true, "", nil))
	s.EnablePprof()

	if rec := get(t, s, http.MethodGet, "/debug/pprof/"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "goroutine") {
		t.Errorf("GET /debug/pprof/ = %d, want 200 and the profile index", rec.Code)
	}
	for _, path := range []string{"/debug/pprof/heap", "/debug/pprof/goroutine?debug=1", "/debug/pprof/allocs", "/debug/pprof/symbol"} {
		if rec := get(t, s, http.MethodGet, path); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("GET %s = %d with %d bytes, want 200 and a body", path, rec.Code, rec.Body.Len())
		}
	}
	if rec := get(t, s, http.MethodPost, "/debug/pprof/symbol"); rec.Code != http.StatusOK {
		t.Errorf("POST /debug/pprof/symbol = %d, want 200 (go tool pprof posts addresses to it)", rec.Code)
	}
	// A goroutine dump names this test: it is the real profiler.
	if rec := get(t, s, http.MethodGet, "/debug/pprof/goroutine?debug=2"); !strings.Contains(rec.Body.String(), "TestPprofServesTheProfiles") {
		t.Errorf("the goroutine dump does not show the calling test")
	}
	if rec := get(t, s, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz with pprof on = %d, want 200", rec.Code)
	}
	if rec := get(t, s, http.MethodGet, "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("GET /readyz with pprof on = %d, want 200", rec.Code)
	}
}

// The command line is never served: it can carry a secret passed as a flag,
// and `go tool pprof` does not need it.
func TestPprofDoesNotServeTheCommandLine(t *testing.T) {
	s := NewServer("127.0.0.1:0", readyFunc(true, "", nil))
	s.EnablePprof()
	rec := get(t, s, http.MethodGet, "/debug/pprof/cmdline")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /debug/pprof/cmdline = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), os.Args[0]) {
		t.Fatalf("the response carries the command line")
	}
}

// The profiler changes nothing for the other methods.
func TestPprofRefusesOtherMethods(t *testing.T) {
	s := NewServer("127.0.0.1:0", readyFunc(true, "", nil))
	s.EnablePprof()
	for _, path := range []string{"/debug/pprof/heap", "/debug/pprof/profile", "/debug/pprof/trace"} {
		if rec := get(t, s, http.MethodPost, path); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", path, rec.Code)
		}
	}
}

func TestConfigValidate_PprofNeedsAListener(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{"both off", Config{}, false},
		{"listener only", Config{Listen: ":9100"}, false},
		{"listener and pprof", Config{Listen: ":9100", Pprof: true}, false},
		{"pprof with no listener", Config{Pprof: true}, true},
	} {
		if err := tc.cfg.Validate(); (err != nil) != tc.wantErr {
			t.Errorf("%s: Validate() = %v, want error: %v", tc.name, err, tc.wantErr)
		}
	}
}

// Importing net/http/pprof registers the profiler on http.DefaultServeMux as
// a side effect. That is harmless only while nothing serves that mux, so no
// goscape server may: every http.Server here is given its own handler. This
// scans the tree for the ways a program ends up serving the default mux.
func TestNothingServesTheDefaultMux(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root not found from the package directory: %v", err)
	}
	banned := []string{
		"http.DefaultServeMux",
		"http.ListenAndServe(",
		"http.ListenAndServeTLS(",
		"http.Handle(",
		"http.HandleFunc(",
		"http.Serve(",
		"http.ServeTLS(",
	}
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "node_modules" || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		n := 0
		for line := range strings.SplitSeq(string(raw), "\n") {
			n++
			code, _, _ := strings.Cut(line, "//")
			for _, b := range banned {
				if strings.Contains(code, b) {
					t.Errorf("%s:%d uses %s — that serves or fills http.DefaultServeMux, which carries the profiler since pkg/admin imports net/http/pprof", path, n, b)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if checked < 100 {
		t.Fatalf("only %d Go files scanned; the walk did not cover the module", checked)
	}
}
