package app

import (
	"strings"
	"testing"
	"time"
)

func TestReadYAML(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       func(*Config) // what it changes of the defaults
	}{
		{"nothing", "", func(*Config) {}},
		{"a comment", "# nothing yet\n", func(*Config) {}},
		{"a value", "target: world\n", func(c *Config) { c.Target = "world" }},
		{"a section keeps the rest of its defaults", "world:\n  enable: true\n", func(c *Config) { c.World.Enable = true }},
		{"a section with nothing in it", "world:\nlogin:\n  # enable: true\n", func(*Config) {}},
		{"a key without a value", "target:\n", func(*Config) {}},
		{"an empty text", "target: \"\"\n", func(c *Config) { c.Target = "" }},
		{"a duration", "shutdown_delay: 90s\n", func(c *Config) { c.ShutdownDelay = 90 * time.Second }},
		{"no duration", "shutdown_delay: 0\n", func(*Config) {}},
		{"yes", "world:\n  enable: yes\n", func(c *Config) { c.World.Enable = true }},
		{"markers", "---\ntarget: world\n...\n", func(c *Config) { c.Target = "world" }},
		{"lines that end as on Windows", "target: world\r\nworld:\r\n  enable: true\r\n", func(c *Config) { c.Target, c.World.Enable = "world", true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, want := NewDefaultConfig(), NewDefaultConfig()
			if err := got.ReadYAML([]byte(tc.text)); err != nil {
				t.Fatal(err)
			}
			tc.want(want)
			sameConfig(t, got, want)
		})
	}
}

func TestReadYAML_Refuses(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"a key that there is none of", "world:\n  nope: 1\n", "line 2: field nope not found"},
		{"a key twice", "target: all\ntarget: world\n", "line 2"},
		{"a word for a number", "world:\n  node_id: abc\n", "line 2"},
		{"a duration without a unit", "shutdown_delay: 5\n", "line 1"},
		{"a second document", "target: world\n---\ntarget: all\n", "line 2: a second document"},
		{"a second document that is none", "target: world\n---\n: : :\n\t", ""},
		{"a tab", "world:\n\tenable: true\n", "L2.C1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := NewDefaultConfig().ReadYAML([]byte(tc.text))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("it says %v, want something with %q", err, tc.want)
			}
		})
	}
}
