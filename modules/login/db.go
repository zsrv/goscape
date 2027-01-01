package login

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zsrv/goscape/pkg/charname"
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
	// Deleted: the portal account that owned the character was deleted. The
	// row is what is left of it; see deleted.go.
	Deleted bool
	// SaveName is what the character's save files are called, without the
	// ending. It stays the same when the character is renamed.
	SaveName string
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
	var hasLoginRow, deleted int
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
		&deleted,
		&r.SaveName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.HasLoginRow = hasLoginRow == 1
	r.Deleted = deleted == 1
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
       CASE WHEN al.account_id IS NOT NULL THEN 1 ELSE 0 END as has_login_row,
       CASE WHEN a.deleted_at IS NOT NULL THEN 1 ELSE 0 END as deleted,
       ` + charname.SaveName + `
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
       CASE WHEN al.account_id IS NOT NULL THEN 1 ELSE 0 END as has_login_row,
       CASE WHEN a.deleted_at IS NOT NULL THEN 1 ELSE 0 END as deleted,
       ` + charname.SaveName + `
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

// insertAccount creates a character. charname.ErrTaken when the name is held
// for another one that had it before.
func insertAccount(ctx context.Context, db *gamedb.DB, username, hashedPassword, registrationIP string) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("insertAccount: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// INSERT ... RETURNING is the dialect-uniform id-retrieval form
	// (SQLite >= 3.35 and Postgres both support it; LastInsertId is
	// sqlite-only).
	var id int64
	err = tx.QueryRowContext(ctx,
		db.Rebind(`INSERT INTO account (username, password, registration_ip) VALUES (?, ?, ?) RETURNING id`),
		username, hashedPassword, registrationIP,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insertAccount: %w", err)
	}
	if err := charname.Created(ctx, db, tx, id, time.Now()); err != nil {
		return 0, fmt.Errorf("insertAccount: %w", err)
	}
	if err := tx.Commit(); err != nil {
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

// upsertAccountLogin records that a character is in a world now, by which login
// (session), and reports whether it may be: not when it is in one already. That
// is decided here and not before, because another login service on the same
// database can be letting it in at the same time.
//
// On conflict it updates ONLY logged_in, node_id and the session — logged_out
// and logout_time are left intact, mirroring TS LoginServer.ts:438-457 which
// writes only logged_in (nodeId) and login_time on re-login. This preserves
// the hop-timer inputs (logged_out + logout_time) so they remain valid until
// the next graceful logout overwrites them via setLoggedOut.
func upsertAccountLogin(ctx context.Context, db *gamedb.DB, ex execer, accountID int, profile string, nodeID int, session string) (bool, error) {
	n, err := affected(ex.ExecContext(ctx, db.Rebind(`
		INSERT INTO account_login (account_id, profile, node_id, logged_in, session_uuid) VALUES (?, ?, ?, 1, ?)
		ON CONFLICT(account_id, profile) DO UPDATE SET logged_in = 1, node_id = excluded.node_id, session_uuid = excluded.session_uuid
		WHERE account_login.logged_in = 0`),
		accountID, profile, nodeID, session,
	))
	if err != nil {
		return false, fmt.Errorf("upsertAccountLogin: %w", err)
	}
	return n > 0, nil
}

// affected is how many rows a statement has changed.
func affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// reconnected records that a character that is in a world goes by another
// login there from now on.
func reconnected(ctx context.Context, db *gamedb.DB, ex execer, accountID int, profile string, nodeID int, session string) error {
	if _, err := ex.ExecContext(ctx,
		db.Rebind(`UPDATE account_login SET session_uuid = ? WHERE account_id = ? AND profile = ? AND node_id = ? AND logged_in = 1`),
		session, accountID, profile, nodeID,
	); err != nil {
		return fmt.Errorf("reconnected: %w", err)
	}
	return nil
}

func insertSession(ctx context.Context, db *gamedb.DB, ex execer, sessionUUID string, accountID int, profile string, world, uid int, remoteAddr string) error {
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

// clearWorldSessions says of everybody who is still in a world that they are
// not. Only of them: node_id stays when a character leaves, so the condition on
// logged_in is what keeps a start from rewriting the row of every character
// that was ever in the world.
func clearWorldSessions(ctx context.Context, db *gamedb.DB, nodeID int, profile string) error {
	_, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account_login SET logged_in = 0 WHERE node_id = ? AND profile = ? AND logged_in = 1`),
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
// It reports whether the character has left. It has not when it is in another
// world by now: a world sends a logout until it hears that it arrived, and the
// one that comes late must not say of a player in the next world that they are
// in none, which would let them into a third. This is decided here, with the
// row held, and not by looking at it before.
//
// login-server-7 CLOSED (rev-244 B5): logout_time moved from the
// per-account `account.logout_time` column to per-profile
// `account_login.logout_time` (migration 000005 backfilled and dropped
// the legacy column), eliminating the multi-profile spurious-M25-reject
// failure mode documented by the former PORTING-EXCEPTION here.
func setLoggedOut(ctx context.Context, db *gamedb.DB, ex execer, accountID int, profile string, nodeID int) (bool, error) {
	n, err := affected(ex.ExecContext(ctx,
		db.Rebind(`UPDATE account_login
		 SET logged_in = 0, logged_out = ?, logout_time = ?
		 WHERE account_id = ? AND profile = ? AND (logged_in = 0 OR node_id = ?)`),
		nodeID, time.Now().UTC(), accountID, profile, nodeID,
	))
	if err != nil {
		return false, fmt.Errorf("setLoggedOut: %w", err)
	}
	return n > 0, nil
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
//
// It goes by the login that is taken back: TS clears whatever there is, which
// would be somebody else's login when the message comes late.
func clearLoggedInFlag(ctx context.Context, db *gamedb.DB, accountID int, profile, session string) error {
	if _, err := db.ExecContext(ctx,
		db.Rebind(`UPDATE account_login SET logged_in = 0 WHERE account_id = ? AND profile = ? AND session_uuid = ?`),
		accountID, profile, session,
	); err != nil {
		return fmt.Errorf("clearLoggedInFlag: %w", err)
	}
	return nil
}

// countRecentLoginAttempts / insertLoginAttempt were retired at the 254
// pin advance: TS LoginServer.ts @2e3bcf43 no longer reads or writes the
// `login` attempts table (the prisma model was deleted; address/device
// rate limiting moved to the world module's TTL caches — A4). The table
// itself stays in goscape's migrations as schema history.

// portalOwner resolves a character name to the game account it is and the
// portal account that owns it. found is false when no portal account owns a
// character of that name.
//
// portal_character belongs to the account module's portal, but it lives in
// the central database every deployment migrates (see pkg/moderation),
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
