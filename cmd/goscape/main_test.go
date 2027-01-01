package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goscape/goscape-services/pkg/admin"
)

func TestRun(t *testing.T) {
	file := filepath.Join(t.TempDir(), "goscape.yaml")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("log_level: ${GOSCAPE_TEST_LEVEL}\n")
	t.Setenv("GOSCAPE_TEST_LEVEL", "warn")

	for _, tc := range []struct {
		name string
		args []string
		code int
		want string // in what it says
	}{
		{"version needs no file", []string{"--version"}, 0, "goscape "},
		{"help", []string{"--help"}, 0, "config.file"},
		{"verify", []string{"--config.file", file, "--config.expand-env", "--config.verify"}, 0, ""},
		{"verify, with values", []string{"--config.verify=true", "--config.expand-env=true", "--config.file=" + file}, 0, ""},
		{"a variable left as it is", []string{"--config.file", file, "--config.verify"}, 1, "GOSCAPE_TEST_LEVEL"},
		{"no such file", []string{"--config.file", file + ".none"}, 1, "failed to read"},
		{"no such flag", []string{"--no-such-flag"}, 1, "no-such-flag"},
		// What comes after an argument that is not a flag would be ignored.
		{"an argument", []string{"--config.verify", "true", "--target=none"}, 1, `unexpected argument "true"`},
		{"health without an address", []string{"--health"}, 1, "admin.listen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tc.args, &stdout, &stderr); code != tc.code {
				t.Errorf("exit code %d, want %d", code, tc.code)
			}
			if out := stdout.String() + stderr.String(); !strings.Contains(out, tc.want) {
				t.Errorf("it says %q, want something with %q", out, tc.want)
			}
		})
	}
}

// TestRun_Health: --health asks the server that the same configuration starts.
func TestRun_Health(t *testing.T) {
	ready := false
	srv := admin.NewServer("127.0.0.1:0", func(context.Context) (bool, string, map[string]string) {
		return ready, "starting", nil
	})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	file := filepath.Join(t.TempDir(), "goscape.yaml")
	if err := os.WriteFile(file, []byte("admin:\n  listen: "+srv.Addr()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	args := []string{"--config.file", file, "--health"}
	if code := run(args, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "starting") {
		t.Errorf("not ready: exit code %d, %q", code, stderr.String())
	}
	ready = true
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Errorf("ready: exit code %d, %q", code, stderr.String())
	}
}
