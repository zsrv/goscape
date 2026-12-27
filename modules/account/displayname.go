package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// The name an account goes by outside the game: on the website and in
// software that shares the login (oidc.go). The owner picks it from the names
// of the account's characters, and nothing else can be a name there. That is
// what makes it worth something: nobody can call themselves what somebody
// else is called in the game.

// DisplayName returns the character whose name the account goes by, or
// ErrNotFound when its owner has not picked one.
func (s *Store) DisplayName(ctx context.Context, accountID int64) (*Character, error) {
	var ch Character
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT pc.id, pc.account_id, pc.game_account_id, pc.username, pc.created_at
		 FROM portal_display_name d
		 JOIN portal_character pc ON pc.id = d.character_id AND pc.account_id = d.account_id
		 WHERE d.account_id = ?`), accountID).
		Scan(&ch.ID, &ch.AccountID, &ch.GameAccountID, &ch.Username, &ch.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account: display name: %w", err)
	}
	return &ch, nil
}

// SetDisplayName has the account go by the name of one of its characters.
// ErrNotFound when the character is not the account's.
func (s *Store) SetDisplayName(ctx context.Context, accountID, characterID int64, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.db.Rebind(
			`DELETE FROM portal_display_name WHERE account_id = ?`), accountID); err != nil {
			return fmt.Errorf("account: set display name: %w", err)
		}
		res, err := tx.ExecContext(ctx, s.db.Rebind(
			`INSERT INTO portal_display_name (account_id, character_id, chosen_at)
			 SELECT account_id, id, ? FROM portal_character WHERE account_id = ? AND id = ?`),
			now.UTC(), accountID, characterID)
		if err != nil {
			return fmt.Errorf("account: set display name: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound // rolls the DELETE back: the old name stays
		}
		return nil
	})
}

// shownName is a character's name as people read it: "mod_ash" is "Mod Ash".
func shownName(username string) string { return jstring.ToDisplayName(username) }

// nameChoice is one character in a list to pick a display name from.
type nameChoice struct {
	ID       int64
	Name     string
	Selected bool
}

// nameChoices lists the account's characters to pick a name from, and the
// name picked before, "" when there is none. With none picked the first
// character is the one selected.
func (p *portal) nameChoices(ctx context.Context, accountID int64) (choices []nameChoice, current string, err error) {
	chars, err := p.store.CharactersByAccount(ctx, accountID)
	if err != nil {
		return nil, "", err
	}
	picked, err := p.store.DisplayName(ctx, accountID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, "", err
	}
	for i, c := range chars {
		n := nameChoice{ID: c.ID, Name: shownName(c.Username), Selected: i == 0}
		if picked != nil {
			n.Selected = c.ID == picked.ID
		}
		choices = append(choices, n)
	}
	if picked != nil {
		current = shownName(picked.Username)
	}
	return choices, current, nil
}

// pickDisplayName carries out a form's choice (field "name", a character's
// id). It answers the request itself when it returns false, with fail when
// there is something to say on the page.
func (p *portal) pickDisplayName(w http.ResponseWriter, r *http.Request, fail func(msg string)) bool {
	acct := ctxAccount(r)
	id, err := strconv.ParseInt(r.FormValue("name"), 10, 64)
	if err != nil {
		fail("pick one of your characters")
		return false
	}
	before, err := p.store.DisplayName(r.Context(), acct.ID)
	if err == nil && before.ID == id {
		return true
	}
	err = p.store.SetDisplayName(r.Context(), acct.ID, id, p.now())
	if errors.Is(err, ErrNotFound) {
		fail("pick one of your characters")
		return false
	}
	if err != nil {
		p.log.Error("display name not set", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return false
	}
	p.auditSelf(r, acct, "account.display_name")
	return true
}

// handleSettingsName asks for nothing but the session: the choice is among
// the owner's own names, and it can be changed back.
func (p *portal) handleSettingsName(w http.ResponseWriter, r *http.Request) {
	if !p.pickDisplayName(w, r, func(msg string) { p.renderSettings(w, r, msg, "") }) {
		return
	}
	p.renderSettings(w, r, "", "That is the name you go by now. Sites that share this login show it the next time you log in to them.")
}
