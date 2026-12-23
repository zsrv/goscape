package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
)

// The website's side of approving where game logins come from: the mail a
// refused login sends, the dashboard's list and its buttons, and the mailed
// link. The check itself is addressGate (gameaddress.go).

const approveLoginInvalidMsg = "That approval link is invalid or expired. Log in to the game again to get a new one."

// gameLoginsData is the dashboard's "Game logins" section.
type gameLoginsData struct {
	Held      bool // the account's game logins are held for approval at all
	TwoFactor bool // requests are approved here (true) or by the mailed link (false)
	Pending   []LoginApproval
	Trusted   []TrustedNetwork
}

func (p *portal) gameLogins(ctx context.Context, accountID int64) gameLoginsData {
	held, twoFactor, err := p.gate.applies(ctx, accountID)
	if err != nil || !held {
		if err != nil {
			p.log.Warn("game login state not read", slog.Any("err", err))
		}
		return gameLoginsData{}
	}
	now := p.gate.now().UTC()
	d := gameLoginsData{Held: true, TwoFactor: twoFactor}
	if d.Pending, err = p.store.LoginApprovals(ctx, accountID, now); err != nil {
		p.log.Warn("login approvals not read", slog.Any("err", err))
	}
	if d.Trusted, err = p.store.TrustedNetworks(ctx, accountID, now, p.cfg.GameLogin.TrustTTL); err != nil {
		p.log.Warn("trusted networks not read", slog.Any("err", err))
	}
	return d
}

// notifyLoginApproval tells the owner that a game login is waiting. The
// address gate calls it once per request it opens.
func (p *portal) notifyLoginApproval(n approvalNotice) {
	p.mailAsync(func(ctx context.Context) error {
		acct, err := p.store.AccountByID(ctx, n.AccountID)
		if err != nil {
			return err
		}
		// Its own limit, not the one all other mail to the address shares:
		// that one anybody can use up from the forgot-password form, and a
		// player whose mail is held back cannot approve their own login.
		// This one takes the password to use up.
		if !p.rl.allow(fmt.Sprintf("loginapproval:%d", n.AccountID), mailLimit, mailWindow) {
			return nil
		}
		head := fmt.Sprintf("Somebody logged in to the game as %s with your password, from a place this account has not been approved for.\r\n\r\n"+
			"Address: %s\r\n\r\nThe login was refused.\r\n\r\n", n.Character, n.Address)
		tail := fmt.Sprintf("\r\nIf it was not you, somebody knows your password. Set a new one now:\r\n\r\n%s/forgot-password\r\n", p.cfg.PublicURL)
		var how string
		if n.TwoFactor {
			how = fmt.Sprintf("If it was you, log in here and approve it on your dashboard:\r\n\r\n%s/login\r\n\r\n"+
				"Logging in from that same place approves it by itself. Then log in to the game again.\r\n", p.cfg.PublicURL)
		} else {
			raw, err := NewRawToken()
			if err != nil {
				return err
			}
			if err := p.store.SetLoginApprovalToken(ctx, n.AccountID, n.Network, HashToken(raw)); err != nil {
				return err
			}
			how = fmt.Sprintf("If it was you, approve it by opening:\r\n\r\n%s/approve-login?token=%s\r\n\r\n"+
				"The link is good for %s. Then log in to the game again.\r\n", p.cfg.PublicURL, raw, p.cfg.GameLogin.ApprovalTTL)
		}
		return p.mailer.Send(acct.Email, "A game login to your goscape account is waiting for you", head+how+tail)
	})
}

func (p *portal) gameLoginDone(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/dashboard?msg="+url.QueryEscape(msg), http.StatusFound)
}

