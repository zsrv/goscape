// modules/account/config.go
package account

import (
	"flag"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
	"github.com/zsrv/goscape/pkg/grpcauth"
	"github.com/zsrv/goscape/pkg/util/log"
)

// Account status values (portal_account.status).
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// Seeded portal_group names (migration 000003).
const (
	GroupManuallyApproved = "manually_approved"
	GroupAdmin            = "admin"
)

// knownProviders is the closed set of what can vouch for an account.
// gate.providers entries must come from it; see gate.go.
var knownProviders = []string{gateEmail, gateDiscord}

type Config struct {
	LogLevel          *log.Level `yaml:"log_level"` // optional per-module override; nil = inherit global
	Enable            bool       `yaml:"enable"`
	HTTPListenAddress string     `yaml:"http_listen_address"`
	HTTPListenPort    int        `yaml:"http_listen_port"`
	GRPCListenAddress string     `yaml:"grpc_listen_address"`
	GRPCListenPort    int        `yaml:"grpc_listen_port"`
	// PublicURL is the externally-reachable base URL of the portal, used
	// in email links and the OAuth redirect URI. No trailing slash.
	PublicURL      string `yaml:"public_url"`
	CharacterLimit int    `yaml:"character_limit"`
	// TrustedProxies lists the reverse proxies in front of the portal, as
	// CIDRs. Only a request whose peer address is in the list has its
	// X-Forwarded-For header read (see clientip.From). Empty = the peer
	// address is the client. YAML-only (list).
	TrustedProxies []string `yaml:"trusted_proxies"`
	// TwoFactor configures two-factor login (TOTP) for the portal.
	TwoFactor TwoFactorConfig `yaml:"two_factor"`
	// AdminToken guards the admin gRPC surface (bearer token in
	// metadata). Empty disables every admin RPC. YAML-only (secret).
	AdminToken string `yaml:"admin_token"`
	// StaffToken guards StaffService (staff_service.go), which staff software uses to
	// look players up and to act on them. It can do less than AdminToken: no
	// account can be taken over with it, and none of an administrator's
	// changed. Empty disables the service. YAML-only (secret).
	StaffToken string `yaml:"staff_token"`
	// InternalToken is the shared secret of the top-level internal_grpc
	// section (pkg/grpcauth), copied here by the app root. When set,
	// VerifyGameLogin asks its caller (the login server) for it. Empty =
	// VerifyGameLogin is open to any caller, as before the section existed.
	InternalToken string     `yaml:"-"`
	Gate          GateConfig `yaml:"gate"`
	// DisposableEmail corrects the list of throwaway-mail providers, whose
	// addresses do not vouch for an account. See disposable.go.
	DisposableEmail DisposableEmailConfig `yaml:"disposable_email"`
	// FriendsServerAddresses are the friends services ("host:port") this
	// module asks to log an account's characters out of the game when the
	// account is disabled or its password replaced. Empty: nobody is asked,
	// and a character already in the game stays until it leaves. See
	// gamesessions.go.
	FriendsServerAddresses []string `yaml:"friends_server_addresses"`
	// LoginThrottle limits how fast one account's password can be guessed,
	// on the website and in the game together; Network says what counts as
	// the same place when the limit tells the owner's networks from the
	// rest. See throttle.go.
	LoginThrottle LoginThrottleConfig `yaml:"login_throttle"`
	Network       NetworkConfig       `yaml:"network"`
	// GameLogin holds game logins from a network the account's owner has
	// not approved: the second factor of a game login. See gameaddress.go.
	GameLogin GameLoginConfig `yaml:"game_login"`
	// Retention says how long records without an end of their own are kept.
	Retention RetentionConfig `yaml:"retention"`
	// Deletion says whether owners can delete their account. See deletion.go.
	Deletion DeletionConfig `yaml:"deletion"`
	// Rename says whether owners, too, can rename their characters. See
	// rename.go.
	Rename RenameConfig `yaml:"rename"`
	// Website names the game website that shares the portal's login. See
	// site.go.
	Website WebsiteConfig `yaml:"website"`
	// OIDC names the software that logs people in with their portal account
	// through OpenID Connect. See oidc.go.
	OIDC      OIDCConfig      `yaml:"oidc"`
	Argon2    Argon2Config    `yaml:"argon2"`
	Session   SessionConfig   `yaml:"session"`
	SMTP      SMTPConfig      `yaml:"smtp"`
	Providers ProvidersConfig `yaml:"providers"`
}

