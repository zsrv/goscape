package hiscore

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/dskit/server"
)

// Config is the hiscore module's configuration. The embedded
// server.Config supplies the listener, timeouts and request logging. Its
// source-IP settings (log_source_ips_*) are for the request log alone: they
// believe whatever headers a caller sends. TrustedProxies is what decides
// whose request it is.
type Config struct {
	Server server.Config `yaml:",inline"`
	Enable bool          `yaml:"enable"`

	// Profile is the default profile queried when a request does not
	// specify one. Boards are per-profile, matching the write path.
	Profile string `yaml:"profile"`

	// CacheMaxAge drives Cache-Control: public, max-age=N. Responses are
	// also ETag'd; this is what makes an edge cache (Kong proxy-cache)
	// effective and is the largest single lever on database load.
	CacheMaxAge time.Duration `yaml:"cache_max_age"`

	DefaultLimit int `yaml:"default_limit"`
	MaxLimit     int `yaml:"max_limit"`

	// LeaderboardMaxRank bounds offset paging (offset+limit must not
	// exceed it). This is a product boundary — the depth of board the
	// hiscores display — not a safety valve; cursor paging is the
	// mechanism for cheap deep reads.
	LeaderboardMaxRank int `yaml:"leaderboard_max_rank"`

	// TrustGatewayHeaders enables reading Kong's X-Consumer-* headers
	// for logging. Default false: nothing is ever authorized by them, so
	// this only controls whether an unverified header can reach a log
	// line. Enable it where a gateway actually fronts the module.
	TrustGatewayHeaders bool `yaml:"trust_gateway_headers"`

	// BackstopRate is a coarse in-process request ceiling per minute for
	// each caller without a token, by address. Software registered in the
	// developer portal has a limit of its own instead. 0 disables it.
	BackstopRate int `yaml:"backstop_rate"`

	// TrustedProxies names the reverse proxies whose X-Forwarded-For header
	// is believed, as CIDRs, as account.trusted_proxies does. BackstopRate
	// goes by the address found this way.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// CORSOrigins are the sites whose scripts may read the replies in a
	// browser, such as https://example.com; "*" is all of them. Without any,
	// browsers keep the replies from every other site's scripts.
	CORSOrigins []string `yaml:"cors_origins"`

	// SharedAppRate is how many requests a minute all registered software
	// may make together, apart from the apps an administrator has set a
	// limit for. It bounds what automatic approval can add up to. 0
	// disables it.
	SharedAppRate int `yaml:"shared_app_rate"`

	// Meter is where requests are counted (apiaccess.Metrics): the meter of the
	// telemetry module, or nil, the default, for not at all. The app root
	// sets it.
	Meter metric.Meter `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	// server.Config has no flag-registration method of its own — each
	// module registers the server fields it uses under its own prefix.
	// modules/ondemand/config.go is the reference implementation.
	f.StringVar(&c.Server.HTTPListenAddress, "hiscore.http-listen-address", "127.0.0.1", "Hiscore API listen address.")
	f.StringVar(&c.Server.HTTPListenNetwork, "hiscore.http-listen-network", server.DefaultNetwork, "Hiscore API listen network.")
	f.IntVar(&c.Server.HTTPListenPort, "hiscore.http-listen-port", 8082, "Hiscore API listen port.")
	f.DurationVar(&c.Server.ServerGracefulShutdownTimeout, "hiscore.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns.")
	f.DurationVar(&c.Server.HTTPServerReadTimeout, "hiscore.http-read-timeout", 30*time.Second, "Read timeout for the hiscore HTTP server.")
	f.DurationVar(&c.Server.HTTPServerWriteTimeout, "hiscore.http-write-timeout", 30*time.Second, "Write timeout for the hiscore HTTP server.")
	f.DurationVar(&c.Server.HTTPServerIdleTimeout, "hiscore.http-idle-timeout", 120*time.Second, "Idle timeout for the hiscore HTTP server.")

	// For the request log only. Both blank selects dskit's built-in
	// Forwarded / X-Real-IP / X-Forwarded-For chain — deliberately unlike
	// ondemand, which defaults to cf-connecting-ip for its
	// Cloudflare-fronted deployment.
	f.BoolVar(&c.Server.LogSourceIPs, "hiscore.log-source-ips-enabled", true, "Log source IPs on hiscore API requests.")
	f.StringVar(&c.Server.LogSourceIPsHeader, "hiscore.log-source-ips-header", "", "Header holding the source IP for the request log. Blank uses the built-in Forwarded/X-Real-IP/X-Forwarded-For chain.")
	f.StringVar(&c.Server.LogSourceIPsRegex, "hiscore.log-source-ips-regex", "", "Regex for extracting the source IP from the configured header. Must be set together with the header.")
	f.BoolVar(&c.Server.LogSourceIPsFull, "hiscore.log-source-ips-full", false, "Log all source IPs instead of the first match.")

	f.BoolVar(&c.Enable, "hiscore.enable", false, "Whether to run the hiscore API module.")
	f.StringVar(&c.Profile, "hiscore.profile", "main", "Default profile queried by the hiscore API.")
	f.DurationVar(&c.CacheMaxAge, "hiscore.cache-max-age", 60*time.Second, "Cache-Control max-age on hiscore API responses.")
	f.IntVar(&c.DefaultLimit, "hiscore.default-limit", 25, "Default leaderboard page size.")
	f.IntVar(&c.MaxLimit, "hiscore.max-limit", 100, "Maximum leaderboard page size.")
	f.IntVar(&c.LeaderboardMaxRank, "hiscore.leaderboard-max-rank", 500000, "Deepest rank reachable by offset paging.")
	f.BoolVar(&c.TrustGatewayHeaders, "hiscore.trust-gateway-headers", false, "Read gateway-supplied X-Consumer-* headers for logging.")
	f.IntVar(&c.BackstopRate, "hiscore.backstop-rate", 120, "In-process requests/minute per caller without a token. 0 disables.")
	f.IntVar(&c.SharedAppRate, "hiscore.shared-app-rate", 6000, "In-process requests/minute of all registered apps together, apart from those an administrator has set a limit for. 0 disables.")
}

func (c *Config) Validate() error {
	if c.Profile == "" {
		return errors.New("hiscore: profile must not be empty")
	}
	if c.MaxLimit < 1 {
		return fmt.Errorf("hiscore: max_limit must be >= 1, got %d", c.MaxLimit)
	}
	if c.DefaultLimit < 1 || c.DefaultLimit > c.MaxLimit {
		return fmt.Errorf("hiscore: default_limit must be in [1, max_limit=%d], got %d", c.MaxLimit, c.DefaultLimit)
	}
	if c.LeaderboardMaxRank < 1 {
		return fmt.Errorf("hiscore: leaderboard_max_rank must be >= 1, got %d", c.LeaderboardMaxRank)
	}
	if c.MaxLimit > c.LeaderboardMaxRank {
		return fmt.Errorf("hiscore: max_limit (%d) must not exceed leaderboard_max_rank (%d), "+
			"or offset+limit > leaderboard_max_rank would reject every offset request "+
			"including offset=0", c.MaxLimit, c.LeaderboardMaxRank)
	}
	if c.CacheMaxAge < 0 {
		return fmt.Errorf("hiscore: cache_max_age must not be negative, got %v", c.CacheMaxAge)
	}
	if c.BackstopRate < 0 {
		return fmt.Errorf("hiscore: backstop_rate must not be negative, got %d", c.BackstopRate)
	}
	if c.SharedAppRate < 0 {
		return fmt.Errorf("hiscore: shared_app_rate must not be negative, got %d", c.SharedAppRate)
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("hiscore: %w", err)
	}
	for _, o := range c.CORSOrigins {
		if o != anyOrigin && !isOrigin(o) {
			return fmt.Errorf(`hiscore: cors_origins entry %q is neither "*" nor an origin as browsers send it, such as https://example.com`, o)
		}
	}
	return nil
}
