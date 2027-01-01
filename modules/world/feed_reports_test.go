package world

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// feedLogin is a login service that keeps what is reported to it, and answers
// as the test has it.
type feedLogin struct {
	*fakeLoginClient
	mu     sync.Mutex
	got    []*loginpb.ReportFeedEventsRequest
	answer func(ctx context.Context) error
}

func newFeedLogin() *feedLogin {
	l := &feedLogin{fakeLoginClient: newFakeLoginClient()}
	l.reportFeed = func(ctx context.Context, req *loginpb.ReportFeedEventsRequest) error {
		l.mu.Lock()
		l.got = append(l.got, req)
		answer := l.answer
		l.mu.Unlock()
		if answer == nil {
			return nil
		}
		return answer(ctx)
	}
	return l
}

func (l *feedLogin) set(answer func(ctx context.Context) error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.answer = answer
}

// ids is the ids of the events in each request.
func (l *feedLogin) ids() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, req := range l.got {
		var ids []string
		for _, e := range req.Events {
			ids = append(ids, e.EventId)
		}
		out = append(out, strings.Join(ids, " "))
	}
	return out
}

func refuse(code codes.Code) func(context.Context) error {
	return func(context.Context) error { return status.Error(code, "no") }
}

// runFeed runs do beside a running feedReports, in a time of its own, and
// returns what the login service got in all and what was logged.
func runFeed(t *testing.T, do func(f *feedReports, login *feedLogin)) (requests []string, log string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var lines strings.Builder
		login := newFeedLogin()
		f := newFeedReports(login, 7, "beta", slog.New(slog.NewTextHandler(&lines, nil)))
		ctx, stop := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { f.run(ctx) })
		do(f, login)
		stop()
		wg.Wait()
		requests, log = login.ids(), lines.String()
	})
	return requests, log
}

func feedEvents(f *feedReports, from, to int) {
	for i := from; i <= to; i++ {
		f.add(&loginpb.FeedEvent{EventId: fmt.Sprint(i)})
	}
}

// What cannot be sent is sent again, unchanged and in order, and waits longer
// each time.
func TestFeedReports_TriesAgain(t *testing.T) {
	got, _ := runFeed(t, func(f *feedReports, login *feedLogin) {
		feedEvents(f, 1, 1)
		synctest.Wait()
		login.set(refuse(codes.Unavailable))
		feedEvents(f, 2, 2)
		synctest.Wait()
		feedEvents(f, 3, 4)
		time.Sleep(2500 * time.Millisecond) // the second try after one second, the third after two more
		login.set(nil)
		time.Sleep(time.Second)
		feedEvents(f, 5, 5)
		synctest.Wait()
	})
	if want := []string{"1", "2", "2", "2", "3 4", "5"}; !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
}

func TestFeedReports_WaitsNoLongerThanAMinute(t *testing.T) {
	got, _ := runFeed(t, func(f *feedReports, login *feedLogin) {
		login.set(refuse(codes.Internal))
		feedEvents(f, 1, 1)
		time.Sleep(time.Hour)
		login.set(nil)
	})
	// 1, 2, 4, 8, 16, 32 seconds, and then one a minute.
	if len(got) < 60 || len(got) > 70 {
		t.Errorf("%d tries in an hour", len(got))
	}
}

// A login service that does not answer costs no more than so much memory, and
// the newest are the ones that are kept.
func TestFeedReports_Bounded(t *testing.T) {
	got, log := runFeed(t, func(f *feedReports, login *feedLogin) {
		login.set(refuse(codes.Unavailable))
		feedEvents(f, 0, 0)
		synctest.Wait()
		feedEvents(f, 1, feedWaiting+50)
		login.set(nil)
		time.Sleep(time.Minute)
	})
	got = got[1:] // the one that failed
	if len(got) != 1+feedWaiting/feedBatch || got[0] != "0" || !strings.HasPrefix(got[1], "51 52 ") || !strings.HasSuffix(got[len(got)-1], fmt.Sprint(" ", feedWaiting+50)) {
		t.Errorf("requests %.200q", got)
	}
	for _, r := range got[1:] {
		if n := len(strings.Fields(r)); n != feedBatch {
			t.Errorf("%d reports in one request, want %d", n, feedBatch)
		}
	}
	if !strings.Contains(log, "were lost") || !strings.Contains(log, "reports=50") {
		t.Errorf("log: %s", log)
	}
}

// An older login service is asked once.
func TestFeedReports_OlderLoginService(t *testing.T) {
	got, log := runFeed(t, func(f *feedReports, login *feedLogin) {
		login.set(refuse(codes.Unimplemented))
		feedEvents(f, 1, 1)
		synctest.Wait()
		feedEvents(f, 2, 3)
		time.Sleep(time.Hour)
		if len(f.waiting) != 0 {
			t.Errorf("%d reports are kept for nothing", len(f.waiting))
		}
	})
	if !slices.Equal(got, []string{"1"}) || strings.Count(log, "older than this world") != 1 {
		t.Errorf("requests %q, log %s", got, log)
	}
}

