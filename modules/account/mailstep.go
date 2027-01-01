package account

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"time"
)

// Two-factor login comes in two kinds. The stronger is an authenticator app
// (handlers_2fa.go). The other, here, is a code mailed to the account's
// address, for people who would otherwise have nothing but a password.
//
// What it is worth: it stops somebody who has the password and not the
// mailbox, which is what guessed and reused passwords are. It does nothing
// against somebody who reads the mailbox, because the mailbox also resets the
// password. So it does not count where a second factor is demanded: a staff
// character and an admin need the app (StaffWithoutTwoFactor, admin()). And
// where the rest of the module says "never the mailbox" of an account with
// two-factor login, it means one with the app: with this kind the mailbox is
// the second factor.

// secondStep is what an account's logins ask for after the password.
type secondStep int

const (
	stepNone secondStep = iota
	stepMail            // a mailed code
	stepApp             // a code from an authenticator app, or a recovery code
)

const (
	mailCodeTTL    = 10 * time.Minute
	mailCodeDigits = 6
	// Codes mailed on request: so many for one place, and so many in all.
	// Asking takes the password, and somebody who has it must not be able
	// to use up the owner's.
	mailCodeLimit       = 10
	mailCodeLimitAll    = 30
	mailCodeLimitWindow = time.Hour
)

