package account

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// twoFactorCookieName carries a login that has passed the password
	// and waits for its code. It is not a session: nothing but
	// /login/2fa reads it.
	twoFactorCookieName = "goscape_2fa"
	twoFactorPendingTTL = 5 * time.Minute
	// Wrong codes an account before the next one is refused. A 6-digit
	// code with three live steps is guessed once in 333,334 tries; five
	// tries a quarter of an hour keep that out of reach, and every try
	// needs the password first.
	twoFactorLimit  = 5
	twoFactorWindow = 15 * time.Minute
	twoFactorIssuer = "goscape"
)

type secondFactor int

const (
	factorNone secondFactor = iota
	factorTOTP
	factorRecovery
	factorMail
)

var errTooManyCodes = errors.New("account: too many wrong codes")

func twoFactorLimitKey(accountID int64) string { return fmt.Sprintf("2fa:%d", accountID) }

// cleanCode drops the spaces people type into codes ("123 456").
func cleanCode(code string) string { return strings.Join(strings.Fields(code), "") }

// checkSecondFactor checks a code against the account's authenticator,
// or, where allowed, its recovery codes, or against the code last mailed to
// an account that has its codes by mail, and uses the code up. It reports
// which of them matched; factorNone is a wrong code. Wrong codes count
// against the account, whichever page they come from.
func (p *portal) checkSecondFactor(ctx context.Context, accountID int64, code string, allowRecovery bool) (secondFactor, error) {
	key := twoFactorLimitKey(accountID)
	if !p.rl.Allow(key, twoFactorLimit, twoFactorWindow) {
		return factorNone, errTooManyCodes
	}
	step, err := p.store.SecondStep(ctx, accountID)
	if err != nil || step == stepNone {
		return factorNone, err
	}
	used := factorNone
	if step == stepMail {
		var ok bool
		if ok, err = p.store.ConsumeMailCode(ctx, accountID, cleanCode(code), p.now()); ok {
			used = factorMail
		}
	} else {
		var tf *TwoFactor
		if tf, err = p.store.TwoFactor(ctx, accountID); err != nil {
			return factorNone, err
		}
		used, err = p.matchSecondFactor(ctx, accountID, tf, cleanCode(code), allowRecovery)
	}
	if err == nil && used != factorNone {
		p.rl.Forget(key)
	}
	return used, err
}

// secondFactorFailed records a login that had the right password and a wrong
// code: the one sign there is that somebody else knows the password. The owner
// is told at once when it came from a network that the account has not been
// logged in from, and after the last of the codes that may be tried when it was
// one of theirs, where it is a slip of theirs more often than not.
func (p *portal) secondFactorFailed(r *http.Request, acct *PortalAccount) {
	ip := p.clientIP(r)
	if err := p.store.AppendAudit(r.Context(), 0, "login.2fa_failed", accountTarget(acct.ID), "ip="+ip); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	known, err := p.store.KnownNetwork(r.Context(), acct.ID, p.cfg.Network.networkOf(ip))
	if err != nil {
		p.log.Warn("known network not read", slog.Int64("account", acct.ID), slog.Any("err", err))
	}
	if known && p.rl.Allow(slipKey(acct.ID), twoFactorLimit-1, twoFactorWindow) {
		return
	}
	if !p.rl.Allow(fmt.Sprintf("2fa-told:%d", acct.ID), 1, noticeWindow) {
		return
	}
	p.notify(acct.ID, acct.Email, "Somebody has the password of your goscape account", fmt.Sprintf(
		"Somebody gave the right password of your goscape account, and then a wrong code. They are not logged in.\r\n\r\nAddress: %s\r\nWith: %s\r\nTime: %s\r\n\r\n"+
			"If it was you, there is nothing to do.\r\n\r\nIf it was not you, set a new password now:\r\n\r\n%s/forgot-password\r\n",
		displayAddr(ip), describeBrowser(r.UserAgent()), noticeTime(p.now()), p.cfg.PublicURL))
}

func slipKey(accountID int64) string { return fmt.Sprintf("2fa-slip:%d", accountID) }

