package login

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"time"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/feed"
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

// deleteSaves deletes the save files of deleted characters under savePath, of
// every profile, and returns how many files went.
func deleteSaves(ctx context.Context, db *gamedb.DB, savePath string) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+charname.SaveName+` FROM account a WHERE a.deleted_at IS NOT NULL`)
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
	if len(names) == 0 {
		return 0, nil
	}
	// A Root cannot be left by a name with a path in it.
	root, err := os.OpenRoot(savePath)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil // nobody has saved here yet
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	profiles, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, err
	}
	gone := 0
	var errs []error
	for _, profile := range profiles {
		if !profile.IsDir() {
			continue
		}
		for _, name := range names {
			for _, file := range []string{name + ".sav", name + ".sav.rejected"} {
				switch err := root.Remove(path.Join(profile.Name(), file)); {
				case err == nil:
					gone++
				case !errors.Is(err, fs.ErrNotExist):
					errs = append(errs, err)
				}
			}
		}
	}
	return gone, errors.Join(errs...)
}

// sweepDeleted runs deleteSaves, announces the deleted characters and keeps
// the save folder, the public event feed and the experience history tidy, now
// and then every so often, until ctx ends.
func sweepDeleted(ctx context.Context, db *gamedb.DB, savePath string, log *slog.Logger, every time.Duration) {
	tick := time.Tick(every)
	notices := deletionNotices{}
	for {
		if err := notices.send(ctx, db, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("deleted characters not announced", slog.Any("err", err))
		}
		gone, err := deleteSaves(ctx, db, savePath)
		if err != nil && ctx.Err() == nil {
			log.Warn("saves of deleted characters", slog.Any("err", err))
		}
		if gone > 0 {
			log.Info("deleted the saves of deleted characters", slog.Int("files", gone))
		}
		if gone, err := saveDir(savePath).tidy(ctx, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("saves that were never finished", slog.Any("err", err))
		} else if gone > 0 {
			log.Info("deleted saves that were never finished", slog.Int("files", gone))
		}
		if err := feed.Tidy(ctx, db, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("the event feed was not tidied", slog.Any("err", err))
		}
		if err := experience.Tidy(ctx, db, time.Now()); err != nil && ctx.Err() == nil {
			log.Warn("the experience history was not tidied", slog.Any("err", err))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
	}
}
