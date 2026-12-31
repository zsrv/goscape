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

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/feed"
)

// Giving a character another name.
//
// An admin can, always. The owner can where account.rename.by_owner says so,
// which is off unless an operator turns it on: in the game of these revisions
// nobody could change their character's name. They do it under Settings, with
// the password (and the second factor where the account has one), since the name
// is what they log in to the game with. A staff character, whose name people
// trust, is an admin's to rename either way. What a name is, who can have it
// and what goes with it is pkg/charname's; here is who may ask, and how often.

// RenameConfig says whether owners can rename their characters, and what holds
// for a name that was given up.
type RenameConfig struct {
	// ByOwner lets owners rename their characters. Admins can without it.
	ByOwner bool `yaml:"by_owner"`
	// Every is how long after a character was renamed its owner can rename it
	// again.
	Every time.Duration `yaml:"every"`
	// Hold is how long nobody else can have the name that a character gave up.
	Hold time.Duration `yaml:"hold"`
}

func (c RenameConfig) validate() error {
	if c.Every < 24*time.Hour {
		return fmt.Errorf("account: rename.every must be at least 24h (rename.by_owner says whether owners can rename their characters), got %v", c.Every)
	}
	// What a world has yet to deliver goes by the old name (charname.Find).
	if c.Hold < 24*time.Hour {
		return fmt.Errorf("account: rename.hold must be at least 24h, got %v", c.Hold)
	}
	return nil
}

// errNotNow is why a character cannot be renamed by its owner now, in words
// for the owner.
type errNotNow string

func (e errNotNow) Error() string { return string(e) }

// renameStanding says why its owner cannot rename the character with that game
// account now, in words for the owner; "" when they can.
func (s *Store) renameStanding(ctx context.Context, q rowQuerier, gameID int64, every time.Duration, now time.Time) (why string, err error) {
	var staff, in int
	var banned, muted, last sql.NullTime
	if err := q.QueryRowContext(ctx, s.db.Rebind(`SELECT staff_mod_level, banned_until, muted_until,
		(SELECT COUNT(*) FROM account_login l WHERE l.account_id = account.id AND l.logged_in = 1) FROM account WHERE id = ?`), gameID).
		Scan(&staff, &banned, &muted, &in); err != nil {
		return "", fmt.Errorf("account: rename: %w", err)
	}
	err = q.QueryRowContext(ctx, s.db.Rebind(`SELECT given_up_at FROM former_name WHERE account_id = ? ORDER BY given_up_at DESC LIMIT 1`), gameID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("account: rename: %w", err)
	}
	switch next := last.Time.Add(every); {
	case staff > 0:
		return "a staff character is renamed by an administrator", nil
	case banned.Valid && banned.Time.After(now), muted.Valid && muted.Time.After(now):
		return "it keeps its name while it is banned or muted", nil
	case last.Valid && next.After(now):
		return "it was renamed lately, and can be again on " + next.UTC().Format("2 January 2006"), nil
	case in > 0:
		return "it is in the game: log out there first", nil
	}
	return "", nil
}

// rowQuerier is the database or a transaction.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// renaming is one character's change of name.
type renaming struct {
	AccountID   int64
	CharacterID int64
	Name        string // normalized
	// Every holds the owner to the rules for owners (renameStanding). 0: an
	// admin does it, and may.
	Every time.Duration
	// Try is to find out whether it can be done, and not to do it.
	Try bool
	// HeldUntil is how long the old name is held for the character. The zero
	// time: for good, and not for the character either.
	HeldUntil time.Time
}

