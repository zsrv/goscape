package account

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const oauthStateCookie = "goscape_oauth_state"

func (p *portal) discordRedirectURI() string {
	return p.cfg.PublicURL + "/oauth/discord/callback"
}

// handleLinkDiscord starts the OAuth dance: random state bound to the
// browser via a short-lived cookie, then redirect to Discord.
func (p *portal) handleLinkDiscord(w http.ResponseWriter, r *http.Request) {
	if !p.disc.configured() {
		http.NotFound(w, r)
		return
	}
	state, err := NewRawToken()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: oauthStateCookie, Value: state, Path: "/oauth/",
		MaxAge: int((10 * time.Minute) / time.Second), HttpOnly: true,
		Secure: strings.HasPrefix(p.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, p.disc.authorizeURL(state, p.discordRedirectURI()), http.StatusFound)
}

func (p *portal) handleDiscordCallback(w http.ResponseWriter, r *http.Request) {
	if !p.disc.configured() {
		http.NotFound(w, r)
		return
	}
	acct := ctxAccount(r)
	c, err := r.Cookie(oauthStateCookie)
	if err != nil || c.Value == "" || r.URL.Query().Get("state") != c.Value {
		http.Error(w, "oauth state mismatch — restart the linking flow", http.StatusForbidden)
		return
	}
	// One-shot state: clear immediately.
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Value: "", Path: "/oauth/", MaxAge: -1})

	code := r.URL.Query().Get("code")
	if code == "" {
		// Player denied the authorization on Discord's side.
		http.Redirect(w, r, "/dashboard?msg=Discord+linking+was+cancelled", http.StatusFound)
		return
	}
	token, err := p.disc.exchangeCode(r.Context(), code, p.discordRedirectURI())
	if err != nil {
		p.log.Warn("discord exchange failed", slog.Any("err", err))
		http.Redirect(w, r, "/dashboard?msg=Discord+linking+failed+—+try+again", http.StatusFound)
		return
	}
	discordID, discordName, err := p.disc.identify(r.Context(), token)
	if err != nil {
		p.log.Warn("discord identify failed", slog.Any("err", err))
		http.Redirect(w, r, "/dashboard?msg=Discord+linking+failed+—+try+again", http.StatusFound)
		return
	}
	err = p.store.LinkIdentity(r.Context(), acct.ID, "discord", discordID, discordName)
	switch {
	case errors.Is(err, ErrIdentityTaken):
		http.Redirect(w, r, "/dashboard?msg=That+Discord+account+is+already+linked+to+a+different+account", http.StatusFound)
		return
	case errors.Is(err, ErrIdentityBurned):
		http.Redirect(w, r, "/dashboard?msg="+url.QueryEscape("That Discord account belonged to an account here that was deleted, and cannot be linked again. An admin can release it."), http.StatusFound)
		return
	case errors.Is(err, ErrAlreadyLinked):
		http.Redirect(w, r, "/dashboard?msg=Your+account+already+has+a+linked+Discord", http.StatusFound)
		return
	case err != nil:
		p.log.Error("link identity failed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.AppendAudit(r.Context(), acct.ID, "identity.link",
		fmt.Sprintf("account:%d", acct.ID), "discord:"+discordID); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	p.tellOwner(r, acct, "A Discord account was linked to your account: "+discordName+".")
	http.Redirect(w, r, "/dashboard?msg=Discord+linked", http.StatusFound)
}

type dashboardData struct {
	Characters        []Character
	Identities        []Identity
	Gate              gateResult
	EmailVouches      bool // a verified address is enough to create characters here
	CharacterLimit    int
	DiscordConfigured bool
	GameLogins        gameLoginsData
	DeletionDue       string   // when the account is deleted, "" when nobody asked
	DisplayName       string   // the name the account goes by, "" when none is picked
	CanRename         bool     // owners can rename their characters
	StaffHeld         []string // staff characters that need two-factor login to log in to the game
}

