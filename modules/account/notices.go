package account

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Mail that tells an account's owner what happened to it, sent after the
// fact. An owner who did it reads it and shrugs; an owner whose account
// somebody else is in learns of it here, and of the way to throw them out.

const (
	noticeLimit  = 20
	noticeWindow = time.Hour
)

const noticeSubject = "A change to your goscape account"

func noticeTime(t time.Time) string { return t.UTC().Format("2 January 2006, 15:04 UTC") }

// noticeTail is what to do when it was not the owner.
func (p *portal) noticeTail() string {
	return fmt.Sprintf("If it was you, there is nothing to do.\r\n\r\n"+
		"If it was not you, somebody else is in your account. Set a new password now, which logs everybody out, the game included:\r\n\r\n%s/forgot-password\r\n", p.cfg.PublicURL)
}

// notify mails the owner, off the request path and within a limit of its own:
// the one that other mail to the address shares can be used up by anybody.
func (p *portal) notify(accountID int64, email, subject, body string) {
	if !p.rl.Allow(fmt.Sprintf("notice:%d", accountID), noticeLimit, noticeWindow) {
		return
	}
	p.mailAsync(func(ctx context.Context) error { return p.mailer.Send(ctx, email, subject, body) })
}

// tellOwner tells the owner about a change made to the account by the request
// r, which may be an admin's.
func (p *portal) tellOwner(r *http.Request, acct *PortalAccount, what string) {
	if by := ctxAccount(r); by != nil && by.ID != acct.ID {
		p.tellByStaff(acct, what)
		return
	}
	p.notify(acct.ID, acct.Email, noticeSubject, fmt.Sprintf("%s\r\n\r\nFrom the address %s, with %s, on %s.\r\n\r\n%s",
		what, p.clientIP(r), describeBrowser(r.UserAgent()), noticeTime(p.now()), p.noticeTail()))
}

// tellByStaff tells the owner about a change that staff of the server made.
func (p *portal) tellByStaff(acct *PortalAccount, what string) {
	p.notify(acct.ID, acct.Email, noticeSubject, what+"\r\n\r\nAn administrator of this server did it.\r\n")
}

// notifyNewPlace tells the owner about a login from a network the account has
// not been logged in to from before. The guard calls it, for the website's
// logins and the game's; not for an account's first one.
func (p *portal) notifyNewPlace(accountID int64, via, remoteAddr string) {
	p.mailAsync(func(ctx context.Context) error {
		acct, err := p.store.AccountByID(ctx, accountID)
		if err != nil {
			return err
		}
		where := "the website"
		if via == viaGame {
			where = "the game"
		}
		p.notify(acct.ID, acct.Email, "A login to your goscape account from a new place", fmt.Sprintf(
			"Somebody logged in to %s with your goscape account, from a place it has not been used from before.\r\n\r\nAddress: %s\r\nTime: %s\r\n\r\n%s",
			where, displayAddr(remoteAddr), noticeTime(p.now()), p.noticeTail()))
		return nil
	})
}
