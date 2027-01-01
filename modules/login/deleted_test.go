package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/playersave/playersavetest"
	"github.com/zsrv/goscape/pkg/skill"
)

func markDeleted(t *testing.T, h *handler, name string) {
	t.Helper()
	if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(`UPDATE account SET deleted_at = ? WHERE username = ?`), time.Now().UTC(), name); err != nil {
		t.Fatal(err)
	}
}

// The files of a deleted character go, in every profile, and nobody else's.
func TestDeleteSaves(t *testing.T) {
	h, dir := newTestHandler(t)
	for _, name := range []string{"gone", "stays", "gone_too"} {
		insertTestAccount(t, h.db, name, "pw")
	}
	write := func(names ...string) {
		t.Helper()
		for _, name := range names {
			file := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	files := func() (out []string) {
		t.Helper()
		for _, pattern := range []string{"*", "*/*"} {
			found, _ := filepath.Glob(filepath.Join(dir, pattern))
			for _, f := range found {
				if fi, err := os.Stat(f); err == nil && !fi.IsDir() {
					rel, _ := filepath.Rel(dir, f)
					out = append(out, rel)
				}
			}
		}
		slices.Sort(out)
		return out
	}
	write("main/gone.sav", "main/gone.sav.rejected", "beta/gone.sav", "main/gone_too.sav", "main/stays.sav", "gone.sav")
	run := func(want int, left ...string) {
		t.Helper()
		if n, err := deleteSaves(t.Context(), h.db, saveDir(dir), time.Time{}); n != want || err != nil {
			t.Errorf("deleted %d (%v), want %d", n, err, want)
		}
		if got := files(); !slices.Equal(got, left) {
			t.Errorf("left %v, want %v", got, left)
		}
	}
	all := files()
	run(0, all...) // nobody is deleted
	markDeleted(t, h, "gone")
	run(3, "gone.sav", "main/gone_too.sav", "main/stays.sav")
	if n, err := deleteSaves(t.Context(), h.db, saveDir(dir), time.Now().Add(time.Hour)); n != 0 || err != nil {
		t.Errorf("of those deleted later there are %d, %v", n, err)
	}

	if n, err := deleteSaves(t.Context(), h.db, saveDir(filepath.Join(dir, "not-there")), time.Time{}); n != 0 || err != nil {
		t.Errorf("no save directory yet: %d %v", n, err)
	}

	// The running sweep does the same.
	markDeleted(t, h, "gone_too")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { newHousekeeping(h.db, h.cfg, noopLogger()).run(ctx, time.Millisecond); close(done) }()
	for end := time.Now().Add(5 * time.Second); slices.Contains(files(), "main/gone_too.sav"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the sweep did not delete the file")
		}
	}
	stop()
	<-done
}

// Whoever keeps the event records of a deleted character is told, and told
// again for a while.
func TestDeletedCharactersAreAnnounced(t *testing.T) {
	h, _ := newTestHandler(t)
	now := time.Now().UTC().Truncate(time.Second)
	ids := map[string]int64{}
	for name, ago := range map[string]time.Duration{"today": time.Hour, "last_week": 7 * 24 * time.Hour, "long_ago": 31 * 24 * time.Hour, "stays": 0} {
		insertTestAccount(t, h.db, name, "pw")
		var id int64
		if err := h.db.QueryRowContext(t.Context(), h.db.Rebind(`SELECT id FROM account WHERE username = ?`), name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
		if ago > 0 {
			if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(`UPDATE account SET deleted_at = ? WHERE id = ?`), now.Add(-ago), id); err != nil {
				t.Fatal(err)
			}
		}
	}
	notices := deletionNotices{}
	send := func(at time.Time, want ...string) {
		t.Helper()
		cap := capture(t)
		if err := notices.send(t.Context(), h.db, at); err != nil {
			t.Fatal(err)
		}
		var got, wanted []int64
		for _, env := range cap.envelopes {
			ev := env.GetAccountDeleted()
			if ev == nil || env.WorldId != 0 || env.Profile != "" || env.Revision != 0 || env.PortalAccountId != 0 {
				t.Errorf("event %v", env)
			}
			if env.AccountId == ids["today"] && ev.GetDeletedUnixMs() != now.Add(-time.Hour).UnixMilli() {
				t.Errorf("deleted at %d, want %d", ev.GetDeletedUnixMs(), now.Add(-time.Hour).UnixMilli())
			}
			got = append(got, env.AccountId)
		}
		for _, name := range want {
			wanted = append(wanted, ids[name])
		}
		slices.Sort(got)
		slices.Sort(wanted)
		if !slices.Equal(got, wanted) {
			t.Errorf("announced %v, want %v (%v)", got, wanted, want)
		}
	}
	send(now, "today", "last_week")
	send(now.Add(time.Hour))
	send(now.Add(24*time.Hour), "today", "last_week")
	send(now.Add(25 * time.Hour))
	send(now.Add(25*24*time.Hour), "today") // the other one is more than 30 days gone
	send(now.Add(31 * 24 * time.Hour))
	if len(notices) != 0 {
		t.Errorf("still remembers %v", notices)
	}
}

// A character whose account is deleted while it is still in the game does not
// come back to the hiscores when it leaves.
func TestDeletedCharacter_StaysOffTheHiscores(t *testing.T) {
	h, _ := newTestHandler(t)
	var xps [skill.Slots]int32
	for i := range xps {
		xps[i] = 10_000_000
	}
	for _, name := range []string{"gone", "stays"} {
		insertTestAccount(t, h.db, name, "pw")
	}
	markDeleted(t, h, "gone")
	for _, name := range []string{"gone", "stays"} {
		if _, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: name, Save: playersavetest.Make(100, xps)}); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]bool{"gone": false, "stays": true} {
		var n int
		if err := h.db.QueryRowContext(t.Context(), h.db.Rebind(
			`SELECT COUNT(*) FROM hiscore_large h JOIN account a ON a.id = h.account_id WHERE a.username = ?`), name).Scan(&n); err != nil || (n > 0) != want {
			t.Errorf("%s: %d rows, want any=%v (%v)", name, n, want, err)
		}
	}
}

