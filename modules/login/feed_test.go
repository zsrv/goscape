package login

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/loginpb"
)

func levelUpReport(id string, account int64, at time.Time, level int32) *loginpb.FeedEvent {
	return &loginpb.FeedEvent{EventId: id, AccountId: account, At: timestamppb.New(at), Kind: &loginpb.FeedEvent_LevelUp{
		LevelUp: &loginpb.FeedLevelUp{Skill: "mining", FromLevel: level - 2, ToLevel: level, TotalLevel: 700}}}
}

func TestReportFeedEvents(t *testing.T) {
	h, _ := newTestHandler(t)
	id := insertTestAccount(t, h.db, "zezima", "pw")
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	if err := feed.Serving(t.Context(), h.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	report := func(events ...*loginpb.FeedEvent) error {
		_, err := h.ReportFeedEvents(t.Context(), &loginpb.ReportFeedEventsRequest{NodeId: 7, Profile: "beta", Events: events})
		return err
	}
	unknown := &loginpb.FeedEvent{EventId: "newer", AccountId: id, At: timestamppb.New(at)}
	for range 2 { // the second time is one that was sent again
		if err := report(unknown, levelUpReport("a", id, at, 40)); err != nil {
			t.Fatal(err)
		}
	}
	p, err := feed.Read(t.Context(), h.db, time.Now(), 0, feed.Filter{}, 10)
	if err != nil || len(p.Events) != 1 {
		t.Fatalf("%+v (%v), want one event", p, err)
	}
	e := p.Events[0]
	var up feed.LevelUp
	if err := json.Unmarshal(e.Data, &up); err != nil {
		t.Fatal(err)
	}
	if want := (feed.LevelUp{Profile: "beta", Skill: "mining", Level: 40, PreviousLevel: 38, TotalLevel: 700}); up != want || !e.Time.Equal(at) || e.Player.Name != "Zezima" {
		t.Errorf("event %+v with %+v, want %+v", e, up, want)
	}

	for name, bad := range map[string]*loginpb.FeedEvent{
		"no id": levelUpReport("", id, at, 40), "no account": levelUpReport("b", 0, at, 40),
		"no time": {EventId: "c", AccountId: id, Kind: levelUpReport("c", id, at, 40).Kind},
	} {
		if err := report(bad); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.db.Close()
	if err := report(levelUpReport("d", id, at, 41)); status.Code(err) != codes.Internal {
		t.Errorf("without a database: %v", err)
	}
}

// The sweep that goes after deleted characters keeps the feed tidy as well.
func TestSweepTidiesTheFeed(t *testing.T) {
	h, dir := newTestHandler(t)
	id := insertTestAccount(t, h.db, "zezima", "pw")
	if err := feed.Serving(t.Context(), h.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.ExecContext(t.Context(), h.db.Rebind(`INSERT INTO feed_farewell (account_id, due_at) VALUES (?, ?)`), id, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { sweepDeleted(ctx, h.db, dir, noopLogger(), time.Hour); close(done) }()
	defer func() { stop(); <-done }()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		last, err := feed.Last(t.Context(), h.db)
		if err != nil {
			t.Fatal(err)
		}
		if last == 1 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the deletion was not announced")
		}
	}
}