// RenameCharacter gives a character of the account another name and returns the
// one it had. ErrNotFound when the character is not the account's,
// ErrNameTaken when the name is another's, charname.ErrInGame while it is in
// the game, and errNotNow when its owner has to wait.
func (s *Store) RenameCharacter(ctx context.Context, r renaming, now time.Time) (old string, err error) {
	now = now.UTC()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		// First, as in CreateCharacter: of two changes to the account's
		// characters one waits for the other.
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE portal_account SET updated_at = ? WHERE id = ?`), now, r.AccountID); err != nil {
			return fmt.Errorf("account: rename: %w", err)
		}
		var game int64
		err := tx.QueryRowContext(ctx, s.db.Rebind(`SELECT game_account_id FROM portal_character WHERE account_id = ? AND id = ?`), r.AccountID, r.CharacterID).Scan(&game)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("account: rename: %w", err)
		}
		if r.Every > 0 {
			if why, err := s.renameStanding(ctx, tx, game, r.Every, now); err != nil {
				return err
			} else if why != "" {
				return errNotNow(why)
			}
		}
		// Before the row is changed: whoever writes to the feed about this
		// character takes the feed first and the row then.
		if err := feed.Renamed(ctx, s.db, tx, game, now); err != nil {
			return err
		}
		old, err = charname.Rename(ctx, s.db, tx, game, r.Name, now, r.HeldUntil)
		if errors.Is(err, charname.ErrTaken) {
			return ErrNameTaken
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE portal_character SET username = ? WHERE id = ?`), r.Name, r.CharacterID); err != nil {
			return fmt.Errorf("account: rename: %w", err)
		}
		// Bans and mutes given in the game are in the log by the character's
		// name. They stay with the character, not with the name.
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE portal_audit_log SET target = ? WHERE target = ?`), characterTarget(r.Name), characterTarget(old)); err != nil {
			return fmt.Errorf("account: rename: audit log: %w", err)
		}
		if r.Try {
			return errTried
		}
		return nil
	})
	if errors.Is(err, errTried) {
		err = nil
	}
	return old, err
}

// errTried undoes what was only tried.
var errTried = errors.New("account: only tried")

func characterTarget(username string) string { return "character:" + username }

// formerName is a name that a character had.
type formerName struct {
	Name      string
	GivenUpAt time.Time
	HeldUntil sql.NullTime // not valid: nobody can have it again
}

// FormerNames lists the names that a character had, the latest first.
func (s *Store) FormerNames(ctx context.Context, gameID int64) ([]formerName, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(`SELECT name, given_up_at, held_until FROM former_name WHERE account_id = ? ORDER BY given_up_at DESC, id DESC`), gameID)
	if err != nil {
		return nil, fmt.Errorf("account: former names: %w", err)
	}
	defer rows.Close()
	var out []formerName
	for rows.Next() {
		var f formerName
		if err := rows.Scan(&f.Name, &f.GivenUpAt, &f.HeldUntil); err != nil {
			return nil, fmt.Errorf("account: former names: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// renamePage is what the settings page says about renaming.
type renamePage struct {
	Can         []nameChoice // the characters that can be renamed now
	Cannot      []cannotRename
	Every, Hold string
}

type cannotRename struct{ Name, Why string }

// renames is nil where owners cannot rename their characters, and for an
// account without any.
func (p *portal) renames(ctx context.Context, accountID int64) *renamePage {
	cfg := p.cfg.Rename
	if !cfg.ByOwner {
		return nil
	}
	chars, err := p.store.CharactersByAccount(ctx, accountID)
	if err != nil || len(chars) == 0 {
		if err != nil {
			p.log.Warn("characters to rename not read", slog.Any("err", err))
		}
		return nil
	}
	page := &renamePage{Every: inWords(cfg.Every), Hold: inWords(cfg.Hold)}
	for _, c := range chars {
		why, err := p.store.renameStanding(ctx, p.store.db, c.GameAccountID, cfg.Every, p.now())
		if err != nil {
			p.log.Warn("characters to rename not read", slog.Any("err", err))
			return nil
		}
		if why != "" {
			page.Cannot = append(page.Cannot, cannotRename{shownName(c.Username), why})
			continue
		}
		page.Can = append(page.Can, nameChoice{ID: c.ID, Name: shownName(c.Username)})
	}
	return page
}

func (p *portal) handleSettingsRename(w http.ResponseWriter, r *http.Request) {
	if !p.cfg.Rename.ByOwner {
		http.NotFound(w, r)
		return
	}
	acct := ctxAccount(r)
	fail := func(msg string) { p.renderSettings(w, r, msg, "") }
	id, err := strconv.ParseInt(r.FormValue("character"), 10, 64)
	if err != nil {
		fail("pick one of your characters")
		return
	}
	name, err := NormalizeCharacterName(r.FormValue("name"))
	if err != nil {
		fail(err.Error())
		return
	}
	now := p.now()
	c := renaming{AccountID: acct.ID, CharacterID: id, Name: name, Every: p.cfg.Rename.Every, HeldUntil: now.Add(p.cfg.Rename.Hold), Try: true}
	// What stands in the way is said before the code is looked at, which is
	// good only once.
	old, err := p.store.RenameCharacter(r.Context(), c, now)
	if err == nil {
		if !p.ownerConfirms(w, r, fail) {
			return
		}
		c.Try = false
		old, err = p.store.RenameCharacter(r.Context(), c, now)
	}
	if msg := renameRefused(err); msg != "" {
		fail(msg)
		return
	}
	if err != nil {
		p.log.Error("character not renamed", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := p.store.AppendAudit(r.Context(), acct.ID, "character.rename", accountTarget(acct.ID),
		fmt.Sprintf("%s to %s, ip=%s", old, name, p.clientIP(r))); err != nil {
		p.log.Warn("audit failed", slog.Any("err", err))
	}
	p.tellOwner(r, acct, renamedNotice(old, name))
	p.renderSettings(w, r, "", fmt.Sprintf("%s is called %s from now on. Log in to the game with that name.", shownName(old), shownName(name)))
}

// renameRefused is what to tell somebody whose renaming came to nothing for a
// reason they can do something about, "" for any other error and for none.
func renameRefused(err error) string {
	why, notNow := errors.AsType[errNotNow](err)
	switch {
	case notNow:
		return "that character cannot be renamed now: " + string(why)
	case errors.Is(err, ErrNotFound):
		return "pick one of your characters"
	case errors.Is(err, ErrNameTaken):
		return "that name is already taken"
	case errors.Is(err, charname.ErrInGame):
		return "that character is in the game: log out there first"
	case errors.Is(err, charname.ErrSame):
		return "that is its name already"
	}
	return ""
}

func renamedNotice(old, name string) string {
	return fmt.Sprintf("Your character %s is called %s from now on. Log in to the game with that name.", shownName(old), shownName(name))
}

// adminRename is for what an owner cannot do or should have: a staff
// character's name, one that nobody should have to read. An owner's waits do
// not count for it.
func (p *portal) adminRename(r *http.Request, target *PortalAccount) (details string, err error) {
	id, err := strconv.ParseInt(r.FormValue("character"), 10, 64)
	if err != nil {
		return "", errNotDone("pick a character")
	}
	_, details, err = p.renameByAdmin(r.Context(), target, id, r.FormValue("name"), r.FormValue("block") == "on",
		func(what string) { p.tellOwner(r, target, what) })
	return details, err
}

// renameByAdmin renames a character (its portal_character row) of an account,
// tells the owner and says what to put on record. A reason why it cannot be
// done is an errNotDone.
func (p *portal) renameByAdmin(ctx context.Context, target *PortalAccount, characterID int64, newName string, block bool, tell func(what string)) (old, details string, err error) {
	name, err := NormalizeCharacterName(newName)
	if err != nil {
		return "", "", errNotDone(err.Error())
	}
	now := p.now()
	c := renaming{AccountID: target.ID, CharacterID: characterID, Name: name, HeldUntil: now.Add(p.cfg.Rename.Hold)}
	if block {
		c.HeldUntil = time.Time{}
	}
	old, err = p.store.RenameCharacter(ctx, c, now)
	if msg := renameRefused(err); msg != "" {
		return "", "", errNotDone(msg)
	}
	if err != nil {
		return "", "", err
	}
	tell(renamedNotice(old, name))
	details = old + " to " + name
	if block {
		details += ", the old name blocked"
	}
	return old, details, nil
}
