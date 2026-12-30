// Package charname is what characters are called, and what depends on it: that
// no two have the same name, who can have a name that another character gave
// up, and what the save files are called. It is in one place because two
// programs name characters: the account portal (modules/account), where they
// are created and renamed, and the login service (modules/login), which
// creates them itself with login.auth_mode: local.
//
// A character is its account row. Nearly everything about it hangs on
// account.id, and other software knows it by account.public_id. Its name is
// what people and the game's own messages call it, and the game sends nothing
// else. So a name that was given up is held for a while (former_name): nobody
// else can have it, and what still arrives under it, a ban or a save that was
// held up, is for the character that had it (Find).
package charname

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

var (
	// ErrTaken: another character has the name, or had it and it is held.
	ErrTaken = errors.New("the name is taken")
	// ErrInGame: a character keeps its name while it is in the game, because
	// the world it is on goes on calling it by the name it came with.
	ErrInGame = errors.New("the character is in the game")
	// ErrSame: it is the name the character has.
	ErrSame = errors.New("that is its name already")
	// ErrNotFound: there is no such character.
	ErrNotFound = errors.New("no such character")
)

// held is the condition for a former name that the character given by the
// second parameter cannot have at the time given by the first.
const held = `(held_until IS NULL OR held_until > ?) AND (held_until IS NULL OR account_id <> ?)`

// free returns ErrTaken when the name is held and not for this character. It
// has to come after the statement that gave the character the name: that one
// waits for whoever is giving the name up at the moment, and only then can it
// be seen that they have.
func free(ctx context.Context, db *gamedb.DB, tx *sql.Tx, id int64, name string, now time.Time) error {
	var n int
	if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM former_name WHERE name = ? AND `+held), name, now.UTC(), id).Scan(&n); err != nil {
		return fmt.Errorf("charname: held names: %w", err)
	}
	if n > 0 {
		return ErrTaken
	}
	return nil
}

// Created completes a character whose row was added in tx, under a name that
// no other row has. ErrTaken when the name is held for another character; tx
// must then be rolled back.
func Created(ctx context.Context, db *gamedb.DB, tx *sql.Tx, id int64, now time.Time) error {
	var name string
	if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT username FROM account WHERE id = ?`), id).Scan(&name); err != nil {
		return fmt.Errorf("charname: created: %w", err)
	}
	if err := free(ctx, db, tx, id, name, now); err != nil {
		return err
	}
	// The character that had the name before still has its files under it.
	if _, err := tx.ExecContext(ctx, db.Rebind(`UPDATE account SET save_name = public_id
		WHERE id = ? AND EXISTS (SELECT 1 FROM account o WHERE o.save_name = ?)`), id, name); err != nil {
		return fmt.Errorf("charname: name of the save: %w", err)
	}
	return nil
}

// Rename gives a character another name, as part of tx, and returns the one it
// had. That one is held until heldUntil; the zero time is for good, and for
// nobody. An error means that tx must be rolled back.
//
// Whoever ignores the character goes on doing so. The game keeps such lists by
// name, and a new name is not a way off them.
func Rename(ctx context.Context, db *gamedb.DB, tx *sql.Tx, id int64, name string, now, heldUntil time.Time) (old string, err error) {
	now = now.UTC()
	exec := func(what, q string, args ...any) error {
		if _, err := tx.ExecContext(ctx, db.Rebind(q), args...); err != nil {
			return fmt.Errorf("charname: %s: %w", what, err)
		}
		return nil
	}
	if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT username FROM account WHERE id = ? AND deleted_at IS NULL`), id).Scan(&old); errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	} else if err != nil {
		return "", fmt.Errorf("charname: rename: %w", err)
	}
	if name == old {
		return "", ErrSame
	}
	// The name that was read is asked for again: of two at once, one waits
	// here until the other is done, and then finds another name.
	res, err := tx.ExecContext(ctx, db.Rebind(`UPDATE account SET username = ?, save_name = COALESCE(save_name, username) WHERE id = ? AND username = ?`), name, id, old)
	if gamedb.IsUniqueViolation(err) {
		return "", ErrTaken
	}
	if err != nil {
		return "", fmt.Errorf("charname: rename: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	// From here on no login can begin under the old name: it needs the same
	// row (Playing), and will not find the name on it.
	var in int
	if err := tx.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM account_login WHERE account_id = ? AND logged_in = 1`), id).Scan(&in); err != nil {
		return "", fmt.Errorf("charname: in the game: %w", err)
	}
	if in > 0 {
		return "", ErrInGame
	}
	if err := free(ctx, db, tx, id, name, now); err != nil {
		return "", err
	}
	if err := exec("former name", `INSERT INTO former_name (account_id, name, given_up_at, held_until) VALUES (?, ?, ?, ?)`,
		id, old, now, sql.NullTime{Time: heldUntil.UTC(), Valid: !heldUntil.IsZero()}); err != nil {
		return "", err
	}
	// Some may have both names on their list, since a name can be ignored that
	// nobody has.
	if err := exec("ignore lists", `DELETE FROM ignorelist WHERE value = ? AND EXISTS (
		SELECT 1 FROM ignorelist o WHERE o.profile = ignorelist.profile AND o.account_id = ignorelist.account_id AND o.value = ?)`, name, old); err != nil {
		return "", err
	}
	return old, exec("ignore lists", `UPDATE ignorelist SET value = ? WHERE value = ?`, name, old)
}

// Playing notes, in the transaction that begins a login, that a character is
// about to be in the game under the name. It reports false when that is not
// its name, or no longer.
func Playing(ctx context.Context, db *gamedb.DB, tx *sql.Tx, id int64, name string) (bool, error) {
	// Changes nothing, and holds off a rename until tx is over. Rename then
	// finds the character in the game.
	res, err := tx.ExecContext(ctx, db.Rebind(`UPDATE account SET username = username WHERE id = ? AND username = ?`), id, name)
	if err != nil {
		return false, fmt.Errorf("charname: playing: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Find returns the character that a message from the game is about, which has
// nothing but a name to say so, and the name it has now. A world can be late:
// if nobody has the name, the character is the one that it is held for, and
// there is never more than one. ErrNotFound when it is nobody's.
//
// It is not for logging in. That takes the name a character has.
func Find(ctx context.Context, db *gamedb.DB, name string, now time.Time) (id int64, current string, err error) {
	err = db.QueryRowContext(ctx, db.Rebind(`SELECT id, username FROM account WHERE username = ?`), name).Scan(&id, &current)
	if errors.Is(err, sql.ErrNoRows) {
		err = db.QueryRowContext(ctx, db.Rebind(`SELECT a.id, a.username FROM former_name f JOIN account a ON a.id = f.account_id
			WHERE f.name = ? AND (f.held_until IS NULL OR f.held_until > ?)`), name, now.UTC()).Scan(&id, &current)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNotFound
	}
	if err != nil {
		return 0, "", fmt.Errorf("charname: find: %w", err)
	}
	return id, current, nil
}

// SaveName is, in SQL, what the save files of an account row are called,
// without the ending. The row is a.
const SaveName = `COALESCE(a.save_name, a.username)`
