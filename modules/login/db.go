package login

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/gamedb"
)

type accountRow struct {
	ID            int
	Username      string
	Password      string
	StaffModLevel int
	Members       int
	LoggedIn      int
	NodeID        int
	LoggedOut     int
	BannedUntil   sql.NullTime
	MutedUntil    sql.NullTime
	LogoutTime    sql.NullTime
	HasLoginRow   bool
}

// accountRowScanner is the common subset of *sql.Row used by
// scanAccountRow — satisfied by db.QueryRowContext's return value.
type accountRowScanner interface {
	Scan(dest ...any) error
}

// scanAccountRow scans the shared account+account_login projection used
// by both accountByUsername and accountByID into an accountRow. Callers
// supply the *sql.Row from a query selecting the same column list/order
// as accountByUsername's query.
func scanAccountRow(row accountRowScanner) (*accountRow, error) {
	r := &accountRow{}
	var hasLoginRow int
	err := row.Scan(
		&r.ID,
		&r.Username,
		&r.Password,
		&r.StaffModLevel,
		&r.Members,
		&r.BannedUntil,
		&r.MutedUntil,
		&r.LogoutTime,
		&r.LoggedOut,
		&r.LoggedIn,
		&r.NodeID,
		&hasLoginRow,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.HasLoginRow = hasLoginRow == 1
	return r, nil
}

func accountByUsername(ctx context.Context, db *gamedb.DB, username, profile string) (*accountRow, error) {
	const query = `
SELECT a.id, a.username, a.password, a.staff_mod_level, a.members,
       a.banned_until, a.muted_until,
       al.logout_time,
       COALESCE(al.logged_out, 0),
       COALESCE(al.logged_in, 0),
       COALESCE(al.node_id, 0),
       CASE WHEN al.account_id IS NOT NULL THEN 1 ELSE 0 END as has_login_row
FROM account a
LEFT JOIN account_login al ON al.account_id = a.id AND al.profile = ?
WHERE a.username = ?`

	row, err := scanAccountRow(db.QueryRowContext(ctx, db.Rebind(query), profile, username))
	if err != nil {
		return nil, fmt.Errorf("accountByUsername: %w", err)
	}
	return row, nil
}

// accountByID is accountByUsername keyed on account.id — used by the
// account-mode login path, which learns the row id from
// VerifyGameLogin instead of trusting the wire username.
func accountByID(ctx context.Context, db *gamedb.DB, id int64, profile string) (*accountRow, error) {
	const query = `
SELECT a.id, a.username, a.password, a.staff_mod_level, a.members,
       a.banned_until, a.muted_until,
       al.logout_time,
       COALESCE(al.logged_out, 0),
       COALESCE(al.logged_in, 0),
       COALESCE(al.node_id, 0),
       CASE WHEN al.account_id IS NOT NULL THEN 1 ELSE 0 END as has_login_row
FROM account a
LEFT JOIN account_login al ON al.account_id = a.id AND al.profile = ?
WHERE a.id = ?`

	row, err := scanAccountRow(db.QueryRowContext(ctx, db.Rebind(query), profile, id))
	if err != nil {
		return nil, fmt.Errorf("accountByID: %w", err)
	}
	return row, nil
}

func ipBanned(ctx context.Context, db *gamedb.DB, ip string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM ipban WHERE ip = ?`), ip).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("ipBanned: %w", err)
	}
	return count > 0, nil
}

func insertAccount(ctx context.Context, db *gamedb.DB, username, hashedPassword, registrationIP string) (int64, error) {
	// INSERT ... RETURNING is the dialect-uniform id-retrieval form
	// (SQLite >= 3.35 and Postgres both support it; LastInsertId is
	// sqlite-only).
	var id int64
	err := db.QueryRowContext(ctx,
		db.Rebind(`INSERT INTO account (username, password, registration_ip) VALUES (?, ?, ?) RETURNING id`),
		username, hashedPassword, registrationIP,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insertAccount: %w", err)
	}
	return id, nil
}

func setAccountMembers(ctx context.Context, db *gamedb.DB, accountID int) error {
	_, err := db.ExecContext(ctx, db.Rebind(`UPDATE account SET members = 1 WHERE id = ?`), accountID)
	if err != nil {
		return fmt.Errorf("setAccountMembers: %w", err)
	}
	return nil
}

// execer is the common subset of *sql.DB and *sql.Tx used by the *Tx
// wrappers so PlayerLogin can group inserts in one transaction (DB-1).
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func upsertAccountLogin(ctx context.Context, db *gamedb.DB, accountID int, profile string, nodeID int) error {
	return upsertAccountLoginTx(ctx, db, db, accountID, profile, nodeID)
}

// upsertAccountLoginTx sets logged_in=1 and node_id on the account_login row
// for (accountID, profile), inserting the row if it does not yet exist.
// On conflict it updates ONLY logged_in and node_id — logged_out and
// logout_time are left intact, mirroring TS LoginServer.ts:438-457 which
// writes only logged_in (nodeId) and login_time on re-login. This preserves
// the hop-timer inputs (logged_out + logout_time) so they remain valid until
// the next graceful logout overwrites them via setLoggedOut.
func upsertAccountLoginTx(ctx context.Context, db *gamedb.DB, ex execer, accountID int, profile string, nodeID int) error {
	_, err := ex.ExecContext(ctx, db.Rebind(`
		INSERT INTO account_login (account_id, profile, node_id, logged_in) VALUES (?, ?, ?, 1)
		ON CONFLICT(account_id, profile) DO UPDATE SET logged_in = 1, node_id = excluded.node_id`),
		accountID, profile, nodeID,
	)
	if err != nil {
		return fmt.Errorf("upsertAccountLogin: %w", err)
	}
	return nil
}

func insertSession(ctx context.Context, db *gamedb.DB, sessionUUID string, accountID int, profile string, world, uid int, remoteAddr string) error {
	return insertSessionTx(ctx, db, db, sessionUUID, accountID, profile, world, uid, remoteAddr)
}

func insertSessionTx(ctx context.Context, db *gamedb.DB, ex execer, sessionUUID string, accountID int, profile string, world, uid int, remoteAddr string) error {
	loginTime := time.Now().UTC()
	_, err := ex.ExecContext(ctx,
		db.Rebind(`INSERT INTO session (session_uuid, account_id, profile, world, uid, login_time, remote_address) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		sessionUUID, accountID, profile, world, uid, loginTime, remoteAddr,
	)
	if err != nil {
		return fmt.Errorf("insertSession: %w", err)
	}
	return nil
}

