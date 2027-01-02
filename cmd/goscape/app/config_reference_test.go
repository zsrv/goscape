package app

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// TestConfigReference holds examples/full-config-reference.yaml to what it
// says of itself: every key there is, each at its default, except that the
// four modules the game needs are switched on. A key that is written there as
// a comment ("#key: value") counts.
func TestConfigReference(t *testing.T) {
	file, err := os.ReadFile("../../../examples/full-config-reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`(?m)^( *)#([a-z0-9_]+:(?: .*)?)$`).ReplaceAll(file, []byte("$1$2"))

	var have yaml.Node
	if err := yaml.Unmarshal(text, &have); err != nil {
		t.Fatal(err)
	}
	var missing []string
	var walk func(typ reflect.Type, in *yaml.Node, path string)
	walk = func(typ reflect.Type, in *yaml.Node, path string) {
		below := map[string]*yaml.Node{}
		for pair := range slices.Chunk(in.Content, 2) {
			below[pair[0].Value] = pair[1]
		}
		for field := range typ.Fields() {
			name, opts, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if name == "-" || !field.IsExported() {
				continue
			}
			if opts == "inline" {
				walk(field.Type, in, path)
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			value, ok := below[name]
			if !ok {
				missing = append(missing, path+name)
				continue
			}
			if value.Kind == yaml.MappingNode && field.Type.Kind() == reflect.Struct {
				walk(field.Type, value, path+name+".")
			}
		}
	}
	walk(reflect.TypeFor[Config](), have.Content[0], "")
	if len(missing) > 0 {
		t.Errorf("the reference lacks %s", strings.Join(missing, ", "))
	}

	// log_level of a module has no default of its own: it is the one above.
	text = regexp.MustCompile(`(?m)^ +log_level: info\n`).ReplaceAll(text, nil)
	got, want := NewDefaultConfig(), NewDefaultConfig()
	if err := got.ReadYAML(text); err != nil {
		t.Fatal(err)
	}
	want.OnDemand.Enable, want.World.Enable, want.Login.Enable, want.Friends.Enable = true, true, true, true
	sameConfig(t, got, want)
}

// sameConfig compares two configurations as text, in which an empty list and
// none are the same.
func sameConfig(t *testing.T, got, want *Config) {
	t.Helper()
	gotText, err := yaml.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantText, err := yaml.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	gotLines, wantLines := strings.Split(string(gotText), "\n"), strings.Split(string(wantText), "\n")
	if len(gotLines) != len(wantLines) {
		t.Errorf("it has %d lines, want %d", len(gotLines), len(wantLines))
	}
	for i := range min(len(gotLines), len(wantLines)) {
		if gotLines[i] != wantLines[i] {
			t.Errorf("it says %q, want %q", gotLines[i], wantLines[i])
		}
	}
}
