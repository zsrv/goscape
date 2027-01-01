package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Portal abuse limits (fixed windows, per process).
const (
	registerLimit  = 5
	registerWindow = time.Hour
	loginLimit     = 10
	loginWindow    = 5 * time.Minute
	// loginLimitAll is for all emails together: an address that nobody has
	// costs as much work as one that somebody has, and there are always more.
	loginLimitAll = 100
	mailLimit     = 3
	mailWindow    = time.Hour
)

func validEmail(email string) bool {
	email = NormalizeEmail(email)
	at := strings.IndexByte(email, '@')
	return len(email) <= 255 && at > 0 && at < len(email)-1 && !strings.ContainsAny(email, " \t\r\n")
}

// sendVerificationEmail mints a 24h verify_email token and mails the
// link. Callers decide whether a failure is fatal (registration keeps
// the account and lets the player resend).
func (p *portal) sendVerificationEmail(ctx context.Context, acct *PortalAccount) error {
	if hasNoPassword(acct.PasswordHash) {
		return p.sendChoosePasswordEmail(ctx, acct)
	}
	raw, err := NewRawToken()
	if err != nil {
		return err
	}
	if err := p.store.CreateToken(ctx, acct.ID, TokenPurposeVerifyEmail, HashToken(raw), 24*time.Hour); err != nil {
		return err
	}
	link := p.cfg.PublicURL + "/verify-email?token=" + raw
	body := fmt.Sprintf("Welcome to goscape!\r\n\r\nVerify your email address by opening:\r\n\r\n%s\r\n\r\nThe link expires in 24 hours. If you didn't register, ignore this mail.\r\n", link)
	return p.mailer.Send(ctx, acct.Email, "Verify your goscape account", body)
}

func (p *portal) handleRegisterForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "register.html", nil)
}

func (p *portal) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !p.rl.Allow("register:"+p.limitKey(r), registerLimit, registerWindow) {
		http.Error(w, "too many registrations from this address — try again later", http.StatusTooManyRequests)
		return
	}
	fail := func(msg string) { p.render(w, r, "register.html", msg) } // .Data doubles as the error line (class="error")
	email := r.FormValue("email")
	password := r.FormValue("password")
	if !validEmail(email) {
		fail("error: that email address doesn't look valid")
		return
	}
	if password != r.FormValue("password2") {
		fail("error: the passwords don't match")
		return
	}
	if err := p.validPassword(password, email, nil); err != nil {
		fail("error: " + err.Error())
		return
	}
	phc, err := p.hashing.hash(r.Context(), password)
	if err != nil {
		p.notHashed(w, err)
		return
	}
	// Enumeration safety: the reply is the same whether or not the address
	// already has an account, and every mail is sent OFF the request path
	// (a synchronous SMTP send on one branch only would be a timing oracle,
	// as in handleForgot). The owner of an address that is already
	// registered is told by mail instead of the person at the form.
	//
	// The reply alone would not be enough: the form sets a password, so
	// "register, then try to log in with that password" would tell the two
	// cases apart. handleLogin therefore refuses an account whose address
	// is not verified, with the reply it gives for a wrong password.
	id, err := p.store.CreateAccount(r.Context(), email, phc)
	switch {
	case errors.Is(err, ErrEmailTaken):
		p.mailAsync(func(ctx context.Context) error {
			acct, err := p.store.AccountByEmail(ctx, email)
			if err != nil {
				return err
			}
			return p.registeredAgain(ctx, acct, password)
		})
	case err != nil:
		p.log.Error("create account failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	default:
		if err := p.store.AppendAudit(r.Context(), 0, "account.register", fmt.Sprintf("account:%d", id), "ip="+p.clientIP(r)); err != nil {
			p.log.Warn("audit failed", slog.Any("err", err))
		}
		p.mailAsync(func(ctx context.Context) error {
			acct, err := p.store.AccountByID(ctx, id)
			if err != nil {
				return err
			}
			return p.sendVerificationEmail(ctx, acct)
		})
	}
	http.Redirect(w, r, "/login?msg="+url.QueryEscape(registerDoneMsg), http.StatusFound)
}

// registerDoneMsg is what every accepted registration form is answered
// with, whether an account was created or the address already had one.
const registerDoneMsg = "If that address can be registered, a verification email is on its way. Open the link in it, then log in."

