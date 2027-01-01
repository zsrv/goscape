package account

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Deleting an account.
//
// The owner asks for it under Settings, with the password (and the second
// factor where the account has one). Nothing happens for as long as
// account.deletion.wait says: the account can be used as before, every page
// it is likely to open says when the end is, one button there takes it back,
// and so does resetting the password, which is what the mail tells an owner
// to do who did not ask. Then the housekeeping of this module deletes the
// account; what stays is listed at Store.DeleteAccount.
//
// An admin can start and stop the same thing for an owner who cannot log in.

const (
	// deletionReminder is how long before the end the owner is reminded.
	deletionReminder = 3 * 24 * time.Hour
	// deletionKickFor is how long past its time an account waits for its
	// characters to leave the game. The mark that says a character is in the
	// game outlives a world that crashed, so the wait has to end.
	deletionKickFor = 24 * time.Hour
)

// DeletionConfig says whether owners can delete their account.
type DeletionConfig struct {
	// Wait is how long after the request the account is deleted. 0: owners
	// are not offered it, and nothing is deleted.
	Wait time.Duration `yaml:"wait"`
}

func (c DeletionConfig) validate() error {
	if c.Wait != 0 && c.Wait < 24*time.Hour {
		return fmt.Errorf("account: deletion.wait must be 0 (accounts cannot be deleted) or at least 24h, got %v", c.Wait)
	}
	return nil
}

// inWords is a time in days as a page says it, "" for none.
func inWords(n time.Duration) string {
	switch day := 24 * time.Hour; {
	case n == 0:
		return ""
	case n == day:
		return "one day"
	case n%day == 0:
		return fmt.Sprintf("%d days", n/day)
	default:
		return fmt.Sprintf("%d hours", n/time.Hour)
	}
}

// scheduleDeletion starts the wait and tells the owner. A deletion already
// under way keeps its date.
func (p *portal) scheduleDeletion(ctx context.Context, acct *PortalAccount) (time.Time, error) {
	if p.cfg.Deletion.Wait == 0 {
		return time.Time{}, fmt.Errorf("accounts cannot be deleted here (account.deletion.wait is 0)")
	}
	if due, err := p.store.DeletionDue(ctx, acct.ID); err != nil || !due.IsZero() {
		return due, err
	}
	now := p.now()
	// A reminder that would come on the heels of the first mail is left out.
	noReminder := p.cfg.Deletion.Wait < 2*deletionReminder
	if err := p.store.RequestDeletion(ctx, acct.ID, now, now.Add(p.cfg.Deletion.Wait), noReminder); err != nil {
		return time.Time{}, err
	}
	due, err := p.store.DeletionDue(ctx, acct.ID)
	if err != nil {
		return time.Time{}, err
	}
	email := acct.Email
	p.mailAsync(func(ctx context.Context) error {
		return p.mailer.Send(ctx, email, "Your goscape account will be deleted", "Somebody asked for your goscape account to be deleted.\r\n\r\n"+p.deletionMailBody(due))
	})
	return due, nil
}

// deletionMailBody is what the first mail and the reminder both say.
func (p *portal) deletionMailBody(due time.Time) string {
	return fmt.Sprintf("On %s the account is deleted with everything in it: its characters, their progress and their hiscores. That cannot be undone. Nobody can use the names of its characters again, you included.\r\n\r\n"+
		"Until then nothing changes. To keep the account, log in and take the request back:\r\n\r\n%s/settings/password\r\n\r\n"+
		"If it was not you who asked, somebody knows your password. Set a new one now, which also stops the deletion:\r\n\r\n%s/forgot-password\r\n",
		deletionDate(due), p.cfg.PublicURL, p.cfg.PublicURL)
}

func deletionDate(due time.Time) string { return due.UTC().Format("2 January 2006, 15:04 UTC") }

// cancelDeletion takes a request back and records it, and reports whether
// there was one. actor is 0 when nobody who is logged in did it.
func (p *portal) cancelDeletion(ctx context.Context, accountID, actor int64, details string) bool {
	stopped, err := p.store.CancelDeletion(ctx, accountID)
	if err != nil {
		p.log.Error("deletion not cancelled", slog.Int64("account", accountID), slog.Any("err", err))
		return false
	}
	if !stopped {
		return false
	}
	if err := p.store.AppendAudit(ctx, actor, "account.delete_cancel", accountTarget(accountID), details); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	return true
}

