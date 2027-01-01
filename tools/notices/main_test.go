package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A program that uses a package of another module, in a workspace so that no
// module has to be fetched.
func program(t *testing.T, files map[string]string) options {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{
		"go.work":         "go 1.27\nuse ./app\nuse ./lib\n",
		"app/go.mod":      "module example.com/app\ngo 1.27\n",
		"app/LICENSE":     "the program's licence",
		"app/cmd/main.go": "package main\nimport _ \"example.com/lib/sub\"\nfunc main() {}\n",
		"lib/go.mod":      "module example.com/lib\ngo 1.27\n",
		"lib/LICENSE":     "the library's licence",
		"lib/sub/sub.go":  "package sub\n",
		"lib/other/o.go":  "package other\n",
	}
	for name, body := range files {
		all[name] = body
	}
	for name, body := range all {
		if body == "" {
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOWORK", "")
	t.Setenv("GOFLAGS", "")
	return options{dir: filepath.Join(dir, "app"), packages: []string{"./cmd"}}
}

func TestNotices(t *testing.T) {
	out, err := notices(program(t, map[string]string{
		"lib/sub/NOTICE.txt":                 "a notice beside the package",
		"lib/sub/csrc/COPYING":               "the licence of C code below it",
		"lib/other/LICENSE":                  "the licence of a package that is not linked",
		"lib/sub/license.go":                 "package sub // code, not a licence",
		"app/tools/notices/own/port.txt":     "Title: A port\nFrom: https://example.com\nWhere: cmd/main.go\n\nthe licence of the original\n",
		"lib/port/LICENSE":                   "the licence of what the library took in",
		"lib/tools/notices/own/port.txt":     "Title: The library's port\nWhere: port\nText: port/LICENSE\n",
		"lib/tools/notices/own/not-this.bak": "nonsense",
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"A port\n\nFrom:  https://example.com\nWhere: cmd/main.go\n\nthe licence of the original",
		"The library's port\n\nWhere: example.com/lib, port\n\nthe licence of what the library took in",
		"Go's standard library and runtime\n\nCopyright",
		"example.com/lib\n\nthe library's licence",
		"example.com/lib (sub/NOTICE.txt)\n\na notice beside the package",
		"example.com/lib (sub/csrc/COPYING)\n\nthe licence of C code below it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing:\n%s", want)
		}
	}
	for _, not := range []string{"the program's licence", "not linked", "code, not a licence", "nonsense"} {
		if strings.Contains(got, not) {
			t.Errorf("should not be there: %s", not)
		}
	}
	if t.Failed() {
		t.Log(got)
	}
}

func TestNotices_ModuleWithoutLicence(t *testing.T) {
	// A notice alone is not a licence.
	_, err := notices(program(t, map[string]string{"lib/LICENSE": "", "lib/NOTICE": "a notice"}))
	if err == nil || !strings.Contains(err.Error(), "example.com/lib") {
		t.Fatalf("err = %v, want one that names the module", err)
	}
}

func TestNotices_DescriptionOfNothing(t *testing.T) {
	for name, text := range map[string]string{
		"place that is gone": "Title: A port\nWhere: cmd/gone.go\n\ntext\n",
		"no text":            "Title: A port\nWhere: cmd\n",
		"text that is gone":  "Title: A port\nWhere: cmd\nText: cmd/LICENSE\n",
		"no title":           "Where: cmd\n\ntext\n",
		"misspelt":           "Titel: A port\nWhere: cmd\n\ntext\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := notices(program(t, map[string]string{"app/tools/notices/own/port.txt": text})); err == nil {
				t.Error("no error")
			}
		})
	}
}

// The programs of this repository have all their texts.
func TestThisRepository(t *testing.T) {
	out, err := notices(options{dir: "../..", packages: []string{"./cmd/goscape", "./cmd/goscape-cli"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"LostCityRS/Engine-TS", "Yuta Mori", "Apache License"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("says nothing of %q", want)
		}
	}
}
