package friends

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/friendspb"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// TestInitialFriendlist_Order_TS pins the order of the friend list a player
// is sent on login to Engine-TS's getFriends
// (server/friend/FriendServerRepository.ts:130-159 @1d25566c).
//
// The expected lists were produced by running that class under bun, with
// its database query stubbed to return the friend list below, through the
// same sequence of logins and logouts. "name@world"; world 0 is offline or
// hidden.
func TestInitialFriendlist_Order_TS(t *testing.T) {
	db := createTestDB(t)
	repos := newRepositories(db)
	r := repos.get("main")
	log := noopLogger()
	h := &handler{repos: repos, subs: newSubscriptions(log), worldSubs: newWorldSubscriptions(log), cfg: Config{WorldPlayerLimit: 5, Profile: "main"}, log: log}

	b := jstring.ToBase37
	// The viewer's friend list, oldest first.
	friends := []string{"alice", "bob", "carol", "dave", "erin", "frank", "gina", "hank"}
	seedAccount(t, db, b("viewer"))
	for _, name := range friends {
		seedAccount(t, db, b(name))
	}
	seedAccount(t, db, b("stranger"))
	for _, name := range friends {
		if err := r.AddFriend(t.Context(), 291, b("viewer"), b(name)); err != nil {
			t.Fatalf("AddFriend(%s): %v", name, err)
		}
	}
	// The friend list is ordered by its created column, and these rows were
	// all created within the same moment. If the database did not break
	// that tie in insertion order there is no fixed list to build on.
	if got, err := r.GetFriends(t.Context(), b("viewer")); err != nil || len(got) != len(friends) {
		t.Fatalf("GetFriends: %v, %v", got, err)
	} else {
		for i, name := range friends {
			if got[i] != b(name) {
				t.Skipf("friend list did not come back in insertion order: %v", got)
			}
		}
	}

	for _, world := range []int32{1, 2, 7} {
		r.InitializeWorld(world, 5)
	}

	list := func() string {
		t.Helper()
		stream := newTestStream(t)
		if err := h.sendInitialFriendlist(t.Context(), "main", stream, b("viewer")); err != nil {
			t.Fatalf("sendInitialFriendlist: %v", err)
		}
		u := stream.recvWithin(t, 2*time.Second)
		fl, ok := u.Update.(*friendspb.FriendsUpdate_Friendlist)
		if !ok {
			t.Fatalf("update = %T, want FriendsUpdate_Friendlist", u.Update)
		}
		var out []string
		for _, e := range fl.Friendlist.Entries {
			out = append(out, fmt.Sprintf("%s@%d", jstring.FromBase37(e.Username37), e.WorldId))
		}
		return strings.Join(out, " ")
	}
	check := func(what, want string) {
		t.Helper()
		if got := list(); got != want {
			t.Errorf("%s:\n got %s\n TS  %s", what, got, want)
		}
	}

	const on, friendsOnly, off = 0, 1, 2

	r.Register(2, b("viewer"), on, 0)
	check("nobody else online",
		"alice@0 bob@0 carol@0 dave@0 erin@0 frank@0 gina@0 hank@0")

	// Online friends come first: by world, then by slot in the world's
	// player table. The rest follow in friend-list order.
	r.Register(7, b("dave"), on, 0)
	r.Register(2, b("hank"), on, 0)
	r.Register(1, b("carol"), on, 0)
	r.Register(2, b("bob"), on, 0)
	r.Register(2, b("stranger"), on, 0)
	check("dave@7 hank@2 carol@1 bob@2",
		"carol@1 hank@2 bob@2 dave@7 alice@0 erin@0 frank@0 gina@0")

	// Online but hidden (private chat off; private chat friends-only and
	// the viewer is not her friend) counts as offline, in list order.
	r.Register(1, b("erin"), off, 0)
	r.Register(1, b("gina"), friendsOnly, 0)
	r.Register(1, b("alice"), on, 0)
	check("erin (off), gina (friends) and alice join world 1",
		"carol@1 alice@1 hank@2 bob@2 dave@7 erin@0 frank@0 gina@0")

	// A login takes the first free slot: frank gets the one hank left, and
	// so is listed ahead of bob, who logged in before him.
	r.Unregister(b("hank"))
	r.Register(2, b("frank"), on, 0)
	check("hank leaves, frank takes his slot",
		"carol@1 alice@1 frank@2 bob@2 dave@7 erin@0 gina@0 hank@0")

	r.Unregister(b("carol"))
	r.Register(1, b("carol"), on, 0)
	check("carol relogs into the same slot",
		"carol@1 alice@1 frank@2 bob@2 dave@7 erin@0 gina@0 hank@0")
}