// loginFailedMsg is the one reply to a login that did not succeed for a
// reason the visitor must not be able to tell apart: no such account, a
// wrong password, or an address that is not verified yet.
const loginFailedMsg = "error: unknown email or wrong password, or the email address is not verified yet"

// mailAsync runs a mail job off the request path, with its own context
// (the request's dies when the reply is written). mailWG lets tests and
// shutdown wait for it.
func (p *portal) mailAsync(send func(ctx context.Context) error) {
	p.mailWG.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := send(ctx); err != nil {
			p.log.Warn("portal mail failed", slog.Any("err", err))
		}
	})
}

// sendChoosePasswordEmail asks whoever reads the mail of an account that waits
// for its first login to choose its password, which verifies the address too.
func (p *portal) sendChoosePasswordEmail(ctx context.Context, acct *PortalAccount) error {
	raw, err := NewRawToken()
	if err != nil {
		return err
	}
	if err := p.store.CreateToken(ctx, acct.ID, TokenPurposeResetPassword, HashToken(raw), 24*time.Hour); err != nil {
		return err
	}
	body := fmt.Sprintf("Welcome to goscape!\r\n\r\nThis email address was registered more than once, with different passwords. Only you can say which one is yours, so choose the password of your account here:\r\n\r\n%s\r\n\r\nThat verifies your email address, too. The link expires in 24 hours. If you didn't register, ignore this mail.\r\n",
		p.cfg.PublicURL+"/reset-password?token="+raw)
	return p.mailer.Send(ctx, acct.Email, "Choose the password of your goscape account", body)
}

// registeredAgain answers a registration for an address that already has an
// account, to that address.
//
// An account that still waits to be verified was often registered by the same
// person, who lost the first mail: with the same password it is a fresh
// verification link. With another one somebody else may have been first, and a
// verification link would have the owner of the address confirm an account
// that the other person knows the password of. So that account loses its
// password, and the mail has its owner choose one; neither of those typed into
// a form is ever applied.
//
// The owner of a verified account gets a note that nothing changed. Limited an
// address like every other portal mail.
func (p *portal) registeredAgain(ctx context.Context, acct *PortalAccount, password string) error {
	if !acct.EmailVerified && !hasNoPassword(acct.PasswordHash) {
		leave, err := p.hashing.enter(ctx, webPatience)
		if err != nil {
			return err
		}
		same, err := VerifyPassword(password, acct.PasswordHash)
		leave()
		if err != nil || !same {
			if err := p.store.DropUnverifiedPassword(ctx, acct.ID, noPassword(p.cfg.Argon2)); err != nil {
				return err
			}
			if acct, err = p.store.AccountByID(ctx, acct.ID); err != nil {
				return err
			}
		}
	}
	if !p.rl.Allow("mail:"+acct.Email, mailLimit, mailWindow) {
		return nil
	}
	if !acct.EmailVerified {
		return p.sendVerificationEmail(ctx, acct)
	}
	body := fmt.Sprintf("Someone tried to create a goscape account with this email address, which already has one.\r\n\r\nIf that was you, log in here:\r\n\r\n%s/login\r\n\r\nor set a new password here:\r\n\r\n%s/forgot-password\r\n\r\nIf it wasn't you, ignore this mail: nothing has changed.\r\n", p.cfg.PublicURL, p.cfg.PublicURL)
	return p.mailer.Send(ctx, acct.Email, "You already have a goscape account", body)
}

func (p *portal) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	// A browser that is already logged in and was sent here by the website
	// to log in goes straight back.
	// again: it was sent here to log in anew all the same (oidc_authorize.go).
	if ctxAccount(r) != nil && r.FormValue("again") == "" {
		if to := p.returnTarget(r.FormValue("returnTo")); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
	}
	p.render(w, r, "login.html", nil)
}

