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

	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// experienceLogin is a login service that keeps what is reported to it, and
// answers as the test has it.
type experienceLogin struct {
	*fakeLoginClient
	mu     sync.Mutex
	got    []*loginpb.ReportExperienceRequest
	answer func(ctx context.Context) error
}

func newExperienceLogin() *experienceLogin {
	l := &experienceLogin{fakeLoginClient: newFakeLoginClient()}
	l.reportExperience = func(ctx context.Context, req *loginpb.ReportExperienceRequest) error {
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

func (l *experienceLogin) set(answer func(ctx context.Context) error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.answer = answer
}

// says is the requests in short: "batch: account skill gained total level".
func (l *experienceLogin) says() (out []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, req := range l.got {
		s := fmt.Sprintf("%d:", req.Batch)
		for _, g := range req.Gains {
			s += fmt.Sprintf(" %d %s %d %d %d", g.AccountId, g.Skill, g.Gained, g.Total, g.Level)
		}
		out = append(out, s)
	}
	return out
}

// runExperience runs do beside a running experienceReports, in a time of its
// own, and returns what the login service got in all and what was logged.
func runExperience(t *testing.T, do func(e *experienceReports, login *experienceLogin)) (requests []string, log string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		var lines strings.Builder
		login := newExperienceLogin()
		e := newExperienceReports(login, 7, "beta", slog.New(slog.NewTextHandler(&lines, nil)))
		ctx, stop := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { e.run(ctx) })
		do(e, login)
		stop()
		wg.Wait()
		requests, log = login.says(), lines.String()
		for _, req := range login.got {
			if req.NodeId != 7 || req.Profile != "beta" || req.Source == "" || req.Source != login.got[0].Source {
				t.Errorf("reported %v", req)
			}
		}
	})
	return requests, log
}

func gained(e *experienceReports, account int64, skill string, total int64) {
	e.add(account, skill, 10, total, int(total/100), time.Now())
}

// What a player gains in a skill in an hour is one sum, sent once a minute.
func TestExperienceReports_AddsUp(t *testing.T) {
	got, log := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		gained(e, 1, "mining", 100)
		gained(e, 1, "mining", 200)
		gained(e, 2, "mining", 900)
		gained(e, 1, "attack", 300)
		time.Sleep(time.Minute - time.Second)
		if len(login.says()) != 0 {
			t.Error("reported within the minute")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		gained(e, 1, "mining", 400)
		time.Sleep(time.Hour) // nothing more is gained, and nothing more is said
	})
	if want := []string{"1: 1 attack 10 300 3 1 mining 20 200 2 2 mining 10 900 9", "2: 1 mining 10 400 4"}; !slices.Equal(got, want) || log != "" {
		t.Errorf("requests %q, want %q; log %s", got, want, log)
	}
	// Two hours are two sums.
	login := newExperienceLogin()
	e := newExperienceReports(login, 7, "beta", discardLogger())
	at := time.Date(2026, 12, 28, 12, 59, 59, 0, time.UTC)
	e.add(1, "mining", 10, 100, 1, at)
	e.add(1, "mining", 10, 200, 2, at.Add(time.Second))
	ctx, stop := context.WithCancel(t.Context())
	stop()
	e.run(ctx)
	if len(login.got) != 1 || len(login.got[0].Gains) != 2 {
		t.Fatalf("%v", login.got)
	}
	if g := login.got[0].Gains; g[0].Hour != at.Unix()/3600 || g[1].Hour != g[0].Hour+1 || !g[1].At.AsTime().Equal(at.Add(time.Second)) {
		t.Errorf("%v", g)
	}
}

// What cannot be sent is sent again, unchanged and with the same number; what
// is gained in the meantime waits for the next.
func TestExperienceReports_TriesAgain(t *testing.T) {
	got, _ := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		login.set(refuse(codes.Unavailable))
		gained(e, 1, "mining", 100)
		time.Sleep(time.Minute)
		synctest.Wait()
		gained(e, 1, "mining", 200)
		time.Sleep(time.Minute)
		synctest.Wait()
		login.set(nil)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
	})
	if want := []string{"1: 1 mining 10 100 1", "1: 1 mining 10 100 1", "1: 1 mining 10 100 1", "2: 1 mining 10 200 2"}; !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
}

// Many players' are several reports, and a login service that does not answer
// costs no more than so much memory.
func TestExperienceReports_Bounded(t *testing.T) {
	got, log := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		for i := range int64(experienceWaiting + 20) {
			gained(e, i, "mining", 100)
		}
		gained(e, 0, "mining", 200) // one that is there already is still added to
		time.Sleep(time.Minute)
		synctest.Wait()
	})
	if len(got) != experienceWaiting/experienceBatch || !strings.HasPrefix(got[0], "1: 0 mining 20 200 2 1 mining") || !strings.Contains(got[len(got)-1], fmt.Sprintf(" %d mining", experienceWaiting-1)) {
		t.Errorf("%d requests, the first %.80q", len(got), got[0])
	}
	if !strings.Contains(log, "were lost") || !strings.Contains(log, "gains=20") {
		t.Errorf("log: %s", log)
	}
}