// GateConfig controls the character-creation gate. An account may create
// characters iff it is active, email-verified, under the character
// limit, AND (member of manually_approved OR one of the providers listed
// here vouches for it). Empty = manual approval only. See gate.go.
type GateConfig struct {
	Providers []string `yaml:"providers"` // YAML-only (list)
}

// RetentionConfig says how long the records are kept that nothing else ends.
// 0 keeps them for good. See housekeeping.go.
type RetentionConfig struct {
	// AuditLog is how long a row of the audit log is kept. The login
	// service's rows (bans and mutes given in the game) are in the same log.
	AuditLog time.Duration `yaml:"audit_log"`
	// KnownNetworks is how long a network an account has logged in from is
	// remembered after the last login from it.
	KnownNetworks time.Duration `yaml:"known_networks"`
}

// minRetention is the shortest time records can be kept: anything below it
// is a slip of the unit, and what it deletes does not come back.
const minRetention = 24 * time.Hour

func (c RetentionConfig) validate() error {
	for _, r := range []struct {
		name string
		d    time.Duration
	}{{"audit_log", c.AuditLog}, {"known_networks", c.KnownNetworks}} {
		if r.d != 0 && r.d < minRetention {
			return fmt.Errorf("account: retention.%s must be 0 (keep for good) or at least %v, got %v", r.name, minRetention, r.d)
		}
	}
	return nil
}

// Argon2Config parameterizes argon2id password hashing (RFC 9106).
type Argon2Config struct {
	MemoryKiB   int `yaml:"memory_kib"`
	Time        int `yaml:"time"`
	Parallelism int `yaml:"parallelism"`
	// MaxConcurrent is how many passwords are hashed at once, each of which
	// takes MemoryKiB. More wait a little, and are turned away after that.
	MaxConcurrent int `yaml:"max_concurrent"`
}

// SessionConfig bounds portal cookie sessions: a session expires
// IdleTTL after last use, and unconditionally AbsoluteTTL after login.
// TwoFactorConfig configures two-factor login. Any account can turn it
// on for itself; nothing here is needed for that. What is required here is
// an authenticator app: codes by mail (mailstep.go) do not count.
type TwoFactorConfig struct {
	// AdminRequired closes the portal's admin pages to an admin account
	// that has not turned two-factor login on.
	AdminRequired bool `yaml:"admin_required"`
	// StaffRequired refuses a game login of a character that has a staff
	// level while its account has no two-factor login. The account's other
	// characters are not affected.
	StaffRequired bool `yaml:"staff_required"`
	// EncryptionKey, when set, encrypts authenticator secrets at rest
	// (AES-256-GCM): 32 random bytes, base64. Secrets stored before it
	// was set stay readable; once secrets are stored with it, it must
	// stay. YAML-only (secret).
	EncryptionKey string `yaml:"encryption_key"`
}

type SessionConfig struct {
	IdleTTL     time.Duration `yaml:"idle_ttl"`
	AbsoluteTTL time.Duration `yaml:"absolute_ttl"`
	// CookieDomain, when set, is the Domain of the session cookie: the
	// portal's own host or a parent of it. With a parent ("example.com" for
	// a portal at account.example.com) the browser sends the cookie to the
	// sibling hosts too, which is how the game website's server learns who
	// is logged in. Empty: the cookie goes to the portal's host alone. See
	// site.go.
	CookieDomain string `yaml:"cookie_domain"`
}

