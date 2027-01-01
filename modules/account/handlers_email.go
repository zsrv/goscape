package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Changing the address of an account.
//
// The address is the login name and the place password-reset links go, so
// whoever controls it controls the account. A change therefore asks for the
// current password (and the second factor where the account has one), takes
// effect only when a link mailed to the NEW address is opened, and is told
// to the OLD address twice: when it is asked for, while there is still time
// to stop it, and when it has happened. Setting a new password cancels a
// change that has not been confirmed.

const (
	emailChangeTTL    = time.Hour
	emailChangeLimit  = 3
	emailChangeWindow = time.Hour

	confirmEmailInvalidMsg = "That confirmation link is invalid or expired."
)

// settingsPage is what settings.html shows besides its forms.
type settingsPage struct {
	Err          string // a refused form
	Notice       string // a form that went through
	PendingEmail string // an address change waiting to be confirmed
	CodeByMail   bool   // the code the forms ask for is one we mail
	GameLogout   bool   // characters can be logged out of the game from here
	TwoFactor    bool   // the address form asks for a code as well
	Sessions     []sessionRow
	Sites        []connectedSite // software the account is used to log in to
	Apps         []connectedApp  // software that sees something of a character
	OtherLogins  bool            // there is a session besides this one
	DeletionWait string          // how long after asking for it the account is deleted, "" when that is not offered
	DeletionDue  string          // when the account is deleted, "" when nobody asked
	Names        []nameChoice    // the characters to pick a display name from
	DisplayName  string          // the one picked, "" when there is none
	Rename       *renamePage     // what renaming a character takes; nil where owners cannot, and without characters
	Feed         []feedCharacter // the characters, and whether each is kept out of the event feed; none where there is no feed
}

// renderSettings renders the settings page with the account's current
// state. errMsg and notice are the outcome of a form, when there was one.
func (p *portal) renderSettings(w http.ResponseWriter, r *http.Request, errMsg, notice string) {
	acct := ctxAccount(r)
	data := settingsPage{Err: errMsg, Notice: notice}
	pending, err := p.store.PendingEmailChange(r.Context(), acct.ID)
	if err != nil {
		p.log.Warn("pending email change not read", slog.Any("err", err))
	}
	data.PendingEmail = pending
	if step, err := p.store.SecondStep(r.Context(), acct.ID); err == nil {
		data.TwoFactor, data.CodeByMail = step != stepNone, step == stepMail
	}
	data.GameLogout = len(p.cfg.FriendsServerAddresses) > 0
	data.Sessions, data.OtherLogins = p.sessionRows(r, acct.ID)
	data.Sites = p.connectedSites(r.Context(), acct.ID)
	data.Apps = p.connectedApps(r, acct.ID)
	data.DeletionWait = inWords(p.cfg.Deletion.Wait)
	data.DeletionDue = p.deletionDue(r.Context(), acct.ID)
	if data.Names, data.DisplayName, err = p.nameChoices(r.Context(), acct.ID); err != nil {
		p.log.Warn("display name not read", slog.Any("err", err))
	}
	data.Rename = p.renames(r.Context(), acct.ID)
	data.Feed = p.feedCharacters(r.Context(), acct.ID, p.now())
	p.render(w, r, "settings.html", data)
}