func TestExperienceReports_OlderLoginService(t *testing.T) {
	got, log := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		login.set(refuse(codes.Unimplemented))
		gained(e, 1, "mining", 100)
		time.Sleep(time.Minute)
		synctest.Wait()
		gained(e, 1, "mining", 200)
		e.mu.Lock()
		if len(e.sums) != 0 {
			t.Error("gains are kept for nothing")
		}
		e.mu.Unlock()
		time.Sleep(time.Hour)
	})
	if len(got) != 1 || strings.Count(log, "older than this world") != 1 {
		t.Errorf("requests %q, log %s", got, log)
	}
}

func TestExperienceReports_Refused(t *testing.T) {
	got, log := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		login.set(refuse(codes.InvalidArgument))
		gained(e, 1, "mining", 100)
		time.Sleep(time.Minute)
		synctest.Wait()
		login.set(nil)
		gained(e, 1, "mining", 200)
		time.Sleep(time.Minute)
		synctest.Wait()
	})
	if want := []string{"1: 1 mining 10 100 1", "2: 1 mining 10 200 2"}; !slices.Equal(got, want) || !strings.Contains(log, "refused") {
		t.Errorf("requests %q, log %s", got, log)
	}
}

// What is left when the world ends is sent, also what was on its way; a login
// service that does not answer holds up the end for a moment only.
func TestExperienceReports_AtTheEnd(t *testing.T) {
	hangs := func(ctx context.Context) error { <-ctx.Done(); return status.FromContextError(ctx.Err()).Err() }
	var once sync.Once
	got, log := runExperience(t, func(e *experienceReports, login *experienceLogin) {
		login.set(func(ctx context.Context) (err error) {
			once.Do(func() { err = hangs(ctx) })
			return err
		})
		gained(e, 1, "mining", 100)
		time.Sleep(time.Minute)
		synctest.Wait()
		gained(e, 1, "mining", 200)
	})
	if want := []string{"1: 1 mining 10 100 1", "1: 1 mining 10 100 1", "2: 1 mining 10 200 2"}; !slices.Equal(got, want) || log != "" {
		t.Errorf("requests %q, want %q; log %s", got, want, log)
	}
	synctest.Test(t, func(t *testing.T) {
		var log strings.Builder
		login := newExperienceLogin()
		login.set(hangs)
		e := newExperienceReports(login, 7, "beta", slog.New(slog.NewTextHandler(&log, nil)))
		gained(e, 1, "mining", 100)
		ctx, stop := context.WithCancel(t.Context())
		stop()
		start := time.Now()
		e.run(ctx)
		if took := time.Since(start); took != experienceLastTry || !strings.Contains(log.String(), "reports=1") {
			t.Errorf("after %v: %s", took, log.String())
		}
	})
}

// What is gained by playing is reported, and what staff give is not.
func TestGainsAreReported(t *testing.T) {
	const attack = objtype.PlayerStatAttack
	p, _, s, _ := xpTestPlayer(t)
	login := newExperienceLogin()
	s.experienceReports = newExperienceReports(login, 7, "beta", discardLogger())
	tree := awardScript("[oploc1,_tree]", objtype.PlayerStatWoodcutting, 2000)
	before := time.Now().Unix() / 3600
	for range 2 {
		s.runScript(tree, p, nil, script.TriggerOpLoc1, true, nil, nil)
	}
	s.runScript(awardScript("[debugproc,maxme]", attack, 5000), p, nil, script.TriggerDebugProc, false, nil, nil)
	dispatchTeleCheat(t, p, "setstat attack 60")
	// What is taken away is no gain, and the login service would refuse it.
	p.recordXP(objtype.PlayerStatWoodcutting, xpCause{script: "x", rate: 1}, func() { p.stats[objtype.PlayerStatWoodcutting] -= 100 })
	p.accountID = 0
	s.runScript(awardScript("[oploc1,_rock]", objtype.PlayerStatMining, 5000), p, nil, script.TriggerOpLoc1, true, nil, nil)

	ctx, stop := context.WithCancel(t.Context())
	stop()
	s.experienceReports.run(ctx)
	var gained, total int64
	for _, req := range login.got {
		for _, g := range req.Gains {
			if g.AccountId != 991 || g.Skill != "woodcutting" || g.Hour < before || g.Hour > before+1 {
				t.Errorf("reported %v", g)
			}
			gained += g.Gained
			total = g.Total
		}
	}
	// Twice 200 points at the world's rate of 3.
	if gained != 12000 || total != 12000 {
		t.Errorf("gained %d of %d", gained, total)
	}

	// Without a login service there is nobody to tell.
	s.experienceReports = newExperienceReports(nil, 7, "beta", discardLogger())
	p.accountID = 991
	s.runScript(tree, p, nil, script.TriggerOpLoc1, true, nil, nil)
	s.experienceReports.run(t.Context())
}
