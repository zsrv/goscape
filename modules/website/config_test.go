package website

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
			c.PublicURL, c.Portal.URL, c.Portal.InternalURL = "https://www.example.com", "https://account.example.com", "http://127.0.0.1:8081"
			c.PlayURL, c.TrustedProxies = "/rs2.cgi", []string{"10.0.0.0/8"}
		}, ""},
		{"off, and nothing set", func(c *Config) { *c = Config{} }, ""},
		{"no public_url", func(c *Config) { c.PublicURL = "" }, "public_url is required"},
		{"a trailing slash", func(c *Config) { c.PublicURL = "https://www.example.com/" }, "trailing slash"},
		{"a path", func(c *Config) { c.PublicURL = "https://www.example.com/game" }, "nothing more"},
		{"capitals", func(c *Config) { c.PublicURL = "https://WWW.example.com" }, "lower-case"},
		{"the default port", func(c *Config) { c.PublicURL = "https://www.example.com:443" }, "default port"},
		{"no scheme", func(c *Config) { c.PublicURL = "www.example.com" }, "public_url"},
		{"no title", func(c *Config) { c.Title = " " }, "title"},
		{"no profile", func(c *Config) { c.Profile = "" }, "profile"},
		{"a portal that is no address", func(c *Config) { c.Portal.URL = "account" }, "portal.url"},
		{"a portal that would break the policy", func(c *Config) { c.Portal.URL = "https://a;b" }, "portal.url"},
		{"an internal address alone", func(c *Config) { c.Portal.InternalURL = "http://127.0.0.1:8081" }, "needs portal.url"},
		{"a proxy that is no CIDR", func(c *Config) { c.TrustedProxies = []string{"10.0.0.1"} }, "website: trusted_proxies"},
		{"a negative limit", func(c *Config) { c.RequestLimit = -1 }, "request_limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t)
			tc.edit(&c)
			err := c.Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Error(err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "website: ")):
				t.Errorf("got %v, want an error about %q", err, tc.want)
			}
		})
	}
}

func TestPortalHints(t *testing.T) {
	const www, acct = "https://www.example.com", "https://account.example.com"
	for _, tc := range []struct {
		name           string
		public, portal string
		origins        []string
		domain         string
		want           []string
	}{
		{"shared", www, acct, []string{www}, "example.com", nil},
		{"on one host", "http://localhost:8084", "http://localhost:8081", []string{"http://localhost:8084"}, "", nil},
		{"nothing set", www, acct, nil, "", []string{"account.website.origins", "cookie_domain"}},
		{"the portal's own host as the domain", www, acct, []string{www}, "account.example.com", []string{"cookie_domain"}},
		{"another domain that ends alike", "https://www.notexample.com", acct, []string{"https://www.notexample.com"}, "example.com", []string{"cookie_domain"}},
		{"no portal", www, "", nil, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testConfig(t)
			c.PublicURL, c.Portal.URL = tc.public, tc.portal
			got := c.PortalHints(tc.origins, tc.domain)
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want hints about %q", got, tc.want)
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], w) {
					t.Errorf("hint %q is not about %s", got[i], w)
				}
			}
		})
	}
}