// SMTPConfig configures the mailer.
type SMTPConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	// From is who the portal's mail is from: an address, or Name <address>.
	From string `yaml:"from"`
	// TLS is how the connection is encrypted: SMTPTLSAuto, SMTPTLSStart or
	// SMTPTLSImplicit.
	TLS      string `yaml:"tls"`
	Username string `yaml:"username"` // YAML-only (secret)
	Password string `yaml:"password"` // YAML-only (secret)
}

type ProvidersConfig struct {
	Discord DiscordConfig `yaml:"discord"`
}

// DiscordConfig holds the OAuth2 app credentials. The URL overrides
// exist for tests (point at an httptest server); empty means the
// official Discord endpoints (see oauth.go).
type DiscordConfig struct {
	ClientID     string `yaml:"client_id"`     // YAML-only (secret-adjacent)
	ClientSecret string `yaml:"client_secret"` // YAML-only (secret)
	AuthURL      string `yaml:"auth_url,omitempty"`
	TokenURL     string `yaml:"token_url,omitempty"`
	APIBase      string `yaml:"api_base,omitempty"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.BoolVar(&c.Enable, "account.enable", false, "Whether to run the account module.")
	f.StringVar(&c.HTTPListenAddress, "account.http-listen-address", "127.0.0.1", "Portal HTTP listen address.")
	f.IntVar(&c.HTTPListenPort, "account.http-listen-port", 8081, "Portal HTTP listen port.")
	f.StringVar(&c.GRPCListenAddress, "account.grpc-listen-address", "127.0.0.1", "AccountService gRPC listen address.")
	f.IntVar(&c.GRPCListenPort, "account.grpc-listen-port", 2006, "AccountService gRPC listen port. Must not collide with friends.grpc_listen_port (2005).")
	f.StringVar(&c.PublicURL, "account.public-url", "", "Externally reachable portal base URL (email links, OAuth redirect). No trailing slash.")
	f.IntVar(&c.CharacterLimit, "account.character-limit", 5, "Maximum characters per portal account.")
	f.IntVar(&c.Argon2.MemoryKiB, "account.argon2-memory-kib", 65536, "argon2id memory cost in KiB.")
	f.IntVar(&c.Argon2.Time, "account.argon2-time", 2, "argon2id time cost (passes).")
	f.IntVar(&c.Argon2.Parallelism, "account.argon2-parallelism", 1, "argon2id parallelism (lanes).")
	f.IntVar(&c.Argon2.MaxConcurrent, "account.argon2-max-concurrent", 4, "Passwords hashed at once, each of which takes argon2-memory-kib.")
	f.BoolVar(&c.TwoFactor.AdminRequired, "account.two-factor-admin-required", false, "Close the portal's admin pages to an admin account without two-factor login with an authenticator app.")
	f.BoolVar(&c.TwoFactor.StaffRequired, "account.two-factor-staff-required", true, "Refuse a game login of a character with a staff level while its account has no two-factor login with an authenticator app.")
	f.IntVar(&c.LoginThrottle.Threshold, "account.login-throttle-threshold", 5, "Wrong passwords in a row for one account, on the website and in the game together, after which further attempts must wait. 0 turns the limit off.")
	f.DurationVar(&c.LoginThrottle.BaseDelay, "account.login-throttle-base-delay", 30*time.Second, "The wait after the threshold is reached; it doubles with each further wrong password.")
	f.DurationVar(&c.LoginThrottle.MaxDelay, "account.login-throttle-max-delay", 15*time.Minute, "The longest wait between password attempts.")
	f.DurationVar(&c.LoginThrottle.ResetAfter, "account.login-throttle-reset-after", 24*time.Hour, "A run of wrong passwords is forgotten after this long without an attempt.")
	f.IntVar(&c.Network.IPv4Prefix, "account.network-ipv4-prefix", 24, "Prefix length that makes two IPv4 addresses the same network for an account's known networks.")
	f.IntVar(&c.Network.IPv6Prefix, "account.network-ipv6-prefix", 64, "Prefix length that makes two IPv6 addresses the same network for an account's known networks.")
	f.DurationVar(&c.Session.IdleTTL, "account.session-idle-ttl", 168*time.Hour, "Portal session idle expiry.")
	f.DurationVar(&c.Session.AbsoluteTTL, "account.session-absolute-ttl", 720*time.Hour, "Portal session absolute expiry.")
	f.StringVar(&c.GameLogin.ConfirmNewAddress, "account.game-login-confirm-new-address", ConfirmTwoFactor, "Whose game logins from a network the account has not approved are refused until its owner approves them: \"off\" (nobody's), \"two_factor\" (accounts with two-factor login; approved on the website) or \"all\" (every account; those without two-factor login approve by a mailed link, which needs smtp.host).")
	f.DurationVar(&c.GameLogin.TrustTTL, "account.game-login-trust-ttl", 90*24*time.Hour, "How long an approved network stays approved without a game login from it. 0: it does not lapse.")
	f.DurationVar(&c.GameLogin.ApprovalTTL, "account.game-login-approval-ttl", time.Hour, "How long a refused game login can be approved for.")
	f.DurationVar(&c.Retention.AuditLog, "account.retention-audit-log", 365*24*time.Hour, "How long a row of the audit log is kept. 0: for good.")
	f.DurationVar(&c.Retention.KnownNetworks, "account.retention-known-networks", 180*24*time.Hour, "How long a network an account has logged in from is remembered after the last login from it. 0: for good.")
	f.DurationVar(&c.Deletion.Wait, "account.deletion-wait", 30*24*time.Hour, "How long after its owner asked for it an account is deleted; until then the owner can take it back. 0: accounts cannot be deleted.")
	f.BoolVar(&c.Rename.ByOwner, "account.rename-by-owner", false, "Let owners rename their characters. Administrators always can.")
	f.DurationVar(&c.Rename.Every, "account.rename-every", 28*24*time.Hour, "How long after a character was renamed its owner can rename it again, where owners can.")
	f.DurationVar(&c.Rename.Hold, "account.rename-hold", 90*24*time.Hour, "How long nobody else can have the name that a renamed character had.")
	f.StringVar(&c.SMTP.Host, "account.smtp-host", "", "SMTP relay host for verification/reset email. Empty disables outbound mail.")
	f.IntVar(&c.SMTP.Port, "account.smtp-port", 587, "SMTP relay port.")
	f.StringVar(&c.SMTP.From, "account.smtp-from", "", "Who portal email is from: an address, or Name <address>. Needed with smtp-host.")
	f.StringVar(&c.SMTP.TLS, "account.smtp-tls", SMTPTLSAuto, "How the connection to the SMTP relay is encrypted: \"auto\" (TLS from the start on port 465, STARTTLS elsewhere when it is offered), \"starttls\" (always) or \"implicit\" (TLS from the start).")

	f.StringVar(&c.Session.CookieDomain, "account.session-cookie-domain", "", "Domain of the portal's session cookie: its own host or a parent of it. A parent domain lets the game website's server on a sibling host see the session. Empty: the portal's host alone.")
	// YAML-only (no flags): website.origins, trusted_proxies, two_factor.encryption_key, admin_token, staff_token, gate.providers, disposable_email, oidc, smtp
	// credentials, providers.discord.* — lists and secrets follow the
	// ondemand.pub_pem precedent.
	c.Gate.Providers = []string{gateEmail, gateDiscord}
}

// Validate enforces runtime invariants; errors self-prefix "account: "
// (consumed unwrapped by cmd/goscape/app Config.Validate). Disabled
// module short-circuits.
func (c *Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.HTTPListenPort < 1 || c.HTTPListenPort > 65535 {
		return fmt.Errorf("account: http_listen_port must be in [1, 65535], got %d", c.HTTPListenPort)
	}
	if c.GRPCListenPort < 1 || c.GRPCListenPort > 65535 {
		return fmt.Errorf("account: grpc_listen_port must be in [1, 65535], got %d", c.GRPCListenPort)
	}
	if c.PublicURL == "" {
		return fmt.Errorf("account: public_url must be non-empty when account.enable=true")
	}
	if strings.HasSuffix(c.PublicURL, "/") {
		return fmt.Errorf("account: public_url must not end with a trailing slash, got %q", c.PublicURL)
	}
	if c.CharacterLimit < 1 {
		return fmt.Errorf("account: character_limit must be >= 1, got %d", c.CharacterLimit)
	}
	if c.Argon2.MemoryKiB < 8*1024 {
		return fmt.Errorf("account: argon2.memory_kib must be >= 8192, got %d", c.Argon2.MemoryKiB)
	}
	if c.Argon2.Time < 1 {
		return fmt.Errorf("account: argon2.time must be >= 1, got %d", c.Argon2.Time)
	}
	if c.Argon2.Parallelism < 1 || c.Argon2.Parallelism > 255 {
		return fmt.Errorf("account: argon2.parallelism must be in [1, 255], got %d", c.Argon2.Parallelism)
	}
	if c.Argon2.MaxConcurrent < 1 {
		return fmt.Errorf("account: argon2.max_concurrent must be >= 1, got %d", c.Argon2.MaxConcurrent)
	}
	if c.Session.IdleTTL <= 0 || c.Session.AbsoluteTTL <= 0 {
		return fmt.Errorf("account: session TTLs must be > 0, got idle=%v absolute=%v", c.Session.IdleTTL, c.Session.AbsoluteTTL)
	}
	if c.Session.IdleTTL > c.Session.AbsoluteTTL {
		return fmt.Errorf("account: session idle_ttl (%v) must be <= absolute_ttl (%v)", c.Session.IdleTTL, c.Session.AbsoluteTTL)
	}
	if err := c.SMTP.validate(); err != nil {
		return err
	}
	if _, err := clientip.ParseTrustedProxies(c.TrustedProxies); err != nil {
		return fmt.Errorf("account: %w", err)
	}
	if err := validateFriendsAddresses(c.FriendsServerAddresses); err != nil {
		return err
	}
	if err := c.validateStaffToken(); err != nil {
		return err
	}
	if err := c.LoginThrottle.validate(); err != nil {
		return err
	}
	if err := c.Network.validate(); err != nil {
		return err
	}
	if err := c.GameLogin.validate(c.SMTP.Host); err != nil {
		return err
	}
	if err := c.Retention.validate(); err != nil {
		return err
	}
	if err := c.Deletion.validate(); err != nil {
		return err
	}
	if err := c.Rename.validate(); err != nil {
		return err
	}
	if err := c.validateSharedLogin(); err != nil {
		return err
	}
	if err := c.validateOIDC(); err != nil {
		return err
	}
	if err := c.DisposableEmail.validate(); err != nil {
		return err
	}
	if _, err := newSecretBox(c.TwoFactor.EncryptionKey); err != nil {
		return err
	}
	for _, p := range c.Gate.Providers {
		if !slices.Contains(knownProviders, p) {
			return fmt.Errorf("account: gate.providers entry %q is not a known provider %v", p, knownProviders)
		}
	}
	return nil
}

// validateStaffToken holds the token to the length of internal_grpc's, and
// apart from the other two: whoever has it must not have theirs with it.
func (c *Config) validateStaffToken() error {
	switch {
	case c.StaffToken == "":
		return nil
	case len(c.StaffToken) < grpcauth.MinTokenLength:
		return fmt.Errorf("account: staff_token must be at least %d characters, got %d (generate one with: openssl rand -hex 32)", grpcauth.MinTokenLength, len(c.StaffToken))
	case strings.ContainsFunc(c.StaffToken, func(r rune) bool { return r <= ' ' || r > '~' }):
		return fmt.Errorf("account: staff_token may only contain printable ASCII characters without spaces")
	case c.StaffToken == c.AdminToken:
		return fmt.Errorf("account: staff_token must not be the same as admin_token")
	case c.StaffToken == c.InternalToken:
		return fmt.Errorf("account: staff_token must not be the same as internal_grpc.token")
	}
	return nil
}