func (p *portal) matchSecondFactor(ctx context.Context, accountID int64, tf *TwoFactor, code string, allowRecovery bool) (secondFactor, error) {
	if len(code) == totpDigits && strings.Trim(code, "0123456789") == "" {
		secret, err := p.box.open(accountID, tf.Secret)
		if err != nil {
			return factorNone, err
		}
		step, ok := verifyTOTP(secret, code, p.now(), tf.LastStep)
		if !ok {
			return factorNone, nil
		}
		advanced, err := p.store.AdvanceTwoFactorStep(ctx, accountID, step)
		if err != nil || !advanced {
			return factorNone, err
		}
		return factorTOTP, nil
	}
	if !allowRecovery || code == "" {
		return factorNone, nil
	}
	ok, err := p.store.ConsumeRecoveryCode(ctx, accountID, hashRecoveryCode(code))
	if err != nil || !ok {
		return factorNone, err
	}
	return factorRecovery, nil
}

func (p *portal) twoFactorCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: twoFactorCookieName, Value: value, Path: "/login/2fa", MaxAge: maxAge,
		HttpOnly: true, Secure: strings.HasPrefix(p.cfg.PublicURL, "https://"), SameSite: http.SameSiteStrictMode,
	}
}

// beginSecondFactor is where handleLogin sends a login whose password is
// right when the account has two-factor login on. No session exists yet:
// the browser holds a pending-login token, good for a few minutes and for
// one accepted code. An account that has its codes by mail is sent one.
func (p *portal) beginSecondFactor(w http.ResponseWriter, r *http.Request, acct *PortalAccount, step secondStep) {
	ttl := twoFactorPendingTTL
	if step == stepMail {
		ttl = mailCodeTTL
		if err := p.sendMailCode(r, acct, true); errors.Is(err, errTooManyCodes) {
			http.Error(w, "too many codes were asked for — try again later", http.StatusTooManyRequests)
			return
		} else if err != nil {
			p.log.Error("mail code not sent", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	raw, err := NewRawToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.CreateToken(r.Context(), acct.ID, TokenPurposeLogin2FA, HashToken(raw), ttl); err != nil {
		p.log.Error("create pending login failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, p.twoFactorCookie(raw, int(ttl/time.Second)))
	http.Redirect(w, r, p.withReturn(r, "/login/2fa"), http.StatusFound)
}

// login2FAPage is what login_2fa.html shows.
type login2FAPage struct {
	Err  string
	Mail bool // the code was mailed; otherwise it is the app's
}

func (p *portal) renderLogin2FA(w http.ResponseWriter, r *http.Request, accountID int64, errMsg string) {
	step, err := p.store.SecondStep(r.Context(), accountID)
	if err != nil {
		p.log.Error("two-factor lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.render(w, r, "login_2fa.html", login2FAPage{Err: errMsg, Mail: step == stepMail})
}

func (p *portal) loginExpired(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, p.twoFactorCookie("", -1))
	http.Redirect(w, r, p.withReturn(r, "/login?msg="+url.QueryEscape("That login took too long. Please log in again.")), http.StatusFound)
}

func (p *portal) handleLogin2FAForm(w http.ResponseWriter, r *http.Request) {
	if _, err := r.Cookie(twoFactorCookieName); err != nil {
		http.Redirect(w, r, p.withReturn(r, "/login"), http.StatusFound)
		return
	}
	acct, _, ok := p.pendingLogin(w, r)
	if !ok {
		return
	}
	p.renderLogin2FA(w, r, acct.ID, "")
}

// handleLogin2FAResend mails another code to a login that waits for one.
func (p *portal) handleLogin2FAResend(w http.ResponseWriter, r *http.Request) {
	acct, _, ok := p.pendingLogin(w, r)
	if !ok {
		return
	}
	step, err := p.store.SecondStep(r.Context(), acct.ID)
	if err == nil && step == stepMail {
		err = p.sendMailCode(r, acct, true)
	}
	if errors.Is(err, errTooManyCodes) {
		http.Error(w, "too many codes were asked for — try again later", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		p.log.Error("mail code not sent", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, p.withReturn(r, "/login/2fa?msg="+url.QueryEscape("We mailed you another code. The one before it no longer works.")), http.StatusFound)
}

// pendingLogin resolves the browser's pending login to its account. It
// answers the request itself when it returns false.
func (p *portal) pendingLogin(w http.ResponseWriter, r *http.Request) (acct *PortalAccount, pending string, ok bool) {
	c, err := r.Cookie(twoFactorCookieName)
	if err != nil {
		p.loginExpired(w, r)
		return nil, "", false
	}
	pending = HashToken(c.Value)
	accountID, err := p.store.PeekToken(r.Context(), TokenPurposeLogin2FA, pending)
	if errors.Is(err, ErrNotFound) {
		p.loginExpired(w, r)
		return nil, "", false
	}
	if err != nil {
		p.log.Error("pending login lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return nil, "", false
	}
	acct, err = p.store.AccountByID(r.Context(), accountID)
	if err != nil || acct.Status != StatusActive {
		p.loginExpired(w, r)
		return nil, "", false
	}
	return acct, pending, true
}

func (p *portal) handleLogin2FA(w http.ResponseWriter, r *http.Request) {
	acct, pending, ok := p.pendingLogin(w, r)
	if !ok {
		return
	}
	used, err := p.checkSecondFactor(r.Context(), acct.ID, r.FormValue("code"), true)
	switch {
	case errors.Is(err, errTooManyCodes):
		http.Error(w, "too many wrong codes — try again later", http.StatusTooManyRequests)
		return
	case err != nil:
		p.log.Error("second factor check failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	case used == factorNone:
		p.secondFactorFailed(r, acct)
		p.renderLogin2FA(w, r, acct.ID, "error: that code is not right")
		return
	}
	p.rl.Forget(slipKey(acct.ID))
	// The pending login is used up with the code: one accepted code, one
	// session.
	if _, err := p.store.ConsumeToken(r.Context(), TokenPurposeLogin2FA, pending); err != nil {
		p.loginExpired(w, r)
		return
	}
	http.SetCookie(w, p.twoFactorCookie("", -1))
	if used == factorRecovery {
		left, _ := p.store.RecoveryCodesLeft(r.Context(), acct.ID)
		if err := p.store.AppendAudit(r.Context(), acct.ID, "account.2fa_recovery_used",
			fmt.Sprintf("account:%d", acct.ID), fmt.Sprintf("ip=%s left=%d", p.clientIP(r), left)); err != nil {
			p.log.Warn("audit failed", slog.Any("err", err))
		}
	}
	via := viaWeb
	if used == factorMail {
		via = "" // the code's mail told the owner already
	}
	p.startSession(w, r, acct, via)
}

// twoFactorData is what the settings page shows. Secret and URL are set
// only while a setup waits to be confirmed; RecoveryCodes only on the
// reply that made them.
type twoFactorData struct {
	PlacesHeld    bool // game logins from places that are not approved are refused
	Enabled       bool // with an app
	ByMail        bool // with codes by mail
	Pending       bool
	Secret        string
	URL           template.URL
	RecoveryCodes []string
	CodesLeft     int
	Err           string
}

func (p *portal) renderTwoFactor(w http.ResponseWriter, r *http.Request, errMsg string, codes []string) {
	acct := ctxAccount(r)
	step, err := p.store.SecondStep(r.Context(), acct.ID)
	if err != nil {
		p.log.Error("two-factor lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	data := twoFactorData{ByMail: step == stepMail, Err: errMsg, RecoveryCodes: codes, PlacesHeld: p.cfg.GameLogin.ConfirmNewAddress != ConfirmOff}
	tf, err := p.store.TwoFactor(r.Context(), acct.ID)
	switch {
	case errors.Is(err, ErrNotFound):
	case err != nil:
		p.log.Error("two-factor lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	case tf.Enabled:
		data.Enabled = true
		if data.CodesLeft, err = p.store.RecoveryCodesLeft(r.Context(), acct.ID); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	default:
		secret, err := p.box.open(acct.ID, tf.Secret)
		if err != nil {
			p.log.Error("two-factor secret unreadable", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		data.Pending = true
		data.Secret = groupSecret(secret)
		// Built here from the issuer, the account's address and a base32
		// secret, all escaped: safe to mark as a URL (html/template would
		// otherwise refuse the otpauth scheme).
		data.URL = template.URL(otpauthURL(twoFactorIssuer, acct.Email, secret))
	}
	// The page can carry the secret or the recovery codes.
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, r, "twofa.html", data)
}

func (p *portal) handleTwoFactorPage(w http.ResponseWriter, r *http.Request) {
	p.renderTwoFactor(w, r, "", nil)
}

// handleTwoFactorSetup makes a new secret that waits to be confirmed. It
// changes nothing about how the account logs in.
func (p *portal) handleTwoFactorSetup(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	err := p.store.SetPendingTwoFactor(r.Context(), acct.ID, p.box.seal(acct.ID, newTOTPSecret()))
	if err != nil && !errors.Is(err, ErrTwoFactorEnabled) {
		p.log.Error("two-factor setup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings/2fa", http.StatusFound)
}

// Answers of currentPassword that are not "it is right".
const (
	currentPasswordWrongMsg = "your current password is wrong"
	currentPasswordHeldMsg  = "too many wrong passwords — try again later"
	currentPasswordBusyMsg  = "too many people are logging in at this moment — try again in a few seconds"
)

// currentPassword checks the password a logged-in visitor typed to confirm
// a change to the account (form field "current"). It returns "" when the
// password is right, and otherwise what to tell the visitor.
//
// It goes through the login guard like the login form does: a session is
// not proof of the password (that is why these forms ask for it), so
// somebody holding one must not get unlimited guesses at it here.
func (p *portal) currentPassword(r *http.Request, acct *PortalAccount) string {
	leave, err := p.hashing.enter(r.Context(), webPatience)
	if err != nil {
		return currentPasswordBusyMsg
	}
	defer leave()
	attempt, err := p.guard.begin(r.Context(), acct.ID, p.clientIP(r), viaWeb)
	if errors.Is(err, errLoginThrottled) {
		return currentPasswordHeldMsg
	}
	if err != nil {
		p.log.Error("login guard failed", slog.Any("err", err))
		return currentPasswordHeldMsg
	}
	ok, err := VerifyPassword(r.FormValue("current"), acct.PasswordHash)
	if err != nil || !ok {
		attempt.failed(r.Context())
		return currentPasswordWrongMsg
	}
	attempt.passed(r.Context())
	return ""
}

func (p *portal) auditSelf(r *http.Request, acct *PortalAccount, action string) {
	if err := p.store.AppendAudit(r.Context(), acct.ID, action,
		fmt.Sprintf("account:%d", acct.ID), "ip="+p.clientIP(r)); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
}

// handleTwoFactorEnable turns the pending secret on. It asks for the
// password as well as a code, so that a session somebody else got hold of
// cannot lock the owner out, and it ends the account's other sessions:
// they were opened with the password alone.
func (p *portal) handleTwoFactorEnable(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	if msg := p.currentPassword(r, acct); msg != "" {
		p.renderTwoFactor(w, r, msg, nil)
		return
	}
	tf, err := p.store.TwoFactor(r.Context(), acct.ID)
	if errors.Is(err, ErrNotFound) || (err == nil && tf.Enabled) {
		http.Redirect(w, r, "/settings/2fa", http.StatusFound)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	key := twoFactorLimitKey(acct.ID)
	if !p.rl.Allow(key, twoFactorLimit, twoFactorWindow) {
		http.Error(w, "too many wrong codes — try again later", http.StatusTooManyRequests)
		return
	}
	secret, err := p.box.open(acct.ID, tf.Secret)
	if err != nil {
		p.log.Error("two-factor secret unreadable", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	step, ok := verifyTOTP(secret, cleanCode(r.FormValue("code")), p.now(), 0)
	if !ok {
		p.renderTwoFactor(w, r, "that code is not right — check that the clock of your device is correct", nil)
		return
	}
	codes, hashes := newRecoveryCodes()
	if err := p.store.EnableTwoFactor(r.Context(), acct.ID, step, hashes); err != nil {
		if errors.Is(err, ErrNotFound) {
			http.Redirect(w, r, "/settings/2fa", http.StatusFound)
			return
		}
		p.log.Error("enable two-factor failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.rl.Forget(key)
	p.secondStepOn(r, acct, "account.2fa_enable", "Two-factor login was turned on: logging in now takes a code from your authenticator app as well as your password.")
	p.renderTwoFactor(w, r, "", codes)
}

// secondFactorForm is the shared head of the two forms that change a
// two-factor setup that is on: the password, then a code.
func (p *portal) secondFactorForm(w http.ResponseWriter, r *http.Request, allowRecovery bool) bool {
	acct := ctxAccount(r)
	if msg := p.currentPassword(r, acct); msg != "" {
		p.renderTwoFactor(w, r, msg, nil)
		return false
	}
	used, err := p.checkSecondFactor(r.Context(), acct.ID, r.FormValue("code"), allowRecovery)
	switch {
	case errors.Is(err, errTooManyCodes):
		http.Error(w, "too many wrong codes — try again later", http.StatusTooManyRequests)
		return false
	case err != nil:
		p.log.Error("second factor check failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false
	case used == factorNone:
		p.renderTwoFactor(w, r, "that code is not right", nil)
		return false
	}
	return true
}

// staffWithoutTwoFactor lists the account's characters that cannot log in to
// the game because they are staff and the account has no two-factor login.
func (p *portal) staffWithoutTwoFactor(ctx context.Context, accountID int64) []string {
	if !p.cfg.TwoFactor.StaffRequired {
		return nil
	}
	names, err := p.store.StaffWithoutTwoFactor(ctx, accountID)
	if err != nil {
		p.log.Warn("staff characters not read", slog.Any("err", err))
	}
	return names
}

// endStaff logs the account's staff characters out of the game once its
// two-factor login is off: they could not log in now either.
func (p *portal) endStaff(ctx context.Context, accountID int64) {
	if names := p.staffWithoutTwoFactor(ctx, accountID); len(names) > 0 {
		p.games.endOnly(accountID, "two-factor login turned off", names)
	}
}

// resetTwoFactor turns two-factor login off for an owner who has lost the
// means to it.
func (p *portal) resetTwoFactor(ctx context.Context, target *PortalAccount, tell func(what string)) error {
	if err := p.store.DeleteTwoFactor(ctx, target.ID); err != nil {
		return err
	}
	p.endStaff(ctx, target.ID)
	tell("Two-factor login was turned off for your account.")
	return p.store.DeleteAccountSessions(ctx, target.ID)
}

func (p *portal) handleTwoFactorDisable(w http.ResponseWriter, r *http.Request) {
	if !p.secondFactorForm(w, r, true) {
		return
	}
	acct := ctxAccount(r)
	if err := p.store.DeleteTwoFactor(r.Context(), acct.ID); err != nil {
		p.log.Error("disable two-factor failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditSelf(r, acct, "account.2fa_disable")
	p.tellOwner(r, acct, "Two-factor login was turned off: your password alone is enough to log in now.")
	p.endStaff(r.Context(), acct.ID)
	http.Redirect(w, r, "/settings/2fa?msg="+url.QueryEscape("Two-factor login is off."), http.StatusFound)
}

// handleTwoFactorRecoveryCodes replaces the recovery codes. It takes a
// code from the authenticator only: a recovery code must not be able to
// mint ten more.
func (p *portal) handleTwoFactorRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	if !p.secondFactorForm(w, r, false) {
		return
	}
	acct := ctxAccount(r)
	codes, hashes := newRecoveryCodes()
	if err := p.store.ReplaceRecoveryCodes(r.Context(), acct.ID, hashes); err != nil {
		p.log.Error("replace recovery codes failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditSelf(r, acct, "account.2fa_recovery_codes")
	p.tellOwner(r, acct, "New recovery codes were made for your two-factor login. The old ones no longer work.")
	p.renderTwoFactor(w, r, "", codes)
}