func (p *portal) handleDashboard(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	chars, err := p.store.CharactersByAccount(r.Context(), acct.ID)
	if err != nil {
		p.log.Error("dashboard characters", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	ids, err := p.store.IdentitiesByAccount(r.Context(), acct.ID)
	if err != nil {
		p.log.Error("dashboard identities", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	gate, err := p.creationGate(r.Context(), acct)
	if err != nil {
		p.log.Error("dashboard gate", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	_, name, err := p.nameChoices(r.Context(), acct.ID)
	if err != nil {
		p.log.Warn("display name not read", slog.Any("err", err))
	}
	p.render(w, r, "dashboard.html", dashboardData{
		Characters:        chars,
		Identities:        ids,
		Gate:              gate,
		EmailVouches:      slices.Contains(p.cfg.Gate.Providers, gateEmail),
		CharacterLimit:    p.cfg.CharacterLimit,
		DiscordConfigured: p.disc.configured(),
		GameLogins:        p.gameLogins(r.Context(), acct.ID),
		DeletionDue:       p.deletionDue(r.Context(), acct.ID),
		DisplayName:       name,
		CanRename:         p.cfg.Rename.Every > 0,
		StaffHeld:         p.staffWithoutTwoFactor(r.Context(), acct.ID),
	})
}

func (p *portal) handleCharacterForm(w http.ResponseWriter, r *http.Request) {
	p.render(w, r, "character_new.html", nil)
}

// handleCharacterCreate is the gate choke point (spec: single place).
func (p *portal) handleCharacterCreate(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	fail := func(msg string) { p.render(w, r, "character_new.html", msg) }
	gate, err := p.creationGate(r.Context(), acct)
	if err != nil {
		p.log.Error("creation gate", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if gate.Why != "" {
		fail(gate.Why)
		return
	}
	name, err := NormalizeCharacterName(r.FormValue("name"))
	if err != nil {
		fail(err.Error())
		return
	}
	if gate.ViaEmail {
		mine, err := p.store.ClaimMailbox(r.Context(), acct.ID, acct.Email, p.now())
		if err != nil {
			p.log.Error("claim mailbox", slog.Any("err", err))
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !mine { // another account of the same mailbox was faster
			fail("your mailbox already belongs to another account here, and it can vouch for only one")
			return
		}
	}
	ch, err := p.store.CreateCharacter(r.Context(), acct.ID, name, p.cfg.CharacterLimit)
	switch {
	case errors.Is(err, ErrNameTaken):
		fail("that name is already taken")
		return
	case errors.Is(err, ErrCharacterLimit):
		fail(fmt.Sprintf("you've reached the character limit (%d)", p.cfg.CharacterLimit))
		return
	case err != nil:
		p.log.Error("create character", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.AppendAudit(r.Context(), acct.ID, "character.create",
		fmt.Sprintf("account:%d", acct.ID), "name="+ch.Username); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	p.goOn(w, r, p.returnOr(r, "/dashboard?msg="+url.QueryEscape("Character "+ch.Username+" created. Log into the game with that name and your account password.")))
}

// characterNames are the account's characters for the password check, which
// goes on without them when they cannot be read.
func (p *portal) characterNames(r *http.Request, accountID int64) []Character {
	chars, err := p.store.CharactersByAccount(r.Context(), accountID)
	if err != nil {
		p.log.Warn("characters not read for the password check", slog.Any("err", err))
	}
	return chars
}

func (p *portal) handleSettingsForm(w http.ResponseWriter, r *http.Request) {
	p.renderSettings(w, r, "", "")
}

func (p *portal) handleSettingsPassword(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	fail := func(msg string) { p.renderSettings(w, r, msg, "") }
	if msg := p.currentPassword(r, acct); msg != "" {
		fail(msg)
		return
	}
	newPW := r.FormValue("password")
	if newPW != r.FormValue("password2") {
		fail("the new passwords don't match")
		return
	}
	if err := p.validPassword(newPW, acct.Email, p.characterNames(r, acct.ID)); err != nil {
		fail(err.Error())
		return
	}
	phc, err := HashPassword(newPW, p.cfg.Argon2)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.SetPasswordHash(r.Context(), acct.ID, phc); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.DeleteAccountSessions(r.Context(), acct.ID); err != nil {
		p.log.Warn("session sweep failed", slog.Any("err", err))
	}
	// A change of address that was asked for under the old password and
	// not confirmed yet is dropped with it.
	if err := p.store.CancelEmailChange(r.Context(), acct.ID); err != nil {
		p.log.Warn("pending email change not cancelled", slog.Any("err", err))
	}
	// Game logins that wait for approval were made with the old password.
	if err := p.store.DeleteLoginApprovals(r.Context(), acct.ID); err != nil {
		p.log.Warn("waiting game logins not dropped", slog.Any("err", err))
	}
	// The password is also the game password: characters that are in the
	// game on the old one leave it, like the portal sessions above.
	p.games.end(acct.ID, "password changed")
	if err := p.store.AppendAudit(r.Context(), acct.ID, "account.password_change",
		fmt.Sprintf("account:%d", acct.ID), ""); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	p.tellOwner(r, acct, "Your password was changed.")
	p.clearSessionCookie(w)
	http.Redirect(w, r, "/login?msg="+url.QueryEscape("Password changed - log in again (this is also your game password)"), http.StatusFound)
}
