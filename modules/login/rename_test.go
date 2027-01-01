package login

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/playersave/playersavetest"
	"github.com/zsrv/goscape/pkg/skill"
)

// renamed gives a character another name, as the account portal does.
func renamed(t *testing.T, h *handler, id int64, name string, heldFor time.Duration) error {
	t.Helper()
	tx, err := h.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := charname.Rename(t.Context(), h.db, tx, id, name, time.Now(), time.Now().Add(heldFor)); err != nil {
		return err
	}
	return tx.Commit()
}

// A character that is renamed goes on where it was, and what arrives late
// under the name it had neither harms it nor misses it.
func TestRenamedCharacter(t *testing.T) {
	h, _ := newTestHandler(t)
	alice := insertTestAccount(t, h.db, "alice", "pw")
	login := func(username string) (loginpb.LoginResult, []byte) {
		t.Helper()
		resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
			SessionUuid: uuid.New().String(),
			NodeId:      1, Profile: "main", NodeMembers: true, Username: username, Password: "pw", RemoteAddress: "192.168.1.1:1"})
		if err != nil {
			t.Fatal(err)
		}
		return resp.Result, resp.Save
	}
	logout := func(username string, save []byte) {
		t.Helper()
		resp, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: username, Save: save})
		if err != nil || !resp.Success {
			t.Fatalf("PlayerLogout: %v, %v", resp, err)
		}
	}
	autosave := func(username string, save []byte) {
		t.Helper()
		if _, err := h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{NodeId: 1, Profile: "main", Username: username, Save: save}); err != nil {
			t.Fatal(err)
		}
	}
	save := func(playtime int) []byte {
		return playersavetest.Make(int32(playtime), [skill.Slots]int32{})
	}
	saved := func(want []byte, what string) {
		t.Helper()
		if b, _ := os.ReadFile(filepath.Join(h.cfg.SavePath, "main", "alice.sav")); !bytes.Equal(b, want) {
			t.Error(what)
		}
	}
	files := func(want string) {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(h.cfg.SavePath, "main"))
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, e := range entries {
			if !e.IsDir() {
				got += e.Name() + " "
			}
		}
		if got != want {
			t.Errorf("files: %q, want %q", got, want)
		}
	}

	login("alice")
	if err := renamed(t, h, alice, "carol", time.Hour); err != charname.ErrInGame {
		t.Fatalf("renamed in the game: %v", err)
	}
	logout("alice", save(500))
	if err := renamed(t, h, alice, "carol", time.Hour); err != nil {
		t.Fatal(err)
	}

	// The old name is for nobody to log in with. That it is not simply taken
	// for a new player is because it is held: this handler registers whoever
	// comes.
	if got, _ := login("alice"); got != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
		t.Errorf("login with the old name: %v", got)
	}
	logout("alice", save(500)) // again, before she is back
	got, s := login("carol")
	if got != loginpb.LoginResult_LOGIN_RESULT_OK || !bytes.Equal(s, save(500)) {
		t.Fatalf("login with the new name: %v, %d bytes", got, len(s))
	}
	// Now she is in the game, on the same world even. What comes from before
	// must not log her out, nor go over her save.
	logout("alice", save(600))
	autosave("alice", save(610))
	saved(save(500), "what came late went over the save")
	if got, _ := login("carol"); got != loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN {
		t.Errorf("a late logout has logged her out: %v", got)
	}
	autosave("carol", save(700))
	files("alice.sav alice.sav.rejected ")
	saved(save(700), "the save is not the last one")
	logout("carol", save(800))

	// Staff who only know the old name, or whose world was late, still get at
	// the right one.
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if _, err := h.PlayerBan(t.Context(), &loginpb.PlayerBanRequest{Staff: "mod1", Username: "alice", Until: timestamppb.New(until)}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PlayerMute(t.Context(), &loginpb.PlayerMuteRequest{Staff: "mod1", Username: "alice", Until: timestamppb.New(until)}); err != nil {
		t.Fatal(err)
	}
	acc, err := accountByUsername(t.Context(), h.db, "carol", "main")
	if err != nil || !acc.BannedUntil.Time.Equal(until) || !acc.MutedUntil.Time.Equal(until) {
		t.Errorf("%+v, %v", acc, err)
	}
	var rows int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM portal_audit_log WHERE target = 'character:carol'`).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("%d rows in the audit log, %v", rows, err)
	}

	// Later somebody else is called that, and has nothing of hers.
	if _, err := h.db.Exec(`UPDATE former_name SET held_until = given_up_at`); err != nil {
		t.Fatal(err)
	}
	if got, s := login("alice"); got != loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER || s != nil {
		t.Fatalf("a new player with a name that was somebody's: %v, %d bytes", got, len(s))
	}
	logout("alice", save(5))
	saved(save(800), "the new player's save is where the other one's was")
	if got, s := login("alice"); got != loginpb.LoginResult_LOGIN_RESULT_OK || !bytes.Equal(s, save(5)) {
		t.Errorf("the new player comes back: %v, %d bytes", got, len(s))
	}
	logout("alice", save(6))

	// A deleted character's save goes by the name of the file as well.
	if _, err := h.db.Exec(h.db.Rebind(`UPDATE account SET deleted_at = ? WHERE username = 'carol'`), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if n, err := deleteSaves(t.Context(), h.db, h.saves(), time.Time{}); err != nil || n != 2 {
		t.Errorf("deleted %d, %v", n, err)
	}
	other, err := accountByUsername(t.Context(), h.db, "alice", "main")
	if err != nil {
		t.Fatal(err)
	}
	files(other.SaveName + ".sav ")
}

// The name can go between the check of the password and the login itself.
func TestPlayerLogin_RenamedMeanwhile(t *testing.T) {
	h, _ := newTestHandler(t)
	id := insertTestAccount(t, h.db, "alice", "pw")
	// ipBanned and accountByUsername come first; the save is looked for
	// inside the transaction. What renames her in between is a trigger on
	// what the login writes first.
	if _, err := h.db.Exec(`CREATE TRIGGER t BEFORE UPDATE OF username ON account WHEN NEW.username = 'alice' AND OLD.username = 'alice' BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Skip("this is SQLite's way to do it: ", err)
	}
	resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      1, Profile: "main", NodeMembers: true, Username: "alice", Password: "pw", RemoteAddress: "192.168.1.1:1"})
	if err != nil || resp.Result != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
		t.Errorf("%v, %v", resp, err)
	}
	if err := h.db.QueryRowContext(context.Background(), h.db.Rebind(`SELECT 1 FROM account_login WHERE account_id = ?`), id).Scan(new(int)); err != sql.ErrNoRows {
		t.Errorf("she is in the game all the same: %v", err)
	}
}
