package friends

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/friendspb"
)

func said(m string) *friendspb.PrivateMessageDelivery {
	return &friendspb.PrivateMessageDelivery{Chat: m}
}

// waits says what waits for a player: "200" for a friend who may be seen,
// "-200" for one who may not, and the text of a message.
func waits(sub *subscriber) string {
	var all []string
	for _, n := range sub.take() {
		switch {
		case n.message != nil:
			all = append(all, n.message.Chat)
		case n.visible:
			all = append(all, fmt.Sprint(n.friend))
		default:
			all = append(all, fmt.Sprint("-", n.friend))
		}
	}
	return strings.Join(all, " ")
}

func TestSubscriptions(t *testing.T) {
	s := newSubscriptions(noopLogger())
	a, b := newSubscriber("main", 1, 100), newSubscriber("main", 1, 100)
	other := newSubscriber("beta", 1, 100)
	s.register(a)
	s.register(other)
	s.friend("main", 100, 200, true)
	s.message("main", 100, said("hello"))
	s.friend("main", 300, 200, true) // nobody listens
	if got := waits(a); got != "200 hello" {
		t.Errorf("waiting: %q", got)
	}
	if got := waits(other); got != "" {
		t.Errorf("waiting in the other profile: %q", got)
	}
	if got := s.listening("main", []uint64{50, 100, 300}); !slices.Equal(got, []uint64{100}) {
		t.Errorf("listening: %d", got)
	}

	// Another stream for the same player takes the place of the first.
	s.register(b)
	select {
	case <-a.done:
	default:
		t.Error("the first stream goes on")
	}
	s.deregister(a) // the first ends after the second has begun
	s.friend("main", 100, 200, false)
	if got := waits(b); got != "-200" {
		t.Errorf("waiting for the second: %q", got)
	}
	s.deregister(b)
	s.friend("main", 100, 200, true)
	if got := waits(b); got != "" {
		t.Errorf("waiting after the end: %q", got)
	}
}

func TestSubscriptions_CloseAll(t *testing.T) {
	s := newSubscriptions(noopLogger())
	a := newSubscriber("main", 1, 100)
	b := newSubscriber("main", 1, 200)
	s.register(a)
	s.register(b)
	s.closeAll()
	for _, sub := range []*subscriber{a, b} {
		if err := sub.serve(t.Context(), nil, nil); err != nil {
			t.Error(err)
		}
	}
	if len(s.by) != 0 {
		t.Errorf("%d subscribers left", len(s.by))
	}
	s.register(newSubscriber("main", 1, 100)) // closes nothing twice
	s.closeAll()
}

// A friend waits once, however often something changed, and a player is told
// where the friend is when it is sent and not when it changed. Messages have a
// limit, and their number does not cost the news of a friend.
func TestSubscriber_Queue(t *testing.T) {
	var log bytes.Buffer
	s := newSubscriptions(slog.New(slog.NewTextHandler(&log, nil)))
	sub := newSubscriber("main", 1, 100)
	s.register(sub)
	for i := range 1000 {
		s.friend("main", 100, 200+uint64(i%3), i%2 == 0)
	}
	for i := range maxWaitingMessages + 1 {
		s.message("main", 100, said(fmt.Sprint("m", i)))
	}
	s.friend("main", 100, 300, true)
	if n := strings.Count(log.String(), "a private message was lost"); n != 1 {
		t.Errorf("%d messages lost, want 1", n)
	}

	ctx, end := context.WithCancel(t.Context())
	defer end()
	var got []string
	err := sub.serve(ctx, func(u *friendspb.FriendsUpdate) error {
		if m := u.GetPrivateMessage(); m != nil {
			got = append(got, m.Chat)
			return nil
		}
		e := u.GetFriendlist().Entries
		got = append(got, fmt.Sprint(e[0].Username37, "@", e[0].WorldId))
		if e[0].Username37 == 300 {
			end()
		}
		return nil
	}, func(uint64) int32 { return 7 })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3+maxWaitingMessages+1 {
		t.Fatalf("%d sent", len(got))
	}
	if got := strings.Join(got[:5], " "); got != "200@0 201@0 202@7 m0 m1" {
		t.Errorf("sent first: %s", got)
	}
}
