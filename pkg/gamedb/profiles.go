package gamedb

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// Profiles returns the profiles that a character has been in a world of.
func (db *DB) Profiles(ctx context.Context) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT profile FROM account_login ORDER BY profile`)
	if err != nil {
		return nil, fmt.Errorf("gamedb: profiles: %w", err)
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("gamedb: profiles: %w", err)
		}
		all = append(all, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("gamedb: profiles: %w", err)
	}
	return all, nil
}

// CheckProfile says in the log when nobody has played in a profile while
// others have. Whoever misspells one in the configuration gets no error:
// players begin anew in that world, and a page that is to show them is empty.
// where names the option that the profile comes from.
func (db *DB) CheckProfile(ctx context.Context, log *slog.Logger, where, profile string) {
	all, err := db.Profiles(ctx)
	if err != nil {
		log.Warn("the profiles in the database were not looked up", slog.Any("err", err))
		return
	}
	if len(all) > 0 && !slices.Contains(all, profile) {
		log.Warn("nobody has played in this profile yet; is it spelled right?",
			slog.String("option", where), slog.String("profile", profile), slog.String("played_in", strings.Join(all, ", ")))
	}
}
