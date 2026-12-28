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

	"github.com/zsrv/goscape/pkg/feed"
)

// The owner's say in the public event feed (pkg/feed, modules/feed): a
// character is in it unless its owner keeps it out, each one for itself. It
// is on the settings page while there is a feed, and for as long as something
// is kept out of one.

// feedCharacter is one character in the list of who is in the feed.
type feedCharacter struct {
	ID     int64
	Name   string
	Hidden bool
}

// FeedCharacters lists the account's characters and whether each is kept out
// of the feed.
func (s *Store) FeedCharacters(ctx context.Context, accountID int64) ([]feedCharacter, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT pc.id, pc.username, a.feed_hidden FROM portal_character pc
		 JOIN account a ON a.id = pc.game_account_id WHERE pc.account_id = ? ORDER BY pc.id`), accountID)
	if err != nil {
		return nil, fmt.Errorf("account: characters in the feed: %w", err)
	}
	defer rows.Close()
	var out []feedCharacter
	for rows.Next() {
		var c feedCharacter
		var name string
		var hidden int
		if err := rows.Scan(&c.ID, &name, &hidden); err != nil {
			return nil, fmt.Errorf("account: characters in the feed: %w", err)
		}
		c.Name, c.Hidden = shownName(name), hidden != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetFeedHidden keeps one of the account's characters out of the feed, or lets
// it in. ErrNotFound when the character is not the account's.
func (s *Store) SetFeedHidden(ctx context.Context, accountID, characterID int64, hidden bool) error {
	var game int64
	err := s.db.QueryRowContext(ctx, s.db.Rebind(
		`SELECT game_account_id FROM portal_character WHERE account_id = ? AND id = ?`), accountID, characterID).Scan(&game)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("account: character in the feed: %w", err)
	}
	return s.inTx(ctx, func(tx *sql.Tx) error { return feed.Hide(ctx, s.db, tx, game, hidden) })
}

// feedCharacters is the list for the settings page; none where there is no
// feed and nothing is kept out of one.
func (p *portal) feedCharacters(ctx context.Context, accountID int64, now time.Time) []feedCharacter {
	chars, err := p.store.FeedCharacters(ctx, accountID)
	if err != nil {
		p.log.Warn("characters in the feed not read", slog.Any("err", err))
		return nil
	}
	for _, c := range chars {
		if c.Hidden {
			return chars
		}
	}
	served, err := feed.Served(ctx, p.store.db, now)
	if err != nil {
		p.log.Warn("event feed not looked up", slog.Any("err", err))
	}
	if !served {
		return nil
	}
	return chars
}

// handleSettingsFeed asks for nothing but the session: it can be changed back.
func (p *portal) handleSettingsFeed(w http.ResponseWriter, r *http.Request) {
	acct := ctxAccount(r)
	id, err := strconv.ParseInt(r.FormValue("character"), 10, 64)
	hide := r.FormValue("hide")
	if err != nil || (hide != "0" && hide != "1") {
		p.renderSettings(w, r, "pick one of your characters", "")
		return
	}
	err = p.store.SetFeedHidden(r.Context(), acct.ID, id, hide == "1")
	if errors.Is(err, ErrNotFound) {
		p.renderSettings(w, r, "pick one of your characters", "")
		return
	}
	if err != nil {
		p.log.Error("character not kept out of the feed or let in", slog.Any("err", err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if hide == "1" {
		p.auditSelf(r, acct, "account.feed_hide")
		p.renderSettings(w, r, "", "That character is out of the event feed. Software that has read about it already may still know.")
		return
	}
	p.auditSelf(r, acct, "account.feed_show")
	p.renderSettings(w, r, "", "That character is in the event feed from now on.")
}
