package account

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// What StaffService reads (staff_service.go). A character here is the game's account
// row, with or without a portal account behind it.

// staffPage is how many characters one page of a list has.
const staffPage = 100

type staffCharacter struct {
	GameID                 int64
	Name                   string
	PublicID               string
	StaffLevel             int
	Members                int
	Banned, Muted, Deleted sql.NullTime
	AccountID              int64 // 0: no portal account has it
	Online                 []gameLogin
}

const selectStaffCharacter = `SELECT a.id, a.username, COALESCE(a.public_id, ''), a.staff_mod_level, a.members, a.banned_until, a.muted_until, a.deleted_at, COALESCE(pc.account_id, 0)
	 FROM account a LEFT JOIN portal_character pc ON pc.game_account_id = a.id `

// staffCharacters runs selectStaffCharacter with what comes after it, and adds
// where the characters are in the game.
func (s *Store) staffCharacters(ctx context.Context, rest string, args ...any) ([]staffCharacter, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(selectStaffCharacter+rest), args...)
	if err != nil {
		return nil, fmt.Errorf("account: characters for staff: %w", err)
	}
	defer rows.Close()
	var out []staffCharacter
	at := map[int64]int{}
	for rows.Next() {
		var c staffCharacter
		if err := rows.Scan(&c.GameID, &c.Name, &c.PublicID, &c.StaffLevel, &c.Members, &c.Banned, &c.Muted, &c.Deleted, &c.AccountID); err != nil {
			return nil, fmt.Errorf("account: characters for staff: %w", err)
		}
		at[c.GameID] = len(out)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("account: characters for staff: %w", err)
	}
	ids := make([]any, 0, len(out))
	for _, c := range out {
		ids = append(ids, c.GameID)
	}
	logins, err := s.gameLogins(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for id, l := range logins {
		out[at[id]].Online = l
	}
	return out, nil
}

// gameLogins says where the characters with those game accounts are in the
// game now, by the login service's record.
func (s *Store) gameLogins(ctx context.Context, gameIDs ...any) (map[int64][]gameLogin, error) {
	if len(gameIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT a.id, a.username, al.profile, al.node_id
		 FROM account_login al JOIN account a ON a.id = al.account_id
		 WHERE al.logged_in = 1 AND al.account_id IN (?`+strings.Repeat(`, ?`, len(gameIDs)-1)+`)
		 ORDER BY al.profile`), gameIDs...)
	if err != nil {
		return nil, fmt.Errorf("account: game logins: %w", err)
	}
	defer rows.Close()
	out := map[int64][]gameLogin{}
	for rows.Next() {
		var id int64
		var l gameLogin
		if err := rows.Scan(&id, &l.Username, &l.Profile, &l.World); err != nil {
			return nil, fmt.Errorf("account: game logins: %w", err)
		}
		out[id] = append(out[id], l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("account: game logins: %w", err)
	}
	return out, nil
}

// StaffCharacter is one character. ErrNotFound when there is none.
func (s *Store) StaffCharacter(ctx context.Context, gameID int64) (staffCharacter, error) {
	out, err := s.staffCharacters(ctx, `WHERE a.id = ?`, gameID)
	if err != nil {
		return staffCharacter{}, err
	}
	if len(out) == 0 {
		return staffCharacter{}, ErrNotFound
	}
	return out[0], nil
}

// likeEscaper makes text mean itself in a LIKE with ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// FindCharacters lists the characters that have text in their name, or in one
// they had: the one with that very name first, then by name.
func (s *Store) FindCharacters(ctx context.Context, text string, limit int) ([]staffCharacter, error) {
	like := "%" + likeEscaper.Replace(text) + "%"
	return s.staffCharacters(ctx, `WHERE a.username LIKE ? ESCAPE '\'
		OR a.id IN (SELECT f.account_id FROM former_name f WHERE f.name LIKE ? ESCAPE '\')
		ORDER BY CASE WHEN a.username = ? THEN 0 ELSE 1 END, a.username LIMIT ?`, like, like, text, limit)
}

// RestrictedCharacters lists the characters that are banned, or muted, at the
// time now, by name from the one after that name on.
func (s *Store) RestrictedCharacters(ctx context.Context, muted bool, now time.Time, after string) ([]staffCharacter, error) {
	column := "a.banned_until"
	if muted {
		column = "a.muted_until"
	}
	return s.staffCharacters(ctx, `WHERE `+column+` > ? AND a.deleted_at IS NULL AND a.username > ?
		ORDER BY a.username LIMIT ?`, now.UTC(), after, staffPage+1)
}

// OnlineCharacters lists the characters that are in the game, by name from the
// one after that name on, and counts them all.
func (s *Store) OnlineCharacters(ctx context.Context, after string) (page []staffCharacter, total int, err error) {
	const online = `(SELECT al.account_id FROM account_login al WHERE al.logged_in = 1)`
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM account a WHERE a.id IN `+online).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("account: characters online: %w", err)
	}
	page, err = s.staffCharacters(ctx, `WHERE a.id IN `+online+` AND a.username > ? ORDER BY a.username LIMIT ?`, after, staffPage+1)
	return page, total, err
}

// PlayersByWorld counts the characters that are in the game on each world.
func (s *Store) PlayersByWorld(ctx context.Context) (map[worldKey]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT profile, node_id, COUNT(*) FROM account_login WHERE logged_in = 1 GROUP BY profile, node_id`)
	if err != nil {
		return nil, fmt.Errorf("account: players by world: %w", err)
	}
	defer rows.Close()
	out := map[worldKey]int{}
	for rows.Next() {
		var k worldKey
		var n int
		if err := rows.Scan(&k.Profile, &k.World, &n); err != nil {
			return nil, fmt.Errorf("account: players by world: %w", err)
		}
		out[k] = n
	}
	return out, rows.Err()
}

// LatestAudit is the newest entry of that action about each of the targets
// that has one.
func (s *Store) LatestAudit(ctx context.Context, action string, targets []string) (map[string]AuditEntry, error) {
	out := map[string]AuditEntry{}
	if len(targets) == 0 {
		return out, nil
	}
	args := []any{action}
	for _, t := range targets {
		args = append(args, t)
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT id, actor_account_id, action, target, details, created_at FROM portal_audit_log
		 WHERE id IN (SELECT MAX(id) FROM portal_audit_log WHERE action = ? AND target IN (?`+strings.Repeat(`, ?`, len(targets)-1)+`) GROUP BY target)`), args...)
	if err != nil {
		return nil, fmt.Errorf("account: latest audit: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &e.Details, &e.CreatedAt); err != nil {
			return nil, fmt.Errorf("account: latest audit: %w", err)
		}
		out[e.Target] = e
	}
	return out, rows.Err()
}

// Protected reports whether an account is an administrator's or has a
// character with a staff level.
func (s *Store) Protected(ctx context.Context, accountID int64) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT 1 FROM portal_account p WHERE p.id = ? AND (
			EXISTS (SELECT 1 FROM portal_group_member gm JOIN portal_group g ON g.id = gm.group_id WHERE gm.account_id = p.id AND g.name = ?)
			OR EXISTS (SELECT 1 FROM portal_character pc JOIN account a ON a.id = pc.game_account_id WHERE pc.account_id = p.id AND a.staff_mod_level > 0))`),
		accountID, GroupAdmin).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("account: protected: %w", err)
	}
	return true, nil
}
