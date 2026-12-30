package login

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/objtype"
)

// A world sends a logout until it hears that it arrived. When the answer to
// the first was lost, the player can be in another world by the time the
// second comes: it must neither end that session nor touch the save.
func TestPlayerLogout_TooLate(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "zezima", "pw")
	login := func(node int32) loginpb.LoginResult {
		t.Helper()
		resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
			NodeId: node, Profile: "main", NodeMembers: true, Username: "zezima", Password: "pw", RemoteAddress: "192.168.1.1:1",
		})
		if err != nil {
			t.Fatal(err)
		}
		return resp.Result
	}
	logout := func(node int32, save []byte) {
		t.Helper()
		resp, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: node, Profile: "main", Username: "zezima", Save: save})
		if err != nil || !resp.Success {
			t.Fatalf("PlayerLogout: %v, %v: the world would send it forever", resp, err)
		}
	}
	saved := func() []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(h.cfg.SavePath, "main", "zezima.sav"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	login(1)
	first := makeSaveWithStats(500, [objtype.PlayerStatCount]int32{})
	logout(1, first)
	logout(1, first) // the answer was lost, and the player is still away
	if !bytes.Equal(saved(), first) {
		t.Fatal("the save is not in place")
	}
	// The hop timer holds a player back who changes worlds; it is not what
	// this is about.
	if _, err := h.db.Exec(`UPDATE account_login SET logout_time = NULL`); err != nil {
		t.Fatal(err)
	}
	if got := login(2); got != loginpb.LoginResult_LOGIN_RESULT_OK {
		t.Fatalf("login to world 2: %v", got)
	}

	// More playtime than what is saved, so that it is not the rollback check
	// that keeps it out.
	logout(1, makeSaveWithStats(600, [objtype.PlayerStatCount]int32{}))
	if !bytes.Equal(saved(), first) {
		t.Error("a logout that came too late replaced the save of a player who is in another world")
	}
	if got := login(3); got != loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN {
		t.Errorf("login to world 3: %v; a logout that came too late has logged out the player in world 2", got)
	}

	last := makeSaveWithStats(700, [objtype.PlayerStatCount]int32{})
	logout(2, last)
	if !bytes.Equal(saved(), last) {
		t.Error("the save of the world the player was in is not in place")
	}
}

// Saves of one character that arrive together leave the newest, whichever is
// handled first.
func TestSavesOfOneCharacterTakeTurns(t *testing.T) {
	h, _ := newTestHandler(t)
	insertTestAccount(t, h.db, "zezima", "pw")
	for round := range 20 {
		newest := int32(100*round + 8)
		var wg sync.WaitGroup
		for i := range int32(8) {
			save := makeSaveWithStats(newest-i, [objtype.PlayerStatCount]int32{})
			wg.Go(func() {
				var err error
				if i == 0 {
					_, err = h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: "zezima", Save: save})
				} else {
					_, err = h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{Profile: "main", Username: "zezima", Save: save})
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		b, err := os.ReadFile(filepath.Join(h.cfg.SavePath, "main", "zezima.sav"))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := savePlaytime(b); got != newest {
			t.Fatalf("round %d: the save has a playtime of %d, want the newest, %d", round, got, newest)
		}
	}
}
