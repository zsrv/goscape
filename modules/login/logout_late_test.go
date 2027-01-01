package login

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/playersave"
	"github.com/zsrv/goscape/pkg/playersave/playersavetest"
	"github.com/zsrv/goscape/pkg/skill"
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
			SessionUuid: uuid.New().String(),
			NodeId:      node, Profile: "main", NodeMembers: true, Username: "zezima", Password: "pw", RemoteAddress: "192.168.1.1:1",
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
	first := playersavetest.Make(500, [skill.Slots]int32{})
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
	logout(1, playersavetest.Make(600, [skill.Slots]int32{}))
	if !bytes.Equal(saved(), first) {
		t.Error("a logout that came too late replaced the save of a player who is in another world")
	}
	if got := login(3); got != loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN {
		t.Errorf("login to world 3: %v; a logout that came too late has logged out the player in world 2", got)
	}

	last := playersavetest.Make(700, [skill.Slots]int32{})
	logout(2, last)
	if !bytes.Equal(saved(), last) {
		t.Error("the save of the world the player was in is not in place")
	}
}

// Saves of one character that arrive together leave the newest, whichever is
// handled first.
func TestSavesOfOneCharacterTakeTurns(t *testing.T) {
	h, _ := newTestHandler(t)
	id := int(insertTestAccount(t, h.db, "zezima", "pw"))
	for round := range 20 {
		playing(t, h.db, id, "main", 1)
		newest := int32(100*round + 8)
		var wg sync.WaitGroup
		for i := range int32(8) {
			save := playersavetest.Make(newest-i, [skill.Slots]int32{})
			wg.Go(func() {
				var err error
				if i == 0 {
					_, err = h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: "zezima", Save: save})
				} else {
					_, err = h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{NodeId: 1, Profile: "main", Username: "zezima", Save: save})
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
		if got, _ := playersave.Playtime(b); got != newest {
			t.Fatalf("round %d: the save has a playtime of %d, want the newest, %d", round, got, newest)
		}
	}
}

// A logout that is sent again can be handled beside the player's login to the
// next world. Whichever is first: once the player is in there, they are.
func TestPlayerLogout_BesideTheNextLogin(t *testing.T) {
	h, _ := newTestHandler(t)
	h.cfg.NodeHopTime = 0
	id := int(insertTestAccount(t, h.db, "zezima", "pw"))
	for round := range 60 {
		save := makeValidSave(int32(500 + round))
		logout := func() {
			if _, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: "zezima", Save: save}); err != nil {
				t.Error(err)
			}
		}
		playing(t, h.db, id, "main", 1)
		logout()
		var wg sync.WaitGroup
		wg.Go(func() { time.Sleep(time.Duration(round%20) * 200 * time.Microsecond); logout() })
		wg.Go(func() {
			if got := tryLogin(t, h, 2); got != loginpb.LoginResult_LOGIN_RESULT_OK {
				t.Errorf("login to world 2: %v", got)
			}
		})
		wg.Wait()
		if row, err := accountByID(t.Context(), h.db, int64(id), "main"); err != nil || row.LoggedIn != 1 || row.NodeID != 2 {
			t.Fatalf("round %d: logged in %d, world %d (%v), want 1, 2", round, row.LoggedIn, row.NodeID, err)
		}
		left(t, h.db, id, "main", 2)
	}
}

// Two login services on one database let a character into one world.
func TestPlayerLogin_TwoServices(t *testing.T) {
	a, _ := newTestHandler(t)
	a.cfg.NodeHopTime = 0
	id := int(insertTestAccount(t, a.db, "zezima", "pw"))
	b := &handler{db: a.db, cfg: a.cfg, log: a.log}
	for range 40 {
		var wg sync.WaitGroup
		var got [2]loginpb.LoginResult
		for i, h := range []*handler{a, b} {
			wg.Go(func() { got[i] = tryLogin(t, h, int32(i+1)) })
		}
		wg.Wait()
		in := 0
		for _, r := range got {
			if r == loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER {
				in++
			} else if r != loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN {
				t.Errorf("login: %v", r)
			}
		}
		if in != 1 {
			t.Fatalf("let into %d worlds: %v", in, got)
		}
		if _, err := a.db.Exec(a.db.Rebind(`UPDATE account_login SET logged_in = 0 WHERE account_id = ?`), id); err != nil {
			t.Fatal(err)
		}
	}
}

// tryLogin logs zezima into a world.
func tryLogin(t *testing.T, h *handler, node int32) loginpb.LoginResult {
	resp, err := h.PlayerLogin(t.Context(), &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(), NodeId: node, Profile: "main", NodeMembers: true,
		Username: "zezima", Password: "pw", RemoteAddress: "192.168.1.1:1",
	})
	if err != nil {
		t.Error(err)
		return loginpb.LoginResult_LOGIN_RESULT_UNSPECIFIED
	}
	return resp.Result
}

// An autosave is kept of a character that is in the world that sends it, and
// of no other.
func TestPlayerAutosave_OfAPlayerWhoHasLeft(t *testing.T) {
	h, _ := newTestHandler(t)
	id := int(insertTestAccount(t, h.db, "zezima", "pw"))
	autosave := func(node, playtime int32) {
		t.Helper()
		if _, err := h.PlayerAutosave(t.Context(), &loginpb.PlayerAutosaveRequest{NodeId: node, Profile: "main", Username: "zezima", Save: makeValidSave(playtime)}); err != nil {
			t.Fatal(err)
		}
	}
	saved := func(want int32) {
		t.Helper()
		b, err := h.saves().read("main", "zezima.sav")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := playersave.Playtime(b); got != want {
			t.Errorf("the save has a playtime of %d, want %d", got, want)
		}
	}
	playing(t, h.db, id, "main", 1)
	autosave(1, 100)
	saved(100)
	if _, err := h.PlayerLogout(t.Context(), &loginpb.PlayerLogoutRequest{NodeId: 1, Profile: "main", Username: "zezima", Save: makeValidSave(200)}); err != nil {
		t.Fatal(err)
	}
	autosave(1, 300) // it has left
	saved(200)
	playing(t, h.db, id, "main", 2)
	autosave(1, 300) // it is in world 2
	saved(200)
	autosave(2, 300)
	saved(300)
	markDeleted(t, h, "zezima")
	autosave(2, 400)
	saved(300)
}
