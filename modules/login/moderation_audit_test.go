package login

import (
	"bytes"
	"database/sql"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/loginpb"
)

type auditRow struct {
	actor                   sql.NullInt64
	action, target, details string
}

// moderationAuditRows returns every audit row about a character, oldest first.
func moderationAuditRows(t *testing.T, db *gamedb.DB) []auditRow {
	t.Helper()
	rows, err := db.QueryContext(t.Context(),
		`SELECT actor_account_id, action, target, details FROM portal_audit_log
		 WHERE target LIKE 'character:%' ORDER BY id`)
	if err != nil {
		t.Fatalf("query audit log: %v", err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.actor, &r.action, &r.target, &r.details); err != nil {
			t.Fatalf("scan audit row: %v", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("audit rows: %v", err)
	}
	return out
}

func TestPlayerBanAndMute_WriteAnAuditRow(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "target", "pw")
	future := time.Date(2030, 1, 15, 12, 0, 0, 0, time.UTC)
	past := time.Date(2020, 1, 15, 12, 0, 0, 0, time.UTC)

	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{Staff: "mod1", Username: "target", Until: timestamppb.New(future)}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	if _, err := h.PlayerMute(t.Context(), &loginpb.PlayerMuteRequest{Staff: "mod2", Username: "target", Until: timestamppb.New(future)}); err != nil {
		t.Fatalf("PlayerMute: %v", err)
	}
	// An end that is not in the future lifts the ban or mute.
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{Staff: "mod1", Username: "target", Until: timestamppb.New(past)}); err != nil {
		t.Fatalf("PlayerBan (lift): %v", err)
	}
	if _, err := h.PlayerMute(t.Context(), &loginpb.PlayerMuteRequest{Staff: "mod2", Username: "target", Until: timestamppb.New(past)}); err != nil {
		t.Fatalf("PlayerMute (lift): %v", err)
	}

	want := []auditRow{
		{action: "character.ban", target: "character:target", details: "in game, staff=mod1 until=2030-01-15T12:00:00Z"},
		{action: "character.mute", target: "character:target", details: "in game, staff=mod2 until=2030-01-15T12:00:00Z"},
		{action: "character.unban", target: "character:target", details: "in game, staff=mod1 until=2020-01-15T12:00:00Z"},
		{action: "character.unmute", target: "character:target", details: "in game, staff=mod2 until=2020-01-15T12:00:00Z"},
	}
	got := moderationAuditRows(t, h.db)
	if len(got) != len(want) {
		t.Fatalf("audit rows = %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("audit row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// The staff name is a game character. When a portal account owns that
// character, the row names the account as its actor, which is what links the
// entry to a person on the portal's audit page.
func TestPlayerBan_AuditRowNamesTheStaffPortalAccount(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "target", "pw")
	staffGameID := insertTestAccount(t, h.db, "mod1", "pw")

	now := time.Now().UTC()
	if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(
		`INSERT INTO portal_account (email, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)`),
		"staff@example.com", "x", now, now); err != nil {
		t.Fatalf("insert portal account: %v", err)
	}
	var portalID int64
	if err := h.db.QueryRowContext(t.Context(),
		`SELECT id FROM portal_account WHERE email = 'staff@example.com'`).Scan(&portalID); err != nil {
		t.Fatalf("portal account id: %v", err)
	}
	if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(
		`INSERT INTO portal_character (account_id, username, game_account_id, created_at) VALUES (?, ?, ?, ?)`),
		portalID, "mod1", staffGameID, now); err != nil {
		t.Fatalf("insert portal character: %v", err)
	}

	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{
		Staff: "mod1", Username: "target", Until: timestamppb.New(now.Add(time.Hour)),
	}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	got := moderationAuditRows(t, h.db)
	if len(got) != 1 {
		t.Fatalf("audit rows = %d, want 1: %+v", len(got), got)
	}
	if !got[0].actor.Valid || got[0].actor.Int64 != portalID {
		t.Fatalf("actor = %+v, want portal account %d", got[0].actor, portalID)
	}
}

// A ban of a name that is no account changes nothing, so it leaves no row;
// the RPC still succeeds, as it does in TS.
func TestPlayerBan_UnknownAccountLeavesNoAuditRow(t *testing.T) {
	h, _ := newTestHandler(t)
	var logs bytes.Buffer
	h.log = slog.New(slog.NewTextHandler(&logs, nil))

	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{
		Staff: "mod1", Username: "nobody", Until: timestamppb.New(time.Now().Add(time.Hour)),
	}); err != nil {
		t.Fatalf("PlayerBan: %v", err)
	}
	if got := moderationAuditRows(t, h.db); len(got) != 0 {
		t.Fatalf("audit rows for an unknown account: %+v", got)
	}
	if !strings.Contains(logs.String(), "unknown account") {
		t.Fatalf("no log line about the unknown account:\n%s", logs.String())
	}
}

// The ban is stored before the audit row is attempted, and a failure to write
// the row must not undo it or fail the RPC: the world calls this
// fire-and-forget, so an error here would be a ban that silently never
// happened.
func TestPlayerBan_SurvivesAnAuditFailure(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "target", "pw")
	var logs bytes.Buffer
	h.log = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := h.db.ExecContext(t.Context(), `DROP TABLE portal_audit_log`); err != nil {
		t.Fatalf("drop audit table: %v", err)
	}

	until := time.Date(2030, 1, 15, 12, 0, 0, 0, time.UTC)
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{Staff: "mod1", Username: "target", Until: timestamppb.New(until)}); err != nil {
		t.Fatalf("PlayerBan with a broken audit log: %v", err)
	}
	acc, err := accountByUsername(t.Context(), h.db, "target", "main")
	if err != nil {
		t.Fatalf("accountByUsername: %v", err)
	}
	if !acc.BannedUntil.Valid || !acc.BannedUntil.Time.UTC().Equal(until) {
		t.Fatalf("BannedUntil = %+v, want %v", acc.BannedUntil, until)
	}
	if !strings.Contains(logs.String(), "moderation audit row not written") {
		t.Fatalf("the audit failure was not logged:\n%s", logs.String())
	}
}

func TestModerationKindAction(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		kind  moderationKind
		until time.Time
		want  string
	}{
		{moderationBan, now.Add(time.Second), "character.ban"},
		{moderationBan, now, "character.unban"},
		{moderationBan, now.Add(-time.Hour), "character.unban"},
		{moderationMute, now.Add(time.Second), "character.mute"},
		{moderationMute, now, "character.unmute"},
		{moderationMute, time.Time{}, "character.unmute"},
	} {
		if got := tc.kind.action(tc.until, now); got != tc.want {
			t.Errorf("kind %d until %v: action = %q, want %q", tc.kind, tc.until, got, tc.want)
		}
	}
}