// What will never be taken does not hold up the rest.
func TestFeedReports_Refused(t *testing.T) {
	got, log := runFeed(t, func(f *feedReports, login *feedLogin) {
		login.set(refuse(codes.InvalidArgument))
		feedEvents(f, 1, 1)
		synctest.Wait()
		login.set(nil)
		feedEvents(f, 2, 2)
		synctest.Wait()
	})
	if !slices.Equal(got, []string{"1", "2"}) || !strings.Contains(log, "refused") {
		t.Errorf("requests %q, log %s", got, log)
	}
}

// What is left when the world ends is sent, also what was on its way; a login
// service that does not answer holds up the end for a moment only.
func TestFeedReports_AtTheEnd(t *testing.T) {
	hangs := func(ctx context.Context) error { <-ctx.Done(); return status.FromContextError(ctx.Err()).Err() }
	t.Run("sent", func(t *testing.T) {
		var once sync.Once
		got, log := runFeed(t, func(f *feedReports, login *feedLogin) {
			login.set(func(ctx context.Context) (err error) {
				once.Do(func() { err = hangs(ctx) })
				return err
			})
			feedEvents(f, 1, 1)
			synctest.Wait()
			feedEvents(f, 2, 3)
		})
		if want := []string{"1", "1", "2 3"}; !slices.Equal(got, want) || log != "" {
			t.Errorf("requests %q, want %q; log %s", got, want, log)
		}
	})
	t.Run("only waiting", func(t *testing.T) {
		login := newFeedLogin()
		f := newFeedReports(login, 7, "beta", discardLogger())
		feedEvents(f, 1, 2)
		ctx, stop := context.WithCancel(t.Context())
		stop()
		f.run(ctx)
		if got := login.ids(); !slices.Equal(got, []string{"1 2"}) {
			t.Errorf("requests %q", got)
		}
	})
	t.Run("not taken", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var log strings.Builder
			login := newFeedLogin()
			login.set(hangs)
			f := newFeedReports(login, 7, "beta", slog.New(slog.NewTextHandler(&log, nil)))
			feedEvents(f, 1, feedBatch+3)
			ctx, stop := context.WithCancel(t.Context())
			stop()
			start := time.Now()
			f.run(ctx)
			if took := time.Since(start); took != feedLastTry || !strings.Contains(log.String(), "reports=103") {
				t.Errorf("after %v: %s", took, log.String())
			}
		})
	})
}

// A level that was reached by playing is reported, and one that staff gave is
// not.
func TestLevelUpsAreReported(t *testing.T) {
	const attack = objtype.PlayerStatAttack
	p, _, s, _ := xpTestPlayer(t)
	login := newFeedLogin()
	s.feedReports = newFeedReports(login, 7, "beta", discardLogger())
	tree := awardScript("[oploc1,_tree]", objtype.PlayerStatWoodcutting, 2000)

	s.runScript(tree, p, nil, script.TriggerOpLoc1, true, nil, nil) // level 1 to 6
	s.runScript(awardScript("[debugproc,maxme]", attack, 5000), p, nil, script.TriggerDebugProc, false, nil, nil)
	dispatchTeleCheat(t, p, "setstat attack 60")
	s.runScript(awardScript("[oploc1,_tree]", objtype.PlayerStatWoodcutting, 1), p, nil, script.TriggerOpLoc1, true, nil, nil)
	p.accountID = 0
	s.runScript(awardScript("[oploc1,_rock]", objtype.PlayerStatMining, 5000), p, nil, script.TriggerOpLoc1, true, nil, nil)

	ctx, stop := context.WithCancel(t.Context())
	stop()
	s.feedReports.run(ctx)
	if len(login.got) != 1 || len(login.got[0].Events) != 1 {
		t.Fatalf("reported %v, want one event", login.got)
	}
	req := login.got[0]
	e := req.Events[0]
	// 18 skills at 1, hitpoints at 10 and this one.
	want := &loginpb.FeedLevelUp{Skill: "woodcutting", FromLevel: 1, ToLevel: 6, TotalLevel: 34}
	if req.NodeId != 7 || req.Profile != "beta" || e.EventId == "" || e.AccountId != 991 || time.Since(e.At.AsTime()).Abs() > time.Minute || !proto.Equal(e.GetLevelUp(), want) {
		t.Errorf("reported %v, want %v", req, want)
	}

	// Without a login service there is nobody to tell.
	s.feedReports = newFeedReports(nil, 7, "beta", discardLogger())
	p.accountID = 991
	s.runScript(awardScript("[oploc1,_rock]", objtype.PlayerStatMining, 5000), p, nil, script.TriggerOpLoc1, true, nil, nil)
	s.feedReports.run(t.Context())
}
