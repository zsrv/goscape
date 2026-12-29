package developer

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/portallogin"
)

// Config is the developer module's configuration. The embedded server.Config
// supplies the listener, the timeouts and request logging.
type Config struct {
	Server server.Config `yaml:",inline"`
	Enable bool          `yaml:"enable"`

	// PublicURL is the address people reach the site under: a scheme and a
	// host, nothing more. The account portal sends them back to it after
	// they log in, so account.website.origins has to name it.
	PublicURL string `yaml:"public_url"`

	// Title is the site's name: the header, the browser tab.
	Title string `yaml:"title"`

	// Portal names the account portal, which logs people in. The site is of
	// no use without it.
	Portal portallogin.Config `yaml:"portal"`

	Limits LimitsConfig `yaml:"limits"`

	// APIs is what people can get access to here.
	APIs APIsConfig `yaml:"apis"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// RequestLimit bounds the requests one address may make in a minute. 0
	// switches the limit off.
	RequestLimit int `yaml:"request_limit"`
}

// LimitsConfig bounds what people can make here.
type LimitsConfig struct {
	// TeamsPerPerson is how many teams one person can lead before they can
	// create no more. The personal team does not count.
	TeamsPerPerson int `yaml:"teams_per_person"`
	AppsPerTeam    int `yaml:"apps_per_team"`
	// MembersPerTeam includes open invitations.
	MembersPerTeam int `yaml:"members_per_team"`
}

// APIsConfig has a section for every API that goscape has.
type APIsConfig struct {
	Hiscores APIConfig `yaml:"hiscores"`
	Feed     APIConfig `yaml:"feed"`
	// PlayerData is what is a player's own. An app sees it once an
	// administrator has looked at the app and the player has agreed, so
	// approval cannot be automatic.
	PlayerData APIConfig `yaml:"playerdata"`
}

// APIConfig is how the portal offers one API. It has to be told: the API may
// run in another process, and what is in front of it is the operator's.
type APIConfig struct {
	// URL is the address software reaches the API under, without the
	// version: what comes before /v1. An API without one is not offered.
	URL string `yaml:"url"`

	// Approval is how an app gets access to it in production: "automatic",
	// at once, or "review", once an administrator has said yes.
	Approval string `yaml:"approval"`

	// PerMinute is the limit an app gets: that of every app when approval is
	// automatic, and what is suggested to the administrator otherwise.
	PerMinute int `yaml:"per_minute"`
}

const (
	approvalAutomatic = "automatic"
	approvalReview    = "review"
)

func (c *APIConfig) registerFlags(f *flag.FlagSet, name, approval string, perMinute int) {
	flags := "developer." + name + "-"
	f.StringVar(&c.URL, flags+"url", "", "Address software reaches the "+name+" API under, without the version (/v1). Empty means the portal does not offer it.")
	f.StringVar(&c.Approval, flags+"approval", approval, "How an app gets access to the "+name+" API in production: automatic, or review by an administrator.")
	f.IntVar(&c.PerMinute, flags+"per-minute", perMinute, "Requests a minute an app may make to the "+name+" API unless an administrator sets another limit.")
}

func (c *APIConfig) validate(name string) error {
	if c.URL == "" {
		return nil
	}
	if err := portallogin.ValidateAddress("apis."+name+".url", c.URL); err != nil {
		return err
	}
	if c.Approval != approvalAutomatic && c.Approval != approvalReview {
		return fmt.Errorf("apis.%s.approval must be %q or %q, got %q", name, approvalAutomatic, approvalReview, c.Approval)
	}
	if c.PerMinute < 1 || c.PerMinute > apiaccess.MaxPerMinute {
		return fmt.Errorf("apis.%s.per_minute must be from 1 to %d, got %d", name, apiaccess.MaxPerMinute, c.PerMinute)
	}
	return nil
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.Server.HTTPListenAddress, "developer.http-listen-address", "127.0.0.1", "Developer portal listen address.")
	f.StringVar(&c.Server.HTTPListenNetwork, "developer.http-listen-network", server.DefaultNetwork, "Developer portal listen network.")
	f.IntVar(&c.Server.HTTPListenPort, "developer.http-listen-port", 8085, "Developer portal listen port.")
	f.DurationVar(&c.Server.ServerGracefulShutdownTimeout, "developer.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns.")
	f.DurationVar(&c.Server.HTTPServerReadTimeout, "developer.http-read-timeout", 30*time.Second, "Read timeout for the developer portal HTTP server.")
	f.DurationVar(&c.Server.HTTPServerWriteTimeout, "developer.http-write-timeout", 30*time.Second, "Write timeout for the developer portal HTTP server.")
	f.DurationVar(&c.Server.HTTPServerIdleTimeout, "developer.http-idle-timeout", 120*time.Second, "Idle timeout for the developer portal HTTP server.")
	f.BoolVar(&c.Server.LogSourceIPs, "developer.log-source-ips-enabled", true, "Log source IPs on developer portal requests.")
	f.StringVar(&c.Server.LogSourceIPsHeader, "developer.log-source-ips-header", "", "Header holding the source IP for the request log. Blank uses the built-in Forwarded/X-Real-IP/X-Forwarded-For chain.")
	f.StringVar(&c.Server.LogSourceIPsRegex, "developer.log-source-ips-regex", "", "Regex for extracting the source IP from the configured header. Must be set together with the header.")
	f.BoolVar(&c.Server.LogSourceIPsFull, "developer.log-source-ips-full", false, "Log all source IPs instead of the first match.")

	f.BoolVar(&c.Enable, "developer.enable", false, "Whether to run the developer portal.")
	f.StringVar(&c.PublicURL, "developer.public-url", "", "Externally reachable address of the developer portal: a scheme and a host, no path. Required when it is enabled.")
	f.StringVar(&c.Title, "developer.title", "goscape developers", "Name of the site.")
	c.Portal.RegisterFlags(f, "developer", "Required when the developer portal is enabled.")
	f.IntVar(&c.Limits.TeamsPerPerson, "developer.teams-per-person", 5, "Teams one person can lead before they can create no more, the personal team not counted.")
	f.IntVar(&c.Limits.AppsPerTeam, "developer.apps-per-team", 10, "Apps one team can have.")
	f.IntVar(&c.Limits.MembersPerTeam, "developer.members-per-team", 25, "People one team can have, open invitations included.")
	c.APIs.Hiscores.registerFlags(f, "hiscores", approvalAutomatic, 600)
	c.APIs.Feed.registerFlags(f, "feed", approvalReview, 60)
	c.APIs.PlayerData.registerFlags(f, "playerdata", approvalReview, 120)
	f.IntVar(&c.RequestLimit, "developer.request-limit", 120, "Requests one address may make in a minute. 0 switches the limit off.")
}

// Validate checks an enabled portal's settings. A disabled one is not looked
// at: public_url has no default that could pass.
func (c *Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.PublicURL == "" {
		return errors.New("developer: public_url is required when the developer portal is enabled")
	}
	if err := portallogin.ValidateSite(c.PublicURL); err != nil {
		return fmt.Errorf("developer: %w", err)
	}
	if strings.TrimSpace(c.Title) == "" {
		return errors.New("developer: title must not be empty")
	}
	if c.Portal.URL == "" {
		return errors.New("developer: portal.url is required when the developer portal is enabled: the account portal is where people log in")
	}
	if err := c.Portal.Validate(); err != nil {
		return fmt.Errorf("developer: %w", err)
	}
	for _, l := range []struct {
		name  string
		value int
	}{{"teams_per_person", c.Limits.TeamsPerPerson}, {"apps_per_team", c.Limits.AppsPerTeam}, {"members_per_team", c.Limits.MembersPerTeam}} {
		if l.value < 1 {
			return fmt.Errorf("developer: limits.%s must be at least 1, got %d", l.name, l.value)
		}
	}
	if err := errors.Join(c.APIs.Hiscores.validate("hiscores"), c.APIs.Feed.validate("feed"), c.APIs.PlayerData.validate("playerdata")); err != nil {
		return fmt.Errorf("developer: %w", err)
	}
	if p := c.APIs.PlayerData; p.URL != "" && p.Approval != approvalReview {
		return fmt.Errorf("developer: apis.playerdata.approval must be %q: an administrator looks at every app that asks players for what is their own", approvalReview)
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("developer: %w", err)
	}
	if c.RequestLimit < 0 {
		return fmt.Errorf("developer: request_limit must not be negative, got %d", c.RequestLimit)
	}
	return nil
}

// PortalHints says what about this site's settings and the account portal's
// keeps the two from sharing a login. See portallogin.Config.Hints.
func (c *Config) PortalHints(portalOrigins []string, cookieDomain string) []string {
	if !c.Enable {
		return nil
	}
	return c.Portal.Hints(c.PublicURL, portalOrigins, cookieDomain)
}