// handleGameLoginApprove approves a waiting game login from the dashboard.
// Only an account with two-factor login can: its session is proof of the
// second factor. A password-only session approving a game login would be
// the password approving itself.
func (p *portal) handleGameLoginApprove(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	network := r.FormValue("network")
	_, twoFactor, err := p.gate.applies(r.Context(), acct.ID)
	if err != nil {
		p.log.Error("game login state not read", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !twoFactor {
		http.Error(w, "this account approves game logins by the link in its mail", http.StatusForbidden)
		return
	}
	now := p.gate.now().UTC()
	req, err := p.store.LoginApproval(r.Context(), acct.ID, network, now)
	if errors.Is(err, ErrNotFound) {
		p.gameLoginDone(w, r, "That game login is no longer waiting. Log in to the game again.")
		return
	}
	if err != nil {
		p.log.Error("login approval not read", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.TrustNetwork(r.Context(), acct.ID, req.Network, trustViaDashboard, now); err != nil {
		p.log.Error("network not trusted", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditGameLogin(r, acct.ID, acct.ID, "game_login.approve", "network="+req.Network+"; address="+req.Address+"; via="+trustViaDashboard)
	p.gameLoginDone(w, r, "Approved. Log in to the game again.")
}

// handleGameLoginRefuse drops a waiting game login. Any session may: it
// only ever makes the account harder to get into.
func (p *portal) handleGameLoginRefuse(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	network := r.FormValue("network")
	found, err := p.store.DeleteLoginApproval(r.Context(), acct.ID, network)
	if err != nil {
		p.log.Error("login approval not deleted", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if found {
		p.auditGameLogin(r, acct.ID, acct.ID, "game_login.refuse", "network="+network)
	}
	p.gameLoginDone(w, r, "Refused. If that login was not yours, change your password.")
}

// handleGameLoginForget ends the trust in a network. Any session may, for
// the same reason.
func (p *portal) handleGameLoginForget(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	network := r.FormValue("network")
	found, err := p.store.ForgetTrustedNetwork(r.Context(), acct.ID, network)
	if err != nil {
		p.log.Error("trusted network not forgotten", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if found {
		p.auditGameLogin(r, acct.ID, acct.ID, "game_login.forget", "network="+network)
	}
	p.gameLoginDone(w, r, "Forgotten. A game login from there will ask for approval again.")
}

func (p *portal) auditGameLogin(r *http.Request, actor, accountID int64, action, details string) {
	if err := p.store.AppendAudit(r.Context(), actor, action, accountTarget(accountID), details+"; ip="+p.clientIP(r)); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
}

// approveLoginPage is what approve_login.html shows.
type approveLoginPage struct {
	Token     string
	Character string
	Address   string
}

// handleApproveLoginForm shows what the mailed link is for, and a button.
// The GET approves nothing: mail scanners open links.
func (p *portal) handleApproveLoginForm(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	_, req, ok := p.mailedApproval(w, r, raw)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p.render(w, r, "approve_login.html", approveLoginPage{Token: raw, Character: req.Character, Address: req.Address})
}

// handleApproveLogin approves the game login a mailed link is for.
func (p *portal) handleApproveLogin(w http.ResponseWriter, r *http.Request) {
	accountID, req, ok := p.mailedApproval(w, r, r.FormValue("token"))
	if !ok {
		return
	}
	if err := p.store.TrustNetwork(r.Context(), accountID, req.Network, trustViaEmail, p.gate.now().UTC()); err != nil {
		p.log.Error("network not trusted", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditGameLogin(r, 0, accountID, "game_login.approve", "network="+req.Network+"; address="+req.Address+"; via="+trustViaEmail)
	p.render(w, r, "message.html", "Approved. Log in to the game again.")
}

// mailedApproval resolves a mailed link to its request. It answers the
// visitor itself, and returns ok false, when the link is no good. A link
// mailed to an account that has since turned two-factor login on is no good
// either: such an account approves on the website.
func (p *portal) mailedApproval(w http.ResponseWriter, r *http.Request, raw string) (int64, *LoginApproval, bool) {
	if raw == "" {
		p.render(w, r, "message.html", approveLoginInvalidMsg)
		return 0, nil, false
	}
	accountID, req, err := p.store.LoginApprovalByToken(r.Context(), HashToken(raw), p.gate.now().UTC())
	if errors.Is(err, ErrNotFound) {
		p.render(w, r, "message.html", approveLoginInvalidMsg)
		return 0, nil, false
	}
	if err != nil {
		p.log.Error("login approval not read", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return 0, nil, false
	}
	held, twoFactor, err := p.gate.applies(r.Context(), accountID)
	if err != nil {
		p.log.Error("game login state not read", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return 0, nil, false
	}
	if !held || twoFactor {
		p.render(w, r, "message.html", approveLoginInvalidMsg)
		return 0, nil, false
	}
	return accountID, req, true
}
