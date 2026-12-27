package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
)

// LoginThrottleConfig bounds how fast one account's password can be
// guessed, on the website and in the game together.
//
// The counter is per account, and it counts attempts in a row that did not
// end in the right password. From Threshold on, each wrong one is followed
// by a wait in which attempts are refused without being checked: BaseDelay
// after the Threshold-th, doubling with each further one, never more than
// MaxDelay. A right password clears the counter; so does ResetAfter without
// an attempt.
//
// Attempts from a network the account has logged in from before are counted
// apart from everyone else's (see portal_known_network), so guessing from
// elsewhere cannot keep the owner out at home.
type LoginThrottleConfig struct {
	// Threshold is the number of wrong passwords in a row after which
	// waits begin. 0 turns the limit off.
	Threshold  int           `yaml:"threshold"`
	BaseDelay  time.Duration `yaml:"base_delay"`
	MaxDelay   time.Duration `yaml:"max_delay"`
	ResetAfter time.Duration `yaml:"reset_after"`
}

// NetworkConfig says how much of an address counts as "the same place".
// An account's known networks are stored as prefixes of these lengths.
type NetworkConfig struct {
	IPv4Prefix int `yaml:"ipv4_prefix"`
	IPv6Prefix int `yaml:"ipv6_prefix"`
}

func (c LoginThrottleConfig) enabled() bool { return c.Threshold > 0 }

// delay is the wait after the failures-th wrong password in a row.
func (c LoginThrottleConfig) delay(failures int) time.Duration {
	if !c.enabled() || failures < c.Threshold {
		return 0
	}
	d := c.BaseDelay
	for range failures - c.Threshold {
		d *= 2
		if d >= c.MaxDelay || d <= 0 {
			return c.MaxDelay
		}
	}
	return min(d, c.MaxDelay)
}

func (c LoginThrottleConfig) validate() error {
	if c.Threshold < 0 {
		return fmt.Errorf("account: login_throttle.threshold must be >= 0, got %d", c.Threshold)
	}
	if !c.enabled() {
		return nil
	}
	if c.BaseDelay <= 0 || c.MaxDelay <= 0 || c.ResetAfter <= 0 {
		return fmt.Errorf("account: login_throttle delays must be > 0, got base_delay=%v max_delay=%v reset_after=%v",
			c.BaseDelay, c.MaxDelay, c.ResetAfter)
	}
	if c.BaseDelay > c.MaxDelay {
		return fmt.Errorf("account: login_throttle.base_delay (%v) must be <= max_delay (%v)", c.BaseDelay, c.MaxDelay)
	}
	if c.ResetAfter < c.MaxDelay {
		return fmt.Errorf("account: login_throttle.reset_after (%v) must be >= max_delay (%v)", c.ResetAfter, c.MaxDelay)
	}
	return nil
}

func (c NetworkConfig) validate() error {
	if c.IPv4Prefix < 8 || c.IPv4Prefix > 32 {
		return fmt.Errorf("account: network.ipv4_prefix must be in [8, 32], got %d", c.IPv4Prefix)
	}
	if c.IPv6Prefix < 16 || c.IPv6Prefix > 128 {
		return fmt.Errorf("account: network.ipv6_prefix must be in [16, 128], got %d", c.IPv6Prefix)
	}
	return nil
}

// networkOf turns a caller's address ("203.0.113.9", "203.0.113.9:4312",
// "[2001:db8::1]:4312") into the key of the network it is in, such as
// "203.0.113.0/24". "" means the address could not be read: such a caller
// is treated as coming from a network nobody has logged in from.
func (c NetworkConfig) networkOf(remoteAddr string) string {
	s := strings.TrimSpace(remoteAddr)
	if s == "" {
		return ""
	}
	addr, ok := clientip.Normalize(s)
	if !ok {
		ap, err := netip.ParseAddrPort(s)
		if err != nil {
			return ""
		}
		addr = ap.Addr().Unmap().WithZone("")
	}
	bits := c.IPv6Prefix
	if addr.Is4() {
		bits = c.IPv4Prefix
	}
	p, err := addr.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// errLoginThrottled is loginGuard.begin's refusal: the account is in a wait
// and the password was not looked at.
var errLoginThrottled = errors.New("account: too many wrong passwords; attempts are being held back")

// Where a password attempt came from, for the audit row and the notice.
const (
	viaWeb  = "web"
	viaGame = "game"
)

// unknownNetworksScope is the portal_login_throttle scope shared by every
// network the account has not logged in from.
const unknownNetworksScope = ""

// loginGuard is the one gate every check of an account's password goes
// through: the website's login form and the game's VerifyGameLogin.
type loginGuard struct {
	cfg   Config
	store *Store
	log   *slog.Logger
	now   func() time.Time
	// onLock, when set, is told the first time a run of wrong passwords
	// reaches the threshold: the portal mails the owner from it.
	onLock func(accountID int64, via string)
	// onNewPlace, when set, is told of a completed login from a network the
	// account has not logged in from before: the portal mails the owner.
	onNewPlace func(accountID int64, via, remoteAddr string)
}

func newLoginGuard(cfg Config, store *Store, log *slog.Logger) *loginGuard {
	return &loginGuard{cfg: cfg, store: store, log: log, now: time.Now}
}

// loginAttempt is one password attempt the guard let through. Exactly one
// of failed and passed must follow.
type loginAttempt struct {
	g         *loginGuard
	accountID int64
	scope     string
	via       string
	failures  int // this attempt's place in the run, counted before the check
}

// begin asks whether the account's password may be checked now, for a
// caller at remoteAddr. It returns errLoginThrottled when it may not. The
// attempt is counted here, before the check, and in the same statement that
// sets the wait when the count reaches the threshold: requests sent side by
// side cannot all slip in ahead of the wait.
func (g *loginGuard) begin(ctx context.Context, accountID int64, remoteAddr, via string) (*loginAttempt, error) {
	a := &loginAttempt{g: g, accountID: accountID, via: via}
	if !g.cfg.LoginThrottle.enabled() {
		return a, nil
	}
	if network := g.cfg.Network.networkOf(remoteAddr); network != "" {
		known, err := g.store.KnownNetwork(ctx, accountID, network)
		if err != nil {
			return nil, err
		}
		if known {
			a.scope = network
		}
	}
	failures, ok, err := g.store.ReserveLoginAttempt(ctx, accountID, a.scope, g.cfg.LoginThrottle, g.now().UTC())
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errLoginThrottled
	}
	a.failures = failures
	return a, nil
}

