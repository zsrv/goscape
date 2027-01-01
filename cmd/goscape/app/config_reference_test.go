package app

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v2"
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

	var have yaml.MapSlice
	if err := yaml.Unmarshal(text, &have); err != nil {
		t.Fatal(err)
	}
	var missing []string
	var walk func(typ reflect.Type, in yaml.MapSlice, path string)
	walk = func(typ reflect.Type, in yaml.MapSlice, path string) {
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
			i := slices.IndexFunc(in, func(item yaml.MapItem) bool { return item.Key == name })
			if i < 0 {
				missing = append(missing, path+name)
				continue
			}
			if below, ok := in[i].Value.(yaml.MapSlice); ok && field.Type.Kind() == reflect.Struct {
				walk(field.Type, below, path+name+".")
			}
		}
	}
	walk(reflect.TypeFor[Config](), have, "")
	if len(missing) > 0 {
		t.Errorf("the reference lacks %s", strings.Join(missing, ", "))
	}

	// log_level of a module has no default of its own: it is the one above.
	text = regexp.MustCompile(`(?m)^ +log_level: info\n`).ReplaceAll(text, nil)
	got, want := NewDefaultConfig(), NewDefaultConfig()
	if err := yaml.UnmarshalStrict(text, got); err != nil {
		t.Fatal(err)
	}
	want.OnDemand.Enable, want.World.Enable, want.Login.Enable, want.Friends.Enable = true, true, true, true
	// As text, in which an empty list and none are the same.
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
		t.Errorf("read, the reference has %d lines, and the defaults %d", len(gotLines), len(wantLines))
	}
	for i := range min(len(gotLines), len(wantLines)) {
		if gotLines[i] != wantLines[i] {
			t.Errorf("the reference says %q, the default is %q", gotLines[i], wantLines[i])
		}
	}
}
