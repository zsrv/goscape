package playerdata

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
)

// Config is the player data API's configuration. The embedded server.Config
// supplies the listener, the timeouts and request logging; its source-IP
// settings are for the log alone, as TrustedProxies decides whose request it
// is.
type Config struct {
	Server server.Config `yaml:",inline"`
	Enable bool          `yaml:"enable"`

	// Profile is the game profile that is read when a request names none.
	Profile string `yaml:"profile"`

	// BackstopRate is how many tokens a minute that have not been seen here
	// before may come from one address: each costs a look at the database, and
	// anybody can make them up. An app has a new one every hour for each of
	// its players. 0 disables it.
	BackstopRate int `yaml:"backstop_rate"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does. BackstopRate
	// goes by the address found this way.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// Revision is the revision of the game that is played here: what skills
	// there are goes by it. The app root sets it.
	Revision uint32 `yaml:"-"`

	// Meter is where requests are counted: the meter of the telemetry module,
	// or nil, the default, for not at all. The app root sets it.
	Meter metric.Meter `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.Server.HTTPListenAddress, "playerdata.http-listen-address", "127.0.0.1", "Player data API listen address.")
	f.StringVar(&c.Server.HTTPListenNetwork, "playerdata.http-listen-network", server.DefaultNetwork, "Player data API listen network.")
	f.IntVar(&c.Server.HTTPListenPort, "playerdata.http-listen-port", 8087, "Player data API listen port.")
	f.DurationVar(&c.Server.ServerGracefulShutdownTimeout, "playerdata.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns.")
	f.DurationVar(&c.Server.HTTPServerReadTimeout, "playerdata.http-read-timeout", 30*time.Second, "Read timeout for the player data HTTP server.")
	f.DurationVar(&c.Server.HTTPServerWriteTimeout, "playerdata.http-write-timeout", 30*time.Second, "Write timeout for the player data HTTP server.")
	f.DurationVar(&c.Server.HTTPServerIdleTimeout, "playerdata.http-idle-timeout", 120*time.Second, "Idle timeout for the player data HTTP server.")
	f.BoolVar(&c.Server.LogSourceIPs, "playerdata.log-source-ips-enabled", true, "Log source IPs on player data requests, from forwarded headers where present.")
	f.StringVar(&c.Server.LogSourceIPsHeader, "playerdata.log-source-ips-header", "", "Header field storing the source IPs for the request log. Empty uses Forwarded, X-Real-IP and X-Forwarded-For.")
	f.StringVar(&c.Server.LogSourceIPsRegex, "playerdata.log-source-ips-regex", "", "Regex for extracting the source IP from the configured header. Must be set together with the header.")
	f.BoolVar(&c.Server.LogSourceIPsFull, "playerdata.log-source-ips-full", false, "Log all source IPs instead of the first match.")

	f.BoolVar(&c.Enable, "playerdata.enable", false, "Whether to run the player data API. While it runs, the login services keep what players gain, hour by hour.")
	f.StringVar(&c.Profile, "playerdata.profile", "main", "Game profile read when a request names none.")
	f.IntVar(&c.BackstopRate, "playerdata.backstop-rate", 600, "New tokens/minute from one address. 0 disables.")
}

func (c *Config) Validate() error {
	if c.Profile == "" {
		return errors.New("playerdata: profile must be set")
	}
	if c.BackstopRate < 0 {
		return fmt.Errorf("playerdata: backstop_rate must not be negative, got %d", c.BackstopRate)
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("playerdata: %w", err)
	}
	return nil
}
