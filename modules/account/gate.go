package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Who may create characters.
//
// Something has to stand between a script and an unlimited number of
// characters. account.gate.providers says what does, and any one of them is
// enough:
//
//   - email: the account's own verified address. One mailbox vouches for one
//     account, and a throwaway one for none.
//   - discord: a linked Discord account, each good for one account, ever.
//
// An admin's approval (the manually_approved group) always is.

// Providers of gate.providers.
const (
	gateEmail   = "email"
	gateDiscord = "discord"
)

func mailboxHash(email string) string { return HashToken("mailbox|" + mailboxOf(email)) }

// MailboxOwner returns the account the address's mailbox has vouched for, 0
// when it has not vouched for any.
func (s *Store) MailboxOwner(ctx context.Context, email string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT account_id FROM portal_mailbox WHERE mailbox_hash = ?`), mailboxHash(email)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("account: mailbox lookup: %w", err)
	}
	return id, nil
}

// ClaimMailbox has the address's mailbox vouch for the account, and reports
// false when it already vouches for another one.
func (s *Store) ClaimMailbox(ctx context.Context, accountID int64, email string, now time.Time) (bool, error) {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_mailbox (mailbox_hash, account_id, claimed_at) VALUES (?, ?, ?)
		 ON CONFLICT (mailbox_hash) DO NOTHING`), mailboxHash(email), accountID, now.UTC()); err != nil {
		return false, fmt.Errorf("account: claim mailbox: %w", err)
	}
	owner, err := s.MailboxOwner(ctx, email)
	return owner == accountID, err
}

// gateResult is whether an account may create characters.
type gateResult struct {
	Why      string // why not, for its owner to read; "" when it may
	ViaEmail bool   // its mailbox is what vouches for it, and has to be claimed
}

// creationGate asks whether the account may create characters, the limit on
// their number aside.
func (p *portal) creationGate(ctx context.Context, acct *PortalAccount) (gateResult, error) {
	if !acct.EmailVerified {
		return gateResult{Why: "verify your email address before creating characters"}, nil
	}
	ok, err := p.store.GateEligible(ctx, acct.ID, p.cfg.Gate.Providers)
	if err != nil || ok {
		return gateResult{}, err
	}
	why := "your account is not eligible to create characters yet"
	var ways []string
	if slices.Contains(p.cfg.Gate.Providers, gateEmail) {
		owner, err := p.store.MailboxOwner(ctx, acct.Email)
		if err != nil {
			return gateResult{}, err
		}
		switch {
		case p.cfg.DisposableEmail.disposable(acct.Email):
			why = "your email address is at a provider of throwaway mailboxes, which is not enough to create characters"
			ways = append(ways, "change it under Settings")
		case owner != 0 && owner != acct.ID:
			why = "your mailbox already belongs to another account here, and it can vouch for only one"
			ways = append(ways, "create the character on that account")
		default:
			return gateResult{ViaEmail: true}, nil
		}
	}
	if slices.Contains(p.cfg.Gate.Providers, gateDiscord) && p.disc.configured() {
		ways = append(ways, "link a Discord account")
	}
	ways = append(ways, "ask an admin for approval")
	return gateResult{Why: why + ": " + strings.Join(ways, ", or ")}, nil
}
