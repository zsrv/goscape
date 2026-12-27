package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/clientip"
)

// A second factor for game logins.
//
// Two-factor login covered the website only: the game client sends a
// character name and a password and has nowhere to type a code, so whoever
// had the password could play the characters. The second factor is moved to
// where it can be asked for. The owner approves the PLACE a game login
// comes from — on the website, behind the second factor — and the game then
// lets that network in on the password alone. A login from anywhere else is
// refused, and the owner is told.
//
// How a network becomes trusted depends on what the account has besides its
// password:
//
//   - With two-factor login by an app: by completing a website login from it (the
//     second factor is part of that), by turning two-factor login on from
//     it, or by approving the waiting request on the dashboard from
//     anywhere. Mail alone never approves: the mailbox is how the password
//     is reset, and an account with a second factor is one that decided the
//     mailbox and the password are not enough.
//   - With two-factor login by mail (mailstep.go): in all of these ways, and
//     by the mailed link as well. The mailbox is that account's second factor.
//   - Without it (mode "all" only): by the link mailed to the account's
//     address. The mailbox is the only other thing such an account has.
//     Nothing a password-only website session can do approves a network,
//     or the password would be approving itself.

// Values of GameLoginConfig.ConfirmNewAddress.
const (
	ConfirmOff       = "off"        // game logins are checked by password alone
	ConfirmTwoFactor = "two_factor" // accounts with two-factor login approve new networks
	ConfirmAll       = "all"        // every account does; those without two-factor login, by mail
)

// GameLoginConfig is the account.game_login section.
type GameLoginConfig struct {
	// ConfirmNewAddress says whose game logins from a network the account
	// has not approved are held for approval: nobody's ("off"), accounts
	// with two-factor login ("two_factor"), or everybody's ("all").
	ConfirmNewAddress string `yaml:"confirm_new_address"`
	// TrustTTL is how long an approved network stays approved without a
	// game login from it. 0: it does not lapse.
	TrustTTL time.Duration `yaml:"trust_ttl"`
	// ApprovalTTL is how long a refused login can be approved for; a login
	// after that opens a new request.
	ApprovalTTL time.Duration `yaml:"approval_ttl"`
}

func (c GameLoginConfig) validate(smtpHost string) error {
	switch c.ConfirmNewAddress {
	case ConfirmOff:
		return nil
	case ConfirmTwoFactor:
	case ConfirmAll:
		if smtpHost == "" {
			return errors.New("account: game_login.confirm_new_address \"all\" needs smtp.host: an account without two-factor login approves a game login by a mailed link, and without a mail relay nobody receives it")
		}
	default:
		return fmt.Errorf("account: game_login.confirm_new_address must be %q, %q or %q, got %q",
			ConfirmOff, ConfirmTwoFactor, ConfirmAll, c.ConfirmNewAddress)
	}
	if c.TrustTTL < 0 {
		return fmt.Errorf("account: game_login.trust_ttl must be >= 0, got %v", c.TrustTTL)
	}
	if c.ApprovalTTL <= 0 {
		return fmt.Errorf("account: game_login.approval_ttl must be > 0, got %v", c.ApprovalTTL)
	}
	return nil
}

// approvalNotice is what the owner is told when a game login waits.
type approvalNotice struct {
	AccountID int64
	Network   string
	Address   string
	Character string
	// OnWebsite says how it can be approved: only on the website, behind the
	// app's second factor (true), or by the mailed link (false).
	OnWebsite bool
}

// addressGate decides whether a game login whose password was right may
// go ahead from where it comes from.
type addressGate struct {
	cfg   Config
	store *Store
	log   *slog.Logger
	now   func() time.Time
	// notify, when set, is called when a login opens a new request: the
	// portal mails the owner from it.
	notify func(approvalNotice)
}

func newAddressGate(cfg Config, store *Store, log *slog.Logger) *addressGate {
	return &addressGate{cfg: cfg, store: store, log: log, now: time.Now}
}

// applies reports whether the account's game logins are held for approval,
// and which second factor the account has.
func (g *addressGate) applies(ctx context.Context, accountID int64) (held bool, step secondStep, err error) {
	mode := g.cfg.GameLogin.ConfirmNewAddress
	if mode == ConfirmOff || mode == "" {
		return false, stepNone, nil
	}
	step, err = g.store.SecondStep(ctx, accountID)
	if err != nil {
		return false, stepNone, err
	}
	return step != stepNone || mode == ConfirmAll, step, nil
}