// ownerConfirms checks what a form asks for that could cost the owner the
// account: the current password, and a code where the account has two-factor
// login, because the password alone is exactly what such an account decided
// not to trust. It answers the request itself when it returns false, with
// fail when there is something to say on the page.
func (p *portal) ownerConfirms(w http.ResponseWriter, r *http.Request, fail func(msg string)) bool {
	acct := ctxAccount(r)
	if msg := p.currentPassword(r, acct); msg != "" {
		fail(msg)
		return false
	}
	step, err := p.store.SecondStep(r.Context(), acct.ID)
	if err == nil && step == stepNone {
		return true
	}
	if err != nil {
		p.log.Error("two-factor lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false
	}
	used, err := p.checkSecondFactor(r.Context(), acct.ID, r.FormValue("code"), true)
	switch {
	case errors.Is(err, errTooManyCodes):
		http.Error(w, "too many wrong codes — try again later", http.StatusTooManyRequests)
		return false
	case err != nil:
		p.log.Error("second factor check failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false
	case used == factorNone:
		fail("that code is not right")
		return false
	}
	return true
}

// handleSettingsEmail takes a request to change the account's address.
func (p *portal) handleSettingsEmail(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	fail := func(msg string) { p.renderSettings(w, r, msg, "") }
	if !p.rl.Allow(fmt.Sprintf("emailchange:%d", acct.ID), emailChangeLimit, emailChangeWindow) {
		http.Error(w, "too many address changes requested — try again later", http.StatusTooManyRequests)
		return
	}
	if !p.ownerConfirms(w, r, fail) {
		return
	}
	newEmail := NormalizeEmail(r.FormValue("email"))
	if !validEmail(newEmail) {
		fail("that email address doesn't look valid")
		return
	}
	if newEmail == acct.Email {
		fail("that is already your email address")
		return
	}
	raw, err := NewRawToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.SetPendingEmailChange(r.Context(), acct.ID, newEmail, HashToken(raw), emailChangeTTL); err != nil {
		p.log.Error("email change not recorded", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.AppendAudit(r.Context(), acct.ID, "account.email_change_request", accountTarget(acct.ID),
		"new="+newEmail+"; ip="+p.clientIP(r)); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	// Both mails go out off the request path, and the reply is the same
	// whether or not the new address already belongs to an account (the
	// link is then simply not sent): the form must not say which addresses
	// are registered, any more than the registration form does.
	oldEmail, accountID := acct.Email, acct.ID
	p.mailAsync(func(ctx context.Context) error {
		return p.sendEmailChangeMails(ctx, accountID, oldEmail, newEmail, raw)
	})
	p.renderSettings(w, r, "", "We sent a confirmation link to "+newEmail+". Your address changes when that link is opened; until then nothing changes. The link is good for one hour.")
}

// sendEmailChangeMails mails the confirmation link to the new address and
// the warning to the old one.
func (p *portal) sendEmailChangeMails(ctx context.Context, accountID int64, oldEmail, newEmail, rawToken string) error {
	notice := fmt.Sprintf("A change of your goscape account's email address was requested.\r\n\r\n"+
		"New address: %s\r\n\r\n"+
		"Nothing has changed yet. The change happens only if a link sent to the new address is opened within the hour.\r\n\r\n"+
		"If this was you, there is nothing to do here.\r\n\r\n"+
		"If it was not you, somebody knows your password. Set a new one now:\r\n\r\n%s/forgot-password\r\n\r\n"+
		"Setting a new password cancels the change and logs everyone out of the account.\r\n", newEmail, p.cfg.PublicURL)
	if err := p.mailer.Send(ctx, oldEmail, "A change of your goscape email address was requested", notice); err != nil {
		p.log.Warn("email change notice not sent", slog.Int64("account", accountID), slog.Any("err", err))
	}
	if !p.rl.Allow("mail:"+newEmail, mailLimit, mailWindow) {
		return nil
	}
	// An address that already has an account gets no link: opening it
	// could not change anything.
	if _, err := p.store.AccountByEmail(ctx, newEmail); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	link := fmt.Sprintf("%s/confirm-email?token=%s", p.cfg.PublicURL, rawToken)
	body := fmt.Sprintf("Somebody asked to use this email address for their goscape account.\r\n\r\n"+
		"If that was you, confirm it by opening:\r\n\r\n%s\r\n\r\n"+
		"The link expires in one hour. If it was not you, ignore this mail: nothing changes unless the link is opened.\r\n", link)
	return p.mailer.Send(ctx, newEmail, "Confirm your new goscape email address", body)
}

// handleSettingsEmailCancel drops a change that has not been confirmed.
func (p *portal) handleSettingsEmailCancel(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	if err := p.store.CancelEmailChange(r.Context(), acct.ID); err != nil {
		p.log.Error("email change not cancelled", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditSelf(r, acct, "account.email_change_cancel")
	p.renderSettings(w, r, "", "The address change was cancelled.")
}

// handleConfirmEmailForm shows the button the mailed link leads to. The
// change is made by the POST, not by this GET: mail scanners and link
// previews open links.
func (p *portal) handleConfirmEmailForm(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	if raw == "" {
		p.render(w, r, "message.html", confirmEmailInvalidMsg)
		return
	}
	p.render(w, r, "confirm_email.html", raw)
}

// handleConfirmEmail carries the change out. Whoever holds the link reads
// the new address's mail, and the request behind it was made with the
// account's password, so no login is asked for here.
func (p *portal) handleConfirmEmail(w http.ResponseWriter, r *http.Request) {
	raw := r.FormValue("token")
	if raw == "" {
		p.render(w, r, "message.html", confirmEmailInvalidMsg)
		return
	}
	accountID, oldEmail, newEmail, err := p.store.ApplyEmailChange(r.Context(), HashToken(raw))
	switch {
	case errors.Is(err, ErrNotFound):
		p.render(w, r, "message.html", confirmEmailInvalidMsg)
		return
	case errors.Is(err, ErrEmailTaken):
		p.render(w, r, "message.html", "That address is already used by another account. Nothing was changed.")
		return
	case err != nil:
		p.log.Error("email change failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// The login name changed: every session of the account ends, as for a
	// new password. Characters in the game are not touched; they log in
	// with a character name and the password, and neither changed.
	if err := p.store.DeleteAccountSessions(r.Context(), accountID); err != nil {
		p.log.Warn("session sweep failed", slog.Any("err", err))
	}
	if a := ctxAccount(r); a != nil && a.ID == accountID {
		p.clearSessionCookie(w)
	}
	if err := p.store.AppendAudit(r.Context(), 0, "account.email_change", accountTarget(accountID),
		"old="+oldEmail+"; new="+newEmail+"; ip="+p.clientIP(r)); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	p.mailAsync(func(ctx context.Context) error {
		body := fmt.Sprintf("The email address of your goscape account was changed.\r\n\r\n"+
			"New address: %s\r\n\r\n"+
			"This address no longer receives mail for the account, and can no longer be used to log in or to reset its password.\r\n\r\n"+
			"If this was not you, contact the administrators of this server and quote this message.\r\n", newEmail)
		return p.mailer.Send(ctx, oldEmail, "Your goscape email address was changed", body)
	})
	p.render(w, r, "message.html", "Your email address is now "+newEmail+". Log in with it from now on.")
}
