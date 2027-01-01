package login

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// Characters of a deleted portal account (goscape extension; TS deletes no
// account).
//
// The account service deletes the account and marks its characters' rows
// (account.deleted_at). The save files are here, and maybe on the disks of
// other login services on the same database, so each one goes by the marks
// and deletes what it has. It looks again every so often, for good: a world
// that was still holding a character when it was deleted writes its save
// afterwards.

const deletedSweepEvery = time.Hour

// The event records of a deleted character are not here but wherever they were
// sent, so it is announced there (eventspb.AccountDeletedEvent). Not once: an
// event can be lost, and records of the character can still arrive after it.
const (
	deletedAnnounceEvery = 24 * time.Hour
	deletedAnnounceFor   = 30 * 24 * time.Hour
)

// deletionNotices is which deleted characters this process has announced
// lately, and when.
type deletionNotices map[int64]time.Time

// send announces the characters whose turn it is.
func (n deletionNotices) send(ctx context.Context, db *gamedb.DB, now time.Time) error {
	maps.DeleteFunc(n, func(_ int64, last time.Time) bool { return now.Sub(last) >= deletedAnnounceEvery })
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT id, deleted_at FROM account WHERE deleted_at > ?`), now.Add(-deletedAnnounceFor).UTC())
	if err != nil {
		return fmt.Errorf("deleted characters: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return fmt.Errorf("deleted characters: %w", err)
		}
		if _, ok := n[id]; ok {
			continue
		}
		n[id] = now
		emitAccountDeleted(id, at)
	}
	return rows.Err()
}

// deleteSaves deletes the save files of the characters that were deleted since
// a time, of every profile, and returns how many files went.
func deleteSaves(ctx context.Context, db *gamedb.DB, saves saveDir, since time.Time) (int, error) {
	rows, err := db.QueryContext(ctx, db.Rebind(`SELECT `+charname.SaveName+` FROM account a WHERE a.deleted_at > ?`), since.UTC())
	if err != nil {
		return 0, fmt.Errorf("deleted characters: %w", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return 0, fmt.Errorf("deleted characters: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("deleted characters: %w", err)
	}
	return saves.remove(names)
}