func clearWorldSessions(ctx context.Context, db *gamedb.DB, nodeID int, profile string) error {
	_, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account_login SET logged_in = 0 WHERE node_id = ? AND profile = ?`),
		nodeID, profile,
	)
	if err != nil {
		return fmt.Errorf("clearWorldSessions: %w", err)
	}
	return nil
}

// setLoggedOut clears the account_login flag and stamps the per-profile
// logged_out origin node + logout_time. Mirrors TS LoginServer.ts:484-496
// (player_logout): logged_in=0, login_time=null (goscape carries no
// login_time column — pre-existing), logged_out=nodeId, logout_time=now,
// keyed by (account_id, profile). The logout_time stamp arms the M25
// "save missing but logout_time set" safety reject on the next login for
// THIS profile, and the logged_out node id feeds the 45s hop timer
// (LoginServer.ts:366-371).
//
// The UPDATE matches by (account_id, profile) only — node_id is
// intentionally excluded so a force-logout originating from a different
// node clears the row a previous world wrote.
//
// login-server-7 CLOSED (rev-244 B5): logout_time moved from the
// per-account `account.logout_time` column to per-profile
// `account_login.logout_time` (migration 000005 backfilled and dropped
// the legacy column), eliminating the multi-profile spurious-M25-reject
// failure mode documented by the former PORTING-EXCEPTION here.
func setLoggedOut(ctx context.Context, db *gamedb.DB, accountID int, profile string, nodeID int) error {
	logoutTime := time.Now().UTC()
	if _, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account_login
		 SET logged_in = 0, logged_out = ?, logout_time = ?
		 WHERE account_id = ? AND profile = ?`),
		nodeID, logoutTime, accountID, profile,
	); err != nil {
		return fmt.Errorf("setLoggedOut: %w", err)
	}
	return nil
}

// clearLoggedInFlag clears the account_login.logged_in flag WITHOUT
// stamping logout_time. Mirrors the TS force-logout path at
// LoginServer.ts:532-541, which writes only `logged_in:0, login_time:null`
// — distinct from the graceful logout path (LoginServer.ts:484-496) which
// also writes `logged_out:nodeId, logout_time:...`.
//
// Used by PlayerForceLogout. Stamping logout_time here would arm the M25
// "save missing but logout_time set" safety reject (handler.go:233) on
// the next login attempt — wrong for a force-logout, which is supposed
// to release the logged-in lock so the player can reconnect cleanly.
// [login-server-2]
func clearLoggedInFlag(ctx context.Context, db *gamedb.DB, accountID int, profile string) error {
	if _, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account_login SET logged_in = 0 WHERE account_id = ? AND profile = ?`),
		accountID, profile,
	); err != nil {
		return fmt.Errorf("clearLoggedInFlag: %w", err)
	}
	return nil
}

// countRecentLoginAttempts counts `login` rows for (accountID, ip) whose
// timestamp falls inside the trailing window. Mirrors the TS 3-in-5s
// window scan (LoginServer.ts:235-242; TS LIMITs at 3 and compares
// length === 3 — COUNT >= 3 is the same observable).
func countRecentLoginAttempts(ctx context.Context, db *gamedb.DB, accountID int, ip string, window time.Duration) (int, error) {
	cutoff := time.Now().UTC().Add(-window)
	var n int
	err := db.QueryRowContext(ctx,
		db.Rebind(`SELECT COUNT(*) FROM login
		 WHERE account_id = ? AND ip = ? AND timestamp >= ?`),
		accountID, ip, cutoff,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("countRecentLoginAttempts: %w", err)
	}
	return n, nil
}

// insertLoginAttempt records one per-attempt `login` row. Mirrors TS
// LoginServer.ts:255-267 (`uuid: socket` → goscape's per-attempt
// sessionUUID; `timestamp: toDbDate(nodeTime)` → server clock — goscape's
// PlayerLoginRequest carries no world clock; the window comparison uses
// the same clock on both sides, so the observable is unchanged).
func insertLoginAttempt(ctx context.Context, db *gamedb.DB, attemptUUID string, accountID, world, uid int, ip string) error {
	ts := time.Now().UTC()
	if _, err := db.ExecContext(ctx,
		db.Rebind(`INSERT INTO login (uuid, account_id, world, timestamp, uid, ip)
		 VALUES (?, ?, ?, ?, ?, ?)`),
		attemptUUID, accountID, world, ts, uid, ip,
	); err != nil {
		return fmt.Errorf("insertLoginAttempt: %w", err)
	}
	return nil
}

func setAccountBanned(ctx context.Context, db *gamedb.DB, username string, until time.Time) error {
	_, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account SET banned_until = ? WHERE username = ?`),
		until, username,
	)
	if err != nil {
		return fmt.Errorf("setAccountBanned: %w", err)
	}
	return nil
}

