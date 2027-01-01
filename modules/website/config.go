package website

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/portallogin"
)

// Config is the website module's configuration. The embedded server.Config
// supplies the listener, the timeouts and request logging.
type Config struct {
	Server server.Config `yaml:",inline"`
	Enable bool          `yaml:"enable"`

	// PublicURL is the address people reach the website under: a scheme and
	// a host, nothing more. It is where the account portal sends them back
	// to after logging in or out, so the portal has to name the same value
	// in account.website.origins.
	PublicURL string `yaml:"public_url"`

	// Title is the site's name: the header, the browser tab.
	Title string `yaml:"title"`

	// PlayURL is where "Play now" leads. Empty leaves the link out.
	PlayURL string `yaml:"play_url"`

	// Profile is the game profile whose hiscores and players are shown.
	Profile string `yaml:"profile"`

	// NewsDir holds the news, one Markdown file an item (see news.go).
	// Empty means the site has no news.
	NewsDir string `yaml:"news_dir"`

	// Portal names the account portal the site shares its login with. Without
	// an address the site is one nobody logs in to.
	Portal portallogin.Config `yaml:"portal"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// RequestLimit bounds the pages one address may ask for in a minute. 0
	// switches the limit off.
	RequestLimit int `yaml:"request_limit"`

	// Revision is the revision of the game that is played here: what skills
	// there are goes by it. The app root sets it.
	Revision uint32 `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.Server.HTTPListenAddress, "website.http-listen-address", "127.0.0.1", "Website listen address.")
	f.StringVar(&c.Server.HTTPListenNetwork, "website.http-listen-network", server.DefaultNetwork, "Website listen network.")
	f.IntVar(&c.Server.HTTPListenPort, "website.http-listen-port", 8084, "Website listen port.")
	f.DurationVar(&c.Server.ServerGracefulShutdownTimeout, "website.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns.")
	f.DurationVar(&c.Server.HTTPServerReadTimeout, "website.http-read-timeout", 30*time.Second, "Read timeout for the website HTTP server.")
	f.DurationVar(&c.Server.HTTPServerWriteTimeout, "website.http-write-timeout", 30*time.Second, "Write timeout for the website HTTP server.")
	f.DurationVar(&c.Server.HTTPServerIdleTimeout, "website.http-idle-timeout", 120*time.Second, "Idle timeout for the website HTTP server.")
	f.BoolVar(&c.Server.LogSourceIPs, "website.log-source-ips-enabled", true, "Log source IPs on website requests.")
	f.StringVar(&c.Server.LogSourceIPsHeader, "website.log-source-ips-header", "", "Header holding the source IP for the request log. Blank uses the built-in Forwarded/X-Real-IP/X-Forwarded-For chain.")
	f.StringVar(&c.Server.LogSourceIPsRegex, "website.log-source-ips-regex", "", "Regex for extracting the source IP from the configured header. Must be set together with the header.")
	f.BoolVar(&c.Server.LogSourceIPsFull, "website.log-source-ips-full", false, "Log all source IPs instead of the first match.")

	f.BoolVar(&c.Enable, "website.enable", false, "Whether to run the game website.")
	f.StringVar(&c.PublicURL, "website.public-url", "", "Externally reachable address of the website: a scheme and a host, no path. Required when the website is enabled.")
	f.StringVar(&c.Title, "website.title", "goscape", "Name of the site.")
	f.StringVar(&c.PlayURL, "website.play-url", "", "Where \"Play now\" leads. Empty leaves the link out.")
	f.StringVar(&c.Profile, "website.profile", "main", "Game profile whose hiscores and players online are shown.")
	f.StringVar(&c.NewsDir, "website.news-dir", "", "Directory holding the news, one Markdown file an item. Empty means no news.")
	c.Portal.RegisterFlags(f, "website", "Empty means a site nobody logs in to.")
	f.IntVar(&c.RequestLimit, "website.request-limit", 120, "Pages one address may ask for in a minute. 0 switches the limit off.")
}

// Validate checks an enabled website's settings. A disabled one is not
// looked at: public_url has no default that could pass.
func (c *Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.PublicURL == "" {
		return errors.New("website: public_url is required when the website is enabled")
	}
	if err := portallogin.ValidateSite(c.PublicURL); err != nil {
		return fmt.Errorf("website: %w", err)
	}
	if strings.TrimSpace(c.Title) == "" {
		return errors.New("website: title must not be empty")
	}
	if c.Profile == "" {
		return errors.New("website: profile must not be empty")
	}
	if c.PlayURL != "" {
		if _, err := url.Parse(c.PlayURL); err != nil {
			return fmt.Errorf("website: play_url: %w", err)
		}
	}
	if err := c.Portal.Validate(); err != nil {
		return fmt.Errorf("website: %w", err)
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("website: %w", err)
	}
	if c.RequestLimit < 0 {
		return fmt.Errorf("website: request_limit must not be negative, got %d", c.RequestLimit)
	}
	return nil
}

// PortalHints says what about this website's settings and the portal's keeps
// the two from sharing a login. See portallogin.Config.Hints.
func (c *Config) PortalHints(portalOrigins []string, cookieDomain string) []string {
	if !c.Enable {
		return nil
	}
	return c.Portal.Hints(c.PublicURL, portalOrigins, cookieDomain)
}