func (p *portal) handleLogin(w http.ResponseWriter, r *http.Request) {
	email := NormalizeEmail(r.FormValue("email"))
	// One answer for every refusal to look at the password, whichever
	// limit made it: the per-address one here or the per-account one below.
	throttled := func() {
		http.Error(w, "too many login attempts — try again later", http.StatusTooManyRequests)
	}
	if !p.rl.Allow("logins:"+p.limitKey(r), loginLimitAll, loginWindow) ||
		!p.rl.Allow("login:"+p.limitKey(r)+":"+email, loginLimit, loginWindow) {
		throttled()
		return
	}
	// Before the attempt is counted: one whose password is not looked at is
	// none. Whether there is an account makes no difference here either.
	leave, err := p.hashing.enter(r.Context(), webPatience)
	if err != nil {
		p.notHashed(w, err)
		return
	}
	defer leave()
	fail := func(msg string) { p.render(w, r, "login.html", msg) }
	acct, err := p.store.AccountByEmail(r.Context(), email)
	if errors.Is(err, ErrNotFound) {
		// An address with no account is held back exactly as one with an
		// account would be, or the refusal itself would say which
		// addresses are registered.
		if !p.ghosts.attempt(email, p.cfg.LoginThrottle, p.guard.now().UTC()) {
			throttled()
			return
		}
		// Anti-enumeration timing pad: burn the same argon2id cost that
		// the wrong-password path below pays via VerifyPassword, so an
		// unknown email can't be distinguished from a wrong password by
		// response latency.
		_, _ = VerifyPassword(r.FormValue("password"), p.dummyPHC)
		leave()
		fail(loginFailedMsg)
		return
	}
	if err != nil {
		p.log.Error("login lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// The per-account limit on guessing: counted across the website and
	// the game, and across every address the guesses come from.
	attempt, err := p.guard.begin(r.Context(), acct.ID, p.clientIP(r), viaWeb)
	if errors.Is(err, errLoginThrottled) {
		throttled()
		return
	}
	if err != nil {
		p.log.Error("login guard failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	ok, err := VerifyPassword(r.FormValue("password"), acct.PasswordHash)
	leave()
	if err != nil || !ok {
		attempt.failed(r.Context())
		fail(loginFailedMsg)
		return
	}
	attempt.passed(r.Context())
	// No session before the address is verified, and the same reply as
	// for a wrong password: see handleRegister. The visitor gets a new
	// link from /verify-email/resend.
	if !acct.EmailVerified {
		fail(loginFailedMsg)
		return
	}
	if acct.Status != StatusActive {
		fail("error: this account is disabled — contact an admin")
		return
	}
	// Two-factor login: the password is only the first half. No session
	// is made here; see beginSecondFactor.
	step, err := p.store.SecondStep(r.Context(), acct.ID)
	if err != nil {
		p.log.Error("two-factor lookup failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if step != stepNone {
		p.beginSecondFactor(w, r, acct, step)
		return
	}
	p.startSession(w, r, acct, viaWeb)
}

// startSession logs the browser in as acct: the last step of a login,
// after the password and, where the account has one, the second factor. via is
// for the guard: "" when the owner need not be told of a new place.
func (p *portal) startSession(w http.ResponseWriter, r *http.Request, acct *PortalAccount, via string) {
	// SEC1 M-8: rotate — any session the browser already holds is
	// dropped so a login cannot be fixated onto a pre-set cookie.
	if c, err := r.Cookie(sessionCookieName); err == nil {
		_ = p.store.DeleteSession(r.Context(), HashToken(c.Value))
	}
	raw, err := NewRawToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.CreateSession(r.Context(), acct.ID, HashToken(raw), p.clientIP(r), r.UserAgent(), p.cfg.Session); err != nil {
		p.log.Error("create session failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// A completed login: this visitor's network is one the account has
	// logged in from, which the guessing limit counts apart from the rest.
	p.guard.seen(r.Context(), acct.ID, p.clientIP(r), via)
	// For an account with two-factor login the second factor has just been
	// proved from here: game logins from this network need not ask again.
	p.gate.trustAfterSecondFactor(r.Context(), acct.ID, p.clientIP(r), trustViaWebLogin)
	p.setSessionCookie(w, raw)
	p.goOn(w, r, p.returnOr(r, "/dashboard"))
}

// notifyLoginLock tells an account's owner, once for a run of wrong
// passwords, that attempts on the account are being held back. The guard
// calls it from the website's login and from the game's.
func (p *portal) notifyLoginLock(accountID int64, via string) {
	p.mailAsync(func(ctx context.Context) error {
		acct, err := p.store.AccountByID(ctx, accountID)
		if err != nil {
			return err
		}
		where := "on the website"
		if via == viaGame {
			where = "in the game"
		}
		t := p.cfg.LoginThrottle
		body := fmt.Sprintf("The wrong password was entered for your goscape account %d times in a row, most recently %s.\r\n\r\n"+
			"Further attempts now have to wait: %s at first, longer after each wrong password, up to %s. "+
			"Places you have logged in from before are counted separately, so this does not stop you from logging in where you usually do.\r\n\r\n"+
			"If it was you, wait and try again, or set a new password here:\r\n\r\n%s/forgot-password\r\n\r\n"+
			"If it was not you, your password has not been guessed and nothing has changed. Turning on two-factor login under Settings protects the account further.\r\n",
			t.Threshold, where, t.BaseDelay, t.MaxDelay, p.cfg.PublicURL)
		return p.mailer.Send(ctx, acct.Email, "Wrong passwords were entered for your goscape account", body)
	})
}

func (p *portal) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !p.endSession(w, r) {
		return
	}
	http.Redirect(w, r, p.returnOr(r, "/?msg=Logged+out"), http.StatusFound)
}

// handleVerifyEmailForm shows the confirm button. It deliberately
// changes nothing (SEC1 M-8): mail scanners and link previews GET the
// link before the user does, which used to burn the single-use token.
func (p *portal) handleVerifyEmailForm(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	if raw == "" {
		p.render(w, r, "message.html", "That verification link is invalid or expired.")
		return
	}
	p.render(w, r, "verify.html", raw)
}

func (p *portal) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	raw := r.FormValue("token")
	if raw == "" {
		p.render(w, r, "message.html", "That verification link is invalid or expired.")
		return
	}
	accountID, err := p.store.ConsumeToken(r.Context(), TokenPurposeVerifyEmail, HashToken(raw))
	if errors.Is(err, ErrNotFound) {
		p.render(w, r, "message.html", "That verification link is invalid or expired.")
		return
	}
	if err != nil {
		p.log.Error("verify token failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.SetEmailVerified(r.Context(), accountID); err != nil {
		p.log.Error("set verified failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Whoever pressed the button holds a link from the account's mailbox,
	// which is what approves a game login for an account without two-factor
	// login: a new account's first login from here need not ask again.
	p.gate.trustAfterMailbox(r.Context(), accountID, p.clientIP(r), trustViaEmailVerification)
	p.render(w, r, "message.html", "Your email is verified. You can now log in and create characters (once your account passes the gate).")
}

func (p *portal) handleResendForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "resend.html", nil)
}

// handleResendPublic mails a new verification link to an address that
// has an account waiting for one. It takes the place of the dashboard's
// resend button for a visitor who cannot log in yet (handleLogin refuses
// an unverified address). Same reply whatever the address is.
func (p *portal) handleResendPublic(w http.ResponseWriter, r *http.Request) {
	if !p.rl.Allow("mail:"+p.limitKey(r), mailLimit, mailWindow) {
		http.Error(w, "too many emails requested — try again later", http.StatusTooManyRequests)
		return
	}
	if acct, err := p.store.AccountByEmail(r.Context(), r.FormValue("email")); err == nil && !acct.EmailVerified {
		p.mailAsync(func(ctx context.Context) error {
			if !p.rl.Allow("mail:"+acct.Email, mailLimit, mailWindow) {
				return nil
			}
			return p.sendVerificationEmail(ctx, acct)
		})
	}
	p.render(w, r, "message.html", "If that address has an account waiting for verification, a new link is on its way.")
}

func (p *portal) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	if acct.EmailVerified {
		http.Redirect(w, r, "/dashboard?msg=Your+email+is+already+verified", http.StatusFound)
		return
	}
	if !p.rl.Allow("mail:"+acct.Email, mailLimit, mailWindow) {
		http.Error(w, "too many emails requested — try again later", http.StatusTooManyRequests)
		return
	}
	if err := p.sendVerificationEmail(r.Context(), acct); err != nil {
		p.log.Warn("resend failed", slog.Any("err", err))
		http.Redirect(w, r, "/dashboard?msg=Sending+failed+—+try+again+later", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/dashboard?msg=Verification+email+sent", http.StatusFound)
}

type resetPageData struct {
	Token string
	Error string
}

// sendResetEmail mints a 1h reset_password token and mails the link.
// Shared by the self-service forgot flow and the admin "send reset"
// action (Task 20).
func (p *portal) sendResetEmail(ctx context.Context, acct *PortalAccount) error {
	raw, err := NewRawToken()
	if err != nil {
		return err
	}
	if err := p.store.CreateToken(ctx, acct.ID, TokenPurposeResetPassword, HashToken(raw), time.Hour); err != nil {
		return err
	}
	link := p.cfg.PublicURL + "/reset-password?token=" + raw
	body := fmt.Sprintf("A password reset was requested for your goscape account.\r\n\r\nSet a new password here:\r\n\r\n%s\r\n\r\nThe link expires in 1 hour and can be used once. If you didn't request this, ignore this mail.\r\n", link)
	return p.mailer.Send(ctx, acct.Email, "Reset your goscape password", body)
}

func (p *portal) handleForgotForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "forgot.html", nil)
}

func (p *portal) handleForgot(w http.ResponseWriter, r *http.Request) {
	if !p.rl.Allow("mail:"+p.limitKey(r), mailLimit, mailWindow) {
		http.Error(w, "too many emails requested — try again later", http.StatusTooManyRequests)
		return
	}
	// Enumeration safety: identical response whether or not the account
	// exists, and the token mint + SMTP send happen OFF the request
	// path — a synchronous network send only on the known-email branch
	// would be a timing oracle (same attack class the login dummyPHC
	// pad closes). The goroutine uses its own context: the request's
	// dies as soon as we render below.
	if acct, err := p.store.AccountByEmail(r.Context(), r.FormValue("email")); err == nil {
		p.mailAsync(func(ctx context.Context) error {
			if !p.rl.Allow("mail:"+acct.Email, mailLimit, mailWindow) {
				return nil // the reply says nothing of it
			}
			return p.sendResetEmail(ctx, acct)
		})
	}
	p.render(w, r, "message.html", "If that email has an account, a reset link is on its way.")
}

func (p *portal) handleResetForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "reset.html", resetPageData{Token: r.URL.Query().Get("token")})
}

func (p *portal) handleReset(w http.ResponseWriter, r *http.Request) {
	token := r.FormValue("token")
	password := r.FormValue("password")
	fail := func(msg string) {
		p.render(w, r, "reset.html", resetPageData{Token: token, Error: msg})
	}
	// Validate the new password BEFORE consuming the single-use token,
	// so a policy failure doesn't burn the link.
	if password != r.FormValue("password2") {
		fail("the passwords don't match")
		return
	}
	noLink := func() { p.render(w, r, "message.html", "That reset link is invalid or expired.") }
	// The link names the account, and with it the words a guesser knows. One
	// that names none is not worth hashing a password for.
	id, err := p.store.PeekToken(r.Context(), TokenPurposeResetPassword, HashToken(token))
	if errors.Is(err, ErrNotFound) {
		noLink()
		return
	}
	var email string
	var characters []Character
	if err == nil {
		if acct, err := p.store.AccountByID(r.Context(), id); err == nil {
			email, characters = acct.Email, p.characterNames(r, id)
		}
	}
	if err := p.validPassword(password, email, characters); err != nil {
		fail(err.Error())
		return
	}
	// Hashed before the link is used up, for when there is no room for it now.
	phc, err := p.hashing.hash(r.Context(), password)
	if err != nil {
		p.notHashed(w, err)
		return
	}
	accountID, err := p.store.ResetPassword(r.Context(), HashToken(token), phc)
	if errors.Is(err, ErrNotFound) {
		noLink()
		return
	}
	if err != nil {
		p.log.Error("password not reset", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// A deletion that was asked for under the old password is stopped: this is
	// what the mail about it says to do for somebody who did not ask for it.
	kept := p.cancelDeletion(r.Context(), accountID, 0, "password reset")
	// Whoever is in the game on the old password leaves it, as every
	// portal session just did.
	p.games.end(accountID, "password reset")
	// The old password is gone, and so is every count of guesses at it.
	// This is also the owner's way out of a wait someone else's guessing
	// put the account in: the link proves the mailbox, and the network it
	// was opened from becomes one the account has logged in from.
	if err := p.store.ClearAllLoginThrottles(r.Context(), accountID); err != nil {
		p.log.Warn("login counter not cleared", slog.Any("err", err))
	}
	p.guard.seen(r.Context(), accountID, p.clientIP(r), "")
	if err := p.store.AppendAudit(r.Context(), 0, "account.password_reset", fmt.Sprintf("account:%d", accountID), "self-service"); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	if acct, err := p.store.AccountByID(r.Context(), accountID); err == nil {
		p.tellOwner(r, acct, "Your password was reset with a link mailed to this address.")
	}
	msg := "Password changed. Log in with your new password."
	if kept {
		msg += " Your account was going to be deleted; that is stopped."
	}
	http.Redirect(w, r, "/login?msg="+url.QueryEscape(msg), http.StatusFound)
}