// admit reports whether a game login as character, from remoteAddr, may go
// ahead, and whether that is because the owner approved the place. When it
// may not, the login is on record as waiting for the owner.
func (g *addressGate) admit(ctx context.Context, accountID int64, character, remoteAddr string) (admitted, approved bool, err error) {
	held, step, err := g.applies(ctx, accountID)
	if err != nil || !held {
		return err == nil, false, err
	}
	now := g.now().UTC()
	network := g.cfg.Network.networkOf(remoteAddr)
	if network == "" {
		// No readable address, no place to approve. Refusing is the only
		// safe answer; it is also a deployment fault worth hearing about,
		// since no login of such an account can succeed while it lasts.
		g.log.Warn("game login refused: the player's address did not reach the account service, so there is no network to check or approve (account.game_login.confirm_new_address)",
			slog.Int64("account", accountID), slog.String("remote_address", remoteAddr))
		return false, false, nil
	}
	trusted, err := g.store.UseTrustedNetwork(ctx, accountID, network, now, g.cfg.GameLogin.TrustTTL)
	if err != nil || trusted {
		return trusted, trusted, err
	}
	address := displayAddr(remoteAddr)
	created, err := g.store.RecordLoginApproval(ctx, accountID, network, address, character, now, g.cfg.GameLogin.ApprovalTTL)
	if err != nil {
		return false, false, err
	}
	if created {
		if err := g.store.AppendAudit(ctx, 0, "game_login.unconfirmed", accountTarget(accountID),
			fmt.Sprintf("character=%s; address=%s; network=%s", character, address, network)); err != nil {
			g.log.Warn("audit failed", slog.Any("err", err))
		}
	}
	// The owner is told once per request. An account that approves by mail
	// is told again for as long as no link has gone out (the mail was held
	// back by its limit): without the link such a request cannot be
	// approved at all.
	tell := created
	if !created && step != stepApp {
		mailed, err := g.store.LoginApprovalMailed(ctx, accountID, network)
		if err != nil {
			return false, false, err
		}
		tell = !mailed
	}
	if tell && g.notify != nil {
		g.notify(approvalNotice{AccountID: accountID, Network: network, Address: address, Character: character, OnWebsite: step == stepApp})
	}
	return false, false, nil
}

// trust makes the network of remoteAddr one the account may log in to the
// game from. It is a no-op when the address cannot be read.
func (g *addressGate) trust(ctx context.Context, accountID int64, remoteAddr, via string) {
	network := g.cfg.Network.networkOf(remoteAddr)
	if network == "" {
		return
	}
	if err := g.store.TrustNetwork(ctx, accountID, network, via, g.now().UTC()); err != nil {
		g.log.Warn("network not trusted", slog.Int64("account", accountID), slog.Any("err", err))
	}
}

// trustAfterSecondFactor is called where an account has just proved its
// second factor from remoteAddr on the website. For an account without
// two-factor login it does nothing: there the password would be approving
// itself.
func (g *addressGate) trustAfterSecondFactor(ctx context.Context, accountID int64, remoteAddr, via string) {
	held, step, err := g.applies(ctx, accountID)
	if err != nil {
		g.log.Warn("network not trusted", slog.Int64("account", accountID), slog.Any("err", err))
		return
	}
	if !held || step == stepNone {
		return
	}
	g.trust(ctx, accountID, remoteAddr, via)
}

// trustAfterMailbox is called where a visitor at remoteAddr has just proved
// to hold a link from the account's mailbox. That approves a network only
// for an account whose second factor is not an app; see the top of this file.
func (g *addressGate) trustAfterMailbox(ctx context.Context, accountID int64, remoteAddr, via string) {
	held, step, err := g.applies(ctx, accountID)
	if err != nil {
		g.log.Warn("network not trusted", slog.Int64("account", accountID), slog.Any("err", err))
		return
	}
	if !held || step == stepApp {
		return
	}
	g.trust(ctx, accountID, remoteAddr, via)
}

// displayAddr is the player's address without its port, for the owner to
// read: "203.0.113.9" from "203.0.113.9:4312".
func displayAddr(remoteAddr string) string {
	s := strings.TrimSpace(remoteAddr)
	if addr, ok := clientip.Normalize(s); ok {
		return addr.String()
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap().WithZone("").String()
	}
	return s
}
