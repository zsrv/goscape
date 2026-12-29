package developer

import (
	"strings"
	"testing"
)

func TestConfig_Validate(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Config)
		want string // "" for valid
	}{
		{"the least", func(*Config) {}, ""},
		{"all of it", func(c *Config) {
			c.PublicURL, c.Portal.URL, c.Portal.InternalURL = "https://developers.example.com", "https://account.example.com", "http://127.0.0.1:8081"
			c.TrustedProxies = []string{"10.0.0.0/8"}
			c.Limits = LimitsConfig{1, 1, 1}
		}, ""},
		{"off, and nothing set", func(c *Config) { *c = Config{} }, ""},
		{"no public_url", func(c *Config) { c.PublicURL = "" }, "public_url is required"},
		{"a trailing slash", func(c *Config) { c.PublicURL = "https://developers.example.com/" }, "trailing slash"},
		{"no title", func(c *Config) { c.Title = " " }, "title"},
		{"no portal", func(c *Config) { c.Portal.URL = "" }, "portal.url is required"},
		{"a portal that is no address", func(c *Config) { c.Portal.URL = "account" }, "portal.url"},
		{"no teams", func(c *Config) { c.Limits.TeamsPerPerson = 0 }, "limits.teams_per_person"},
		{"no apps", func(c *Config) { c.Limits.AppsPerTeam = -1 }, "limits.apps_per_team"},
		{"no members", func(c *Config) { c.Limits.MembersPerTeam = 0 }, "limits.members_per_team"},
		{"a proxy that is no CIDR", func(c *Config) { c.TrustedProxies = []string{"10.0.0.1"} }, "trusted_proxies"},
		{"an API", func(c *Config) { c.APIs.Hiscores = APIConfig{"https://api.example.com/game", "review", 1} }, ""},
		{"the other API", func(c *Config) { c.APIs.Feed = APIConfig{"https://api.example.com/feed", "automatic", 1} }, ""},
		{"the other API, an approval there is not", func(c *Config) { c.APIs.Feed.Approval = "yes" }, "apis.feed.approval"},
		{"a player's own", func(c *Config) { c.APIs.PlayerData = APIConfig{"https://api.example.com/player", "review", 1} }, ""},
		{"a player's own, to anybody", func(c *Config) { c.APIs.PlayerData.Approval = "automatic" }, "apis.playerdata.approval must be \"review\""},
		{"a player's own, not offered", func(c *Config) { c.APIs.PlayerData = APIConfig{Approval: "automatic"} }, ""},
		{"a player's own, at no address", func(c *Config) { c.APIs.PlayerData.URL = "api" }, "apis.playerdata.url"},
		{"no API", func(c *Config) { c.APIs = APIsConfig{} }, ""},
		{"an API with a slash after it", func(c *Config) { c.APIs.Hiscores.URL = "https://api.example.com/" }, "apis.hiscores.url"},
		{"an API that is no address", func(c *Config) { c.APIs.Hiscores.URL = "api.example.com" }, "apis.hiscores.url"},
		{"an approval there is not", func(c *Config) { c.APIs.Hiscores.Approval = "yes" }, "apis.hiscores.approval"},
		{"an API nobody may ask", func(c *Config) { c.APIs.Hiscores.PerMinute = 0 }, "apis.hiscores.per_minute"},
		{"an API without a limit", func(c *Config) { c.APIs.Hiscores.PerMinute = 100_001 }, "apis.hiscores.per_minute"},
		{"a negative limit", func(c *Config) { c.RequestLimit = -1 }, "request_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t)
			tc.edit(&c)
			err := c.Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Error(err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "developer: ")):
				t.Errorf("got %v, want an error about %q", err, tc.want)
			}
		})
	}
}

func TestPortalHints(t *testing.T) {
	c := testConfig(t)
	c.PublicURL, c.Portal.URL = "https://developers.example.com", "https://account.example.com"
	if got := c.PortalHints([]string{"https://www.example.com"}, "example.com"); len(got) != 1 || !strings.Contains(got[0], "account.website.origins") {
		t.Errorf("a portal that knows the website alone: %q", got)
	}
	if got := c.PortalHints([]string{"https://www.example.com", c.PublicURL}, "example.com"); len(got) != 0 {
		t.Errorf("a portal that knows both: %q", got)
	}
	c.Enable = false
	if got := c.PortalHints(nil, ""); len(got) != 0 {
		t.Errorf("a developer portal that is off: %q", got)
	}
}