// The account service said yes a moment before the account was deleted.
func TestPlayerLogin_AccountMode_DeletedCharacterIsRefused(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "gone", "pw")
	row, err := accountByUsername(t.Context(), h.db, "gone", "main")
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.AuthMode = AuthModeAccount
	h.acct = stubAccountClient(t, &stubAccountService{resp: &accountpb.VerifyGameLoginResponse{
		Result: accountpb.VerifyResult_VERIFY_RESULT_OK, GameAccountId: int64(row.ID), PortalAccountId: 9}})
	markDeleted(t, h, "gone")
	resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{SessionUuid: uuid.New().String(), NodeId: 1, Profile: "main", Username: "gone", Password: "pw", RemoteAddress: "192.0.2.1:1"})
	if err != nil || resp.Result != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
		t.Errorf("%v %v", resp, err)
	}
}

// Each round looks for the files of those who were deleted since the last one
// that went well.
func TestHousekeeping_Forget(t *testing.T) {
	h, dir := newTestHandler(t)
	for _, name := range []string{"first", "second"} {
		insertTestAccount(t, h.db, name, "pw")
		if err := saveDir(dir).replace("main", name+".sav", []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	k := newHousekeeping(h.db, h.cfg, noopLogger())
	now := time.Now()
	deleted := func(name string, at time.Time) {
		t.Helper()
		if _, err := h.db.Exec(h.db.Rebind(`UPDATE account SET deleted_at = ? WHERE username = ?`), at.UTC(), name); err != nil {
			t.Fatal(err)
		}
	}
	round := func(at time.Time, want ...string) {
		t.Helper()
		k.tidy(t.Context(), at)
		if got := files(t, dir); !slices.Equal(got, want) {
			t.Errorf("left %q, want %q", got, want)
		}
	}
	deleted("first", now.Add(-365*24*time.Hour)) // while no login service ran
	round(now, "main/second.sav")
	if !k.forgotten.Equal(now) {
		t.Errorf("forgotten = %v", k.forgotten)
	}
	deleted("second", now.Add(30*time.Minute))
	round(now.Add(time.Hour))
}

// The record of a login is kept as long as the operator says.
func TestHousekeeping_Sessions(t *testing.T) {
	h, _ := newTestHandler(t)
	id := int(insertTestAccount(t, h.db, "zezima", "pw"))
	now := time.Now().UTC()
	for _, ago := range []time.Duration{0, 29 * 24 * time.Hour, 31 * 24 * time.Hour} {
		session := uuid.New().String()
		if err := insertSession(t.Context(), h.db, h.db, session, id, "main", 1, 1, "192.0.2.1"); err != nil {
			t.Fatal(err)
		}
		if _, err := h.db.Exec(h.db.Rebind(`UPDATE session SET login_time = ? WHERE session_uuid = ?`), now.Add(-ago), session); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		retention time.Duration
		want      int
	}{{0, 3}, {30 * 24 * time.Hour, 2}, {24 * time.Hour, 1}} {
		h.cfg.SessionRetention = c.retention
		newHousekeeping(h.db, h.cfg, noopLogger()).tidy(t.Context(), now)
		var n int
		if err := h.db.QueryRow(`SELECT COUNT(*) FROM session`).Scan(&n); err != nil || n != c.want {
			t.Errorf("kept for %v: %d (%v), want %d", c.retention, n, err, c.want)
		}
	}
}

func TestConfig_SessionRetention(t *testing.T) {
	for retention, good := range map[time.Duration]bool{0: true, 24 * time.Hour: true, time.Hour: false, -time.Hour: false} {
		cfg := NewTestConfig()
		cfg.Enable = true
		cfg.SessionRetention = retention
		if err := cfg.Validate(); (err == nil) != good {
			t.Errorf("%v: %v", retention, err)
		}
	}
}