// failed records that the password was wrong: from the threshold on, the
// wait grows to its full length for this point in the run.
func (a *loginAttempt) failed(ctx context.Context) {
	t := a.g.cfg.LoginThrottle
	if !t.enabled() || a.failures < t.Threshold {
		return
	}
	now := a.g.now().UTC()
	if err := a.g.store.ExtendLoginLock(ctx, a.accountID, a.scope, now.Add(t.delay(a.failures))); err != nil {
		a.g.log.Warn("login wait not extended", slog.Int64("account", a.accountID), slog.Any("err", err))
	}
	if a.failures != t.Threshold {
		return
	}
	// The run has just reached the threshold: say so once, in the audit
	// log and to the owner. Later failures of the same run are silent.
	where := "networks the account has not logged in from"
	if a.scope != unknownNetworksScope {
		where = "network " + a.scope
	}
	details := fmt.Sprintf("via=%s; %d wrong passwords in a row from %s", a.via, a.failures, where)
	if err := a.g.store.AppendAudit(ctx, 0, "login.throttled", accountTarget(a.accountID), details); err != nil {
		a.g.log.Warn("audit failed", slog.Any("err", err))
	}
	a.g.log.Warn("password attempts held back", slog.Int64("account", a.accountID), slog.String("via", a.via), slog.String("scope", a.scope))
	if a.g.onLock != nil {
		a.g.onLock(a.accountID, a.via)
	}
}

// passed records that the password was right: the run is over.
func (a *loginAttempt) passed(ctx context.Context) {
	if !a.g.cfg.LoginThrottle.enabled() {
		return
	}
	if err := a.g.store.ClearLoginThrottle(ctx, a.accountID, a.scope); err != nil {
		a.g.log.Warn("login counter not cleared", slog.Int64("account", a.accountID), slog.Any("err", err))
	}
}

// seen records a completed login from remoteAddr: its network is one the
// account has logged in from, and is counted apart from now on. via says where
// the login was; with "" the owner is not told of a new place.
func (g *loginGuard) seen(ctx context.Context, accountID int64, remoteAddr, via string) {
	network := g.cfg.Network.networkOf(remoteAddr)
	if network == "" {
		return
	}
	newPlace, err := g.store.TouchKnownNetwork(ctx, accountID, network, g.now().UTC())
	if err != nil {
		g.log.Warn("known network not recorded", slog.Int64("account", accountID), slog.Any("err", err))
	}
	if newPlace && via != "" && g.onNewPlace != nil {
		g.onNewPlace(accountID, via, remoteAddr)
	}
}

// ghostThrottle is the same limit for email addresses that have no account,
// kept in memory. Without it the website would answer "too many attempts"
// only for addresses that are registered, which tells a visitor which ones
// are. Every attempt on such an address is a wrong one, so it only counts.
type ghostThrottle struct {
	mu      sync.Mutex
	entries map[string]*ghostEntry
}

type ghostEntry struct {
	failures    int
	lastFailure time.Time
	lockedUntil time.Time
}

// ghostEvictionThreshold bounds the map: its keys are whatever a visitor
// types into the email field.
const ghostEvictionThreshold = 4096

func newGhostThrottle() *ghostThrottle {
	return &ghostThrottle{entries: make(map[string]*ghostEntry)}
}

// attempt counts one attempt on key and reports whether a real account in
// the same state would have had its password checked.
func (g *ghostThrottle) attempt(key string, t LoginThrottleConfig, now time.Time) bool {
	if !t.enabled() {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.entries) >= ghostEvictionThreshold {
		for k, e := range g.entries {
			if !now.Before(e.lockedUntil) && now.Sub(e.lastFailure) >= t.ResetAfter {
				delete(g.entries, k)
			}
		}
		if len(g.entries) >= ghostEvictionThreshold {
			// Still full of live entries: a flood of distinct
			// addresses. Forget them all sooner than grow without end.
			clear(g.entries)
		}
	}
	e := g.entries[key]
	if e == nil {
		e = &ghostEntry{}
		g.entries[key] = e
	}
	if now.Before(e.lockedUntil) {
		return false
	}
	if e.failures > 0 && now.Sub(e.lastFailure) >= t.ResetAfter {
		e.failures = 0
	}
	e.failures++
	e.lastFailure = now
	if d := t.delay(e.failures); d > 0 {
		e.lockedUntil = now.Add(d)
	}
	return true
}