// deletionDue is DeletionDue for a page, which goes on without it.
func (p *portal) deletionDue(ctx context.Context, accountID int64) string {
	due, err := p.store.DeletionDue(ctx, accountID)
	if err != nil {
		p.log.Warn("deletion not read", slog.Any("err", err))
	}
	if due.IsZero() {
		return ""
	}
	return deletionDate(due)
}

func (p *portal) handleSettingsDelete(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Deletion.Wait == 0 {
		http.NotFound(w, r)
		return
	}
	acct := ctxAccount(r)
	if !p.ownerConfirms(w, r, func(msg string) { p.renderSettings(w, r, msg, "") }) {
		return
	}
	if _, err := p.scheduleDeletion(r.Context(), acct); err != nil {
		p.log.Error("deletion not recorded", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditSelf(r, acct, "account.delete_request")
	p.renderSettings(w, r, "", "")
}

// handleSettingsDeleteCancel asks for nothing but the session: keeping the
// account is the safe way to be wrong.
func (p *portal) handleSettingsDeleteCancel(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	p.cancelDeletion(r.Context(), acct.ID, acct.ID, "ip="+p.clientIP(r))
	if due, err := p.store.DeletionDue(r.Context(), acct.ID); err != nil || !due.IsZero() {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.renderSettings(w, r, "", "Your account will not be deleted.")
}

// runDeletions reminds the owners whose time is nearly up and deletes the
// accounts whose time is. Several account services on one database may all
// do it.
func (p *portal) runDeletions(ctx context.Context) {
	now := p.now()
	soon, err := p.store.ClaimDeletionReminders(ctx, now, now.Add(deletionReminder))
	if err != nil && ctx.Err() == nil {
		p.log.Warn("deletion reminders", slog.Any("err", err))
	}
	down := false
	for _, d := range soon {
		if !down {
			err := p.mailer.Send(ctx, d.Email, "Your goscape account is about to be deleted", p.deletionMailBody(d.Due))
			if err == nil {
				continue
			}
			p.log.Warn("deletion reminder not sent", slog.Int64("account", d.AccountID), slog.Any("err", err))
			if mailRefused(err) {
				continue
			}
			// The next one would wait for the mail server just as long.
			down = true
		}
		if err := p.store.UnclaimDeletionReminder(context.WithoutCancel(ctx), d.AccountID); err != nil {
			p.log.Warn("deletion reminder will not be tried again", slog.Int64("account", d.AccountID), slog.Any("err", err))
		}
	}
	due, err := p.store.DueDeletions(ctx, now)
	if err != nil && ctx.Err() == nil {
		p.log.Warn("accounts to delete not read", slog.Any("err", err))
	}
	for _, d := range due {
		if err := p.deleteAccount(ctx, d, now); err != nil && ctx.Err() == nil {
			p.log.Error("account not deleted", slog.Int64("account", d.AccountID), slog.Any("err", err))
		}
	}
}

// deleteAccount deletes one account, once its characters are out of the
// game: a world writes a character's save when it leaves.
func (p *portal) deleteAccount(ctx context.Context, d pendingDeletion, now time.Time) error {
	playing, err := p.store.LiveGameLogins(ctx, d.AccountID)
	if err != nil {
		return err
	}
	if len(playing) > 0 && now.Sub(d.Due) < deletionKickFor {
		// Nobody gets in any more; those inside are asked to leave. The
		// next round finds them gone.
		if err := p.store.SetAccountStatus(ctx, d.AccountID, StatusDisabled); err != nil {
			return err
		}
		if err := p.store.DeleteAccountSessions(ctx, d.AccountID); err != nil {
			return err
		}
		p.games.end(d.AccountID, "account deletion")
		return nil
	}
	deleted, err := p.store.DeleteAccount(ctx, d.AccountID, now)
	if err != nil || !deleted {
		return err
	}
	p.log.Info("account deleted", slog.Int64("account", d.AccountID))
	p.mailAsync(func(ctx context.Context) error {
		return p.mailer.Send(ctx, d.Email, "Your goscape account was deleted",
			"Your goscape account and its characters were deleted, as you asked. This is the last mail about it.\r\n")
	})
	return nil
}
