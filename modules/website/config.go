package website

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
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

	Portal PortalConfig `yaml:"portal"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// RequestLimit bounds the pages one address may ask for in a minute. 0
	// switches the limit off.
	RequestLimit int `yaml:"request_limit"`
}

// PortalConfig names the account portal the website shares its login with.
type PortalConfig struct {
	// URL is the portal's public address (its account.public_url): where
	// people are sent to log in, register and log out. Empty means a site
	// nobody logs in to.
	URL string `yaml:"url"`

	// InternalURL is where this process reaches the portal to ask whose
	// session a visitor has. Empty means URL.
	InternalURL string `yaml:"internal_url"`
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
	f.StringVar(&c.Portal.URL, "website.portal-url", "", "Public address of the account portal people log in on (its account.public_url). Empty means a site nobody logs in to.")
	f.StringVar(&c.Portal.InternalURL, "website.portal-internal-url", "", "Address this process reaches the account portal under. Empty means website.portal-url.")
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
	u, err := httpURL("public_url", c.PublicURL)
	if err != nil {
		return err
	}
	switch {
	case u.Path != "" || c.PublicURL != strings.ToLower(c.PublicURL):
		return fmt.Errorf("website: public_url %q must be a lower-case scheme and host and nothing more, such as \"https://www.example.com\"", c.PublicURL)
	case (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80"):
		return fmt.Errorf("website: public_url %q must leave the default port out, as browsers do", c.PublicURL)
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
	if c.Portal.URL == "" && c.Portal.InternalURL != "" {
		return errors.New("website: portal.internal_url needs portal.url: that is where people are sent to log in")
	}
	for name, raw := range map[string]string{"portal.url": c.Portal.URL, "portal.internal_url": c.Portal.InternalURL} {
		if raw == "" {
			continue
		}
		if _, err := httpURL(name, raw); err != nil {
			return err
		}
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("website: %w", err)
	}
	if c.RequestLimit < 0 {
		return fmt.Errorf("website: request_limit must not be negative, got %d", c.RequestLimit)
	}
	return nil
}

// httpURL parses a base address: http or https, a host, no trailing slash
// and nothing after the path.
func httpURL(name, raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(raw, "/") {
		return nil, fmt.Errorf("website: %s %q must be an address such as \"https://account.example.com\", without a trailing slash", name, raw)
	}
	// The value goes into a response header (Content-Security-Policy).
	if strings.ContainsAny(u.Host, " ;,'\"") {
		return nil, fmt.Errorf("website: %s %q has characters that do not belong in a host name", name, raw)
	}
	return u, nil
}

// PortalHints says what about this website's settings and the portal's keeps
// the two from sharing a login, in words for the log. It is for a process
// that runs both: neither module sees the other's settings on its own, and
// each half looks complete by itself.
func (c *Config) PortalHints(portalOrigins []string, cookieDomain string) []string {
	if !c.Enable || c.Portal.URL == "" {
		return nil
	}
	pub, err1 := url.Parse(c.PublicURL)
	portal, err2 := url.Parse(c.Portal.URL)
	if err1 != nil || err2 != nil {
		return nil
	}
	var hints []string
	if !slices.Contains(portalOrigins, c.PublicURL) {
		hints = append(hints, fmt.Sprintf("account.website.origins does not name %s: the portal will not send people back to the website after they log in or out", c.PublicURL))
	}
	host := pub.Hostname()
	shared := host == portal.Hostname() ||
		cookieDomain != "" && (host == cookieDomain || strings.HasSuffix(host, "."+cookieDomain))
	if !shared {
		hints = append(hints, fmt.Sprintf("account.session.cookie_domain %q does not cover %s: the website is never sent the session and will show everybody as logged out", cookieDomain, host))
	}
	return hints
}
