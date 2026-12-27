package account

import (
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The browsers an account is logged in to the website with: the list under
// Settings, and ending one or all the others.
//
// Neither asks for the password. The worst somebody holding a stolen session
// can do with them is make the owner log in again, and the owner should not
// have to look a password up to end the one on a machine they no longer have.
// Characters in the game stay in it, unless the owner asks for that too: the
// password that let them in has not changed.

// sessionRow is a session as the page shows it.
type sessionRow struct {
	WebSession
	Browser string
}

// sessionRows returns the account's sessions for the page, and whether there
// is one besides the session asking.
func (p *portal) sessionRows(r *http.Request, accountID int64) (rows []sessionRow, others bool) {
	var current string
	if c, err := r.Cookie(sessionCookieName); err == nil {
		current = HashToken(c.Value)
	}
	list, err := p.store.Sessions(r.Context(), accountID, current, p.cfg.Session)
	if err != nil {
		p.log.Warn("sessions not read", slog.Any("err", err))
	}
	for _, s := range list {
		rows = append(rows, sessionRow{WebSession: s, Browser: describeBrowser(s.UserAgent)})
		others = others || !s.Current
	}
	return rows, others
}

// handleSessionEnd logs one browser of the account out.
func (p *portal) handleSessionEnd(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	id, err := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "no such login", http.StatusBadRequest)
		return
	}
	found, err := p.store.DeleteSessionByID(r.Context(), acct.ID, id)
	if err != nil {
		p.log.Error("session not ended", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if found {
		p.auditSelf(r, acct, "account.session_end")
	}
	p.sessionsDone(w, r, "That browser is logged out.")
}

// handleSessionEndOthers logs every browser of the account out but this one.
func (p *portal) handleSessionEndOthers(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	c, err := r.Cookie(sessionCookieName) // there: authed() let the request in on it
	if err == nil {
		err = p.store.DeleteAccountSessionsExcept(r.Context(), acct.ID, HashToken(c.Value))
	}
	if err != nil {
		p.log.Error("other sessions not ended", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.auditSelf(r, acct, "account.session_end_others")
	p.sessionsDone(w, r, "Every other browser is logged out.")
}

// handleSessionEndAll is handleSessionEndOthers and the game as well: every
// character of the account leaves it.
func (p *portal) handleSessionEndAll(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	c, err := r.Cookie(sessionCookieName)
	if err == nil {
		err = p.store.DeleteAccountSessionsExcept(r.Context(), acct.ID, HashToken(c.Value))
	}
	if err != nil {
		p.log.Error("other sessions not ended", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	p.games.end(acct.ID, "logged out everywhere")
	p.auditSelf(r, acct, "account.session_end_all")
	p.sessionsDone(w, r, "Every other browser is logged out, and your characters are being logged out of the game.")
}

func (p *portal) sessionsDone(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/settings/password?msg="+url.QueryEscape(msg), http.StatusFound)
}

// describeBrowser names the browser and the system in a User-Agent header,
// roughly: enough to tell one's phone from one's desktop. The header is
// whatever the client says it is, so this is a label and never a check.
func describeBrowser(ua string) string {
	// The order matters: nearly every browser also says it is Chrome or
	// Safari, and an iPhone says it is like Mac OS X.
	first := func(marks ...string) string {
		for i := 0; i < len(marks); i += 2 {
			if strings.Contains(ua, marks[i]) {
				return marks[i+1]
			}
		}
		return ""
	}
	browser := first("Edg", "Edge", "OPR/", "Opera", "SamsungBrowser/", "Samsung Internet", "Vivaldi/", "Vivaldi",
		"Firefox/", "Firefox", "FxiOS/", "Firefox", "CriOS/", "Chrome", "Chrome/", "Chrome", "Safari/", "Safari")
	system := first("iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Windows", "Windows",
		"CrOS", "ChromeOS", "Mac OS X", "macOS", "Linux", "Linux")
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "" || system != "":
		return browser + system
	default:
		return "Unknown browser"
	}
}