// SecondStep returns what the account's logins ask for after the password.
func (s *Store) SecondStep(ctx context.Context, accountID int64) (secondStep, error) {
	tf, err := s.TwoFactor(ctx, accountID)
	switch {
	case err == nil && tf.Enabled:
		return stepApp, nil
	case err != nil && !errors.Is(err, ErrNotFound):
		return stepNone, err
	}
	var one int
	err = s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT 1 FROM portal_mail_step WHERE account_id = ?`), accountID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return stepNone, nil
	}
	if err != nil {
		return stepNone, fmt.Errorf("account: mail step: %w", err)
	}
	return stepMail, nil
}

// EnableMailStep has the account's logins ask for a mailed code, unless they
// ask for the app's already: ErrTwoFactorEnabled.
func (s *Store) EnableMailStep(ctx context.Context, accountID int64, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT COUNT(*) FROM portal_totp WHERE account_id = ? AND enabled = 1`), accountID).Scan(&n); err != nil {
			return fmt.Errorf("account: enable mail step: %w", err)
		}
		if n > 0 {
			return ErrTwoFactorEnabled
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_mail_step (account_id, enabled_at) VALUES (?, ?)
			 ON CONFLICT (account_id) DO NOTHING`), accountID, now.UTC()); err != nil {
			return fmt.Errorf("account: enable mail step: %w", err)
		}
		return nil
	})
}

func mailCodeHash(accountID int64, code string) string {
	return HashToken(fmt.Sprintf("mail code|%d|%s", accountID, code))
}

// PutMailCode makes code the one the account can use until expires.
func (s *Store) PutMailCode(ctx context.Context, accountID int64, code string, expires time.Time) error {
	if _, err := s.db.ExecContext(ctx, s.db.Rebind(
		`INSERT INTO portal_mail_code (account_id, code_hash, expires_at) VALUES (?, ?, ?)
		 ON CONFLICT (account_id) DO UPDATE SET code_hash = excluded.code_hash, expires_at = excluded.expires_at`),
		accountID, mailCodeHash(accountID, code), expires.UTC()); err != nil {
		return fmt.Errorf("account: store mail code: %w", err)
	}
	return nil
}

// ConsumeMailCode uses the code up and reports whether it was the right one.
func (s *Store) ConsumeMailCode(ctx context.Context, accountID int64, code string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, s.db.Rebind(
		`DELETE FROM portal_mail_code WHERE account_id = ? AND code_hash = ? AND expires_at > ?`),
		accountID, mailCodeHash(accountID, code), now.UTC())
	if err != nil {
		return false, fmt.Errorf("account: consume mail code: %w", err)
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func newMailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("account: mail code entropy: %w", err)
	}
	return fmt.Sprintf("%0*d", mailCodeDigits, n), nil
}

// sendMailCode mails the account a new code; the one before it stops
// working. login says that the code is for logging in, and not for a change
// to an account that is logged in. errTooManyCodes when too many were asked
// for.
func (p *portal) sendMailCode(r *http.Request, acct *PortalAccount, login bool) error {
	place := p.cfg.Network.networkOf(p.clientIP(r))
	if !p.rl.Allow(fmt.Sprintf("mailcode:%d:%s", acct.ID, place), mailCodeLimit, mailCodeLimitWindow) ||
		!p.rl.Allow(fmt.Sprintf("mailcode:%d", acct.ID), mailCodeLimitAll, mailCodeLimitWindow) {
		return errTooManyCodes
	}
	code, err := newMailCode()
	if err != nil {
		return err
	}
	if err := p.store.PutMailCode(r.Context(), acct.ID, code, p.now().Add(mailCodeTTL)); err != nil {
		return err
	}
	what := "Somebody who is logged in to your goscape account asked for a code to confirm a change to it."
	if login {
		what = "Somebody entered your goscape password on the website and needs this code to log in."
	}
	body := fmt.Sprintf("%s\r\n\r\nThe code is:\r\n\r\n    %s\r\n\r\nIt is good for %d minutes and works once. Asked for from the address %s, with %s.\r\n\r\n"+
		"Never give this code to anybody, whoever they say they are.\r\n\r\n"+
		"If it was not you, somebody knows your password. Set a new one now:\r\n\r\n%s/forgot-password\r\n",
		what, code, int(mailCodeTTL/time.Minute), p.clientIP(r), describeBrowser(r.UserAgent()), p.cfg.PublicURL)
	email := acct.Email
	p.mailAsync(func(ctx context.Context) error { return p.mailer.Send(ctx, email, "Your goscape code", body) })
	return nil
}

// codeSent answers a request for a code on a page of a logged-in account.
func (p *portal) codeSent(w http.ResponseWriter, r *http.Request, back string) {
	err := p.sendMailCode(r, ctxAccount(r), false)
	msg := "We mailed you a code. It is good for 10 minutes."
	switch {
	case errors.Is(err, errTooManyCodes):
		msg = "Too many codes were asked for. Try again later."
	case err != nil:
		p.log.Error("mail code not sent", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, back+"?msg="+url.QueryEscape(msg), http.StatusFound)
}

// handleSettingsCode mails a code for the forms of the settings page, which
// ask for one when the account has this kind of two-factor login.
func (p *portal) handleSettingsCode(w http.ResponseWriter, r *http.Request) {
	p.codeSent(w, r, "/settings/password")
}

func (p *portal) handleMailStepCode(w http.ResponseWriter, r *http.Request) {
	p.codeSent(w, r, "/settings/2fa")
}

// handleMailStepEnable turns the mailed code on. The code shows that the mail
// arrives, the password that it is the owner: as for the app, see
// handleTwoFactorEnable.
func (p *portal) handleMailStepEnable(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	if msg := p.currentPassword(r, acct); msg != "" {
		p.renderTwoFactor(w, r, msg, nil)
		return
	}
	key := twoFactorLimitKey(acct.ID)
	if !p.rl.Allow(key, twoFactorLimit, twoFactorWindow) {
		http.Error(w, "too many wrong codes — try again later", http.StatusTooManyRequests)
		return
	}
	ok, err := p.store.ConsumeMailCode(r.Context(), acct.ID, cleanCode(r.FormValue("code")), p.now())
	if err != nil {
		p.log.Error("mail code check failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !ok {
		p.renderTwoFactor(w, r, "that code is not right, or it has run out", nil)
		return
	}
	err = p.store.EnableMailStep(r.Context(), acct.ID, p.now())
	if errors.Is(err, ErrTwoFactorEnabled) {
		http.Redirect(w, r, "/settings/2fa", http.StatusFound)
		return
	}
	if err != nil {
		p.log.Error("enable mail step failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.rl.Forget(key)
	p.secondStepOn(r, acct, "account.mail_step_enable", "Two-factor login was turned on: logging in now takes a code we mail you as well as your password.")
	http.Redirect(w, r, "/settings/2fa?msg="+url.QueryEscape("Two-factor login is on. We mail you a code when you log in."), http.StatusFound)
}

// secondStepOn is what turning two-factor login on has in common for both
// kinds: the account's other sessions were opened with the password alone and
// end, and the place it was turned on from is approved for game logins, or
// the owner would be turned away from the game where they sit.
func (p *portal) secondStepOn(r *http.Request, acct *PortalAccount, action, news string) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		if err := p.store.DeleteAccountSessionsExcept(r.Context(), acct.ID, HashToken(c.Value)); err != nil {
			p.log.Warn("session sweep failed", slog.Any("err", err))
		}
	}
	p.auditSelf(r, acct, action)
	p.gate.trustAfterSecondFactor(r.Context(), acct.ID, p.clientIP(r), trustViaTwoFactorSetup)
	p.tellOwner(r, acct, news)
}
