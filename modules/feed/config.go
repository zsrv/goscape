package feed

import (
	"flag"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
)

// Config is the event feed's configuration. The embedded server.Config
// supplies the listener, the timeouts and request logging; its source-IP
// settings are for the log alone, as TrustedProxies decides whose request it
// is. Its read and write timeouts are for the ordinary requests: a stream has
// its own.
type Config struct {
	Server server.Config `yaml:",inline"`
	Enable bool          `yaml:"enable"`

	// StreamsPerApp is how many streams an app may have open at once, in each
	// environment. 0 is no such limit.
	StreamsPerApp int `yaml:"streams_per_app"`

	// MaxStreams is how many streams this process serves in all. 0 is no such
	// limit.
	MaxStreams int `yaml:"max_streams"`

	// BackstopRate is how many tokens a minute that are not known already may
	// come from one address: each costs a look at the database, and anybody
	// can make them up. 0 disables it.
	BackstopRate int `yaml:"backstop_rate"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does. BackstopRate
	// goes by the address found this way.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// SharedAppRate is how many requests a minute all registered software may
	// make together, apart from the apps an administrator has set a limit for.
	// 0 disables it.
	SharedAppRate int `yaml:"shared_app_rate"`

	// Webhooks is about sending events to the addresses that teams set up in
	// the developer portal. It is off unless asked for: it has this process
	// make requests to servers of other people's choosing.
	Webhooks WebhooksConfig `yaml:"webhooks"`

	// Meter is where requests and streams are counted: the meter of the
	// telemetry module, or nil, the default, for not at all. The app root sets
	// it.
	Meter metric.Meter `yaml:"-"`

	// Revision is the revision of the game that is played here: what skills
	// there are goes by it. The app root sets it.
	Revision uint32 `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.Server.HTTPListenAddress, "feed.http-listen-address", "127.0.0.1", "Event feed listen address.")
	f.StringVar(&c.Server.HTTPListenNetwork, "feed.http-listen-network", server.DefaultNetwork, "Event feed listen network.")
	f.IntVar(&c.Server.HTTPListenPort, "feed.http-listen-port", 8086, "Event feed listen port.")
	f.DurationVar(&c.Server.ServerGracefulShutdownTimeout, "feed.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns.")
	f.DurationVar(&c.Server.HTTPServerReadTimeout, "feed.http-read-timeout", 30*time.Second, "Read timeout for the event feed's HTTP server.")
	f.DurationVar(&c.Server.HTTPServerWriteTimeout, "feed.http-write-timeout", 30*time.Second, "Write timeout for the event feed's HTTP server. Streams are not held to it.")
	f.DurationVar(&c.Server.HTTPServerIdleTimeout, "feed.http-idle-timeout", 120*time.Second, "Idle timeout for the event feed's HTTP server.")
	f.BoolVar(&c.Server.LogSourceIPs, "feed.log-source-ips-enabled", true, "Log source IPs on event feed requests.")
	f.StringVar(&c.Server.LogSourceIPsHeader, "feed.log-source-ips-header", "", "Header holding the source IP for the request log. Blank uses the built-in Forwarded/X-Real-IP/X-Forwarded-For chain.")
	f.StringVar(&c.Server.LogSourceIPsRegex, "feed.log-source-ips-regex", "", "Regex for extracting the source IP from the configured header. Must be set together with the header.")
	f.BoolVar(&c.Server.LogSourceIPsFull, "feed.log-source-ips-full", false, "Log all source IPs instead of the first match.")

	f.BoolVar(&c.Enable, "feed.enable", false, "Whether to run the event feed.")
	f.IntVar(&c.StreamsPerApp, "feed.streams-per-app", 3, "Streams an app may have open at once, in each environment. 0 is no limit.")
	f.IntVar(&c.MaxStreams, "feed.max-streams", 1000, "Streams this process serves in all. 0 is no limit.")
	f.IntVar(&c.BackstopRate, "feed.backstop-rate", 120, "Unknown tokens/minute from one address. 0 disables.")
	f.BoolVar(&c.Webhooks.Enable, "feed.webhooks-enable", false, "Whether to send events to the webhooks that teams set up in the developer portal.")
	f.IntVar(&c.SharedAppRate, "feed.shared-app-rate", 600, "In-process requests/minute of all registered apps together, apart from those an administrator has set a limit for. 0 disables.")
}

func (c *Config) Validate() error {
	for _, v := range []struct {
		name  string
		value int
	}{
		{"streams_per_app", c.StreamsPerApp}, {"max_streams", c.MaxStreams},
		{"backstop_rate", c.BackstopRate}, {"shared_app_rate", c.SharedAppRate},
	} {
		if v.value < 0 {
			return fmt.Errorf("feed: %s must not be negative, got %d", v.name, v.value)
		}
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("feed: %w", err)
	}
	_, err := c.Webhooks.allowed()
	return err
}
