package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/objtype"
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
		if n, err := deleteSaves(t.Context(), h.db, dir); n != want || err != nil {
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
	// A world that still had the character saves it once more.
	write("main/gone.sav")
	run(1, "gone.sav", "main/gone_too.sav", "main/stays.sav")

	if n, err := deleteSaves(t.Context(), h.db, filepath.Join(dir, "not-there")); n != 0 || err != nil {
		t.Errorf("no save directory yet: %d %v", n, err)
	}

	// The running sweep does the same.
	markDeleted(t, h, "gone_too")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { sweepDeleted(ctx, h.db, dir, noopLogger(), time.Millisecond); close(done) }()
	for end := time.Now().Add(5 * time.Second); slices.Contains(files(), "main/gone_too.sav"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the sweep did not delete the file")
		}
	}
	stop()
	<-done
}

// A character whose account is deleted while it is still in the game does not
// come back to the hiscores when it leaves.
func TestDeletedCharacter_StaysOffTheHiscores(t *testing.T) {
	h, _ := newTestHandler(t)
	var xps [objtype.PlayerStatCount]int32
	for i := range xps {
		xps[i] = 10_000_000
	}
	for _, name := range []string{"gone", "stays"} {
		insertTestAccount(t, h.db, name, "pw")
	}
	markDeleted(t, h, "gone")
	for _, name := range []string{"gone", "stays"} {
		if _, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: name, Save: makeSaveWithStats(100, xps)}); err != nil {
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
	resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{NodeId: 1, Profile: "main", Username: "gone", Password: "pw", RemoteAddress: "192.0.2.1:1"})
	if err != nil || resp.Result != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
		t.Errorf("%v %v", resp, err)
	}
}