func setAccountMuted(ctx context.Context, db *gamedb.DB, username string, until time.Time) error {
	_, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account SET muted_until = ? WHERE username = ?`),
		until, username,
	)
	if err != nil {
		return fmt.Errorf("setAccountMuted: %w", err)
	}
	return nil
}

// moderationKind is what an in-game moderation RPC did to an account.
type moderationKind int

const (
	moderationBan moderationKind = iota
	moderationMute
)

// action names the audit action for a moderation RPC. A ban or mute whose
// end is not in the future lifts one, which is how staff undo them in game,
// so it is recorded as what it is.
func (k moderationKind) action(until, now time.Time) string {
	lifted := !until.After(now)
	switch {
	case k == moderationBan && lifted:
		return "character.unban"
	case k == moderationBan:
		return "character.ban"
	case lifted:
		return "character.unmute"
	default:
		return "character.mute"
	}
}

// moderationAccounts resolves the two names of a ban or mute to game account
// ids: the account restricted, and the staff member's character (0 when that
// name belongs to no account). owner is the portal account that owns the
// restricted character (0 when none does). found is false when username names
// no account, in which case nothing was banned or muted.
func moderationAccounts(ctx context.Context, db *gamedb.DB, staff, username string) (target, staffID, owner int64, found bool, err error) {
	err = db.QueryRowContext(ctx, db.Rebind(
		`SELECT id,
		        COALESCE((SELECT id FROM account WHERE username = ?), 0),
		        COALESCE((SELECT account_id FROM portal_character WHERE username = ?), 0)
		 FROM account WHERE username = ?`), staff, username, username).Scan(&target, &staffID, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, 0, false, fmt.Errorf("moderationAccounts: %w", err)
	}
	return target, staffID, owner, true, nil
}

// portalOwner resolves a character name to the game account it is and the
// portal account that owns it. found is false when no portal account owns a
// character of that name.
//
// portal_character belongs to the account module's portal, but it lives in
// the central database every deployment migrates (see appendModerationAudit),
// and the account service resolves a game login by this same column with the
// name exactly as the world sent it.
func portalOwner(ctx context.Context, db *gamedb.DB, username string) (gameID, portalID int64, found bool, err error) {
	err = db.QueryRowContext(ctx, db.Rebind(
		`SELECT game_account_id, account_id FROM portal_character WHERE username = ?`), username).Scan(&gameID, &portalID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("portalOwner: %w", err)
	}
	return gameID, portalID, true, nil
}

// appendModerationAudit writes one row to portal_audit_log for a ban or mute
// issued from the game, and reports whether it did: there is no row when
// username names no account, because then nothing was banned or muted.
//
// The table belongs to the account module's portal, but it lives in the
// central database every deployment migrates, portal enabled or not, so the
// row is written either way and is there when the portal is turned on.
//
// The actor is the portal account that owns the staff character, when one
// does; with login.auth_mode=local, or for the automated bans the world issues
// itself, there is none and the column stays NULL. The staff name as the world
// sent it is always in details.
func appendModerationAudit(ctx context.Context, db *gamedb.DB, action, staff, username string, until time.Time) (bool, error) {
	// One row when the target exists, carrying the staff character's portal
	// account or NULL; no row when it does not.
	var actor sql.NullInt64
	err := db.QueryRowContext(ctx, db.Rebind(
		`SELECT (SELECT account_id FROM portal_character WHERE username = ?)
		 FROM account WHERE username = ?`), staff, username).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("appendModerationAudit: look up accounts: %w", err)
	}
	if _, err := db.ExecContext(ctx, db.Rebind(
		`INSERT INTO portal_audit_log (actor_account_id, action, target, details, created_at)
		 VALUES (?, ?, ?, ?, ?)`),
		actor, action, "character:"+username,
		fmt.Sprintf("in game, staff=%s until=%s", staff, until.UTC().Format(time.RFC3339)),
		time.Now().UTC()); err != nil {
		return false, fmt.Errorf("appendModerationAudit: %w", err)
	}
	return true, nil
}
