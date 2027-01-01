package world

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/goscape/goscape-services/pkg/loginpb"
)

const (
	// experienceEvery is how often what players gained is sent. A player who
	// trains gains something every few ticks, and the history is by the hour.
	experienceEvery = time.Minute
	// experienceWaiting is how much waits for a login service that does not
	// answer: what a player gained in a skill in an hour is one. More than that
	// is not kept, as the game does not hold on to memory for this.
	experienceWaiting = 50000
	// experienceBatch is how many are sent at once.
	experienceBatch = 500
	// experienceLastTry is how long the world's end waits for the last of them.
	experienceLastTry = 2 * time.Second
)

// experienceKey is what is added up: a player's gains in a skill in an hour,
// counted from the beginning of 1970.
type experienceKey struct {
	account int64
	skill   string
	hour    int64
}

type experienceSum struct {
	gained, total int64
	level         int
	at            time.Time
}

// experienceReports takes what players gain by playing to the login service,
// which has the database (goscape extension; pkg/experience keeps it). The tick
// only adds it up, and run sends the sums. A nil one, of a world without a
// login service, takes everything and does nothing.
type experienceReports struct {
	client  LoginClient
	nodeID  int32
	profile string
	log     *slog.Logger
	// source names this run of the world, and batch is the number of the last
	// report: by the two, one that is sent again is known.
	source string
	batch  int64

	mu   sync.Mutex
	sums map[experienceKey]*experienceSum
	lost int // gains, since the last line in the log about it
	off  bool
}

func newExperienceReports(client LoginClient, nodeID int32, profile string, log *slog.Logger) *experienceReports {
	if client == nil {
		return nil
	}
	return &experienceReports{client: client, nodeID: nodeID, profile: profile, log: log, source: uuid.New().String(), sums: map[experienceKey]*experienceSum{}}
}

// add notes that a player gained something, and what they have now. It never
// waits for anything but another add.
func (e *experienceReports) add(account int64, skill string, gained, total int64, level int, at time.Time) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.off {
		return
	}
	key := experienceKey{account, skill, at.Unix() / 3600}
	sum := e.sums[key]
	if sum == nil {
		if len(e.sums) >= experienceWaiting {
			e.lost++
			return
		}
		sum = &experienceSum{}
		e.sums[key] = sum
	}
	sum.gained += gained
	sum.total, sum.level, sum.at = total, level, at
}

// next takes the sums that there are, as the reports to send, the oldest hours
// first.
func (e *experienceReports) next() (reports [][]*loginpb.ExperienceGain) {
	e.mu.Lock()
	sums, lost := e.sums, e.lost
	e.sums, e.lost = map[experienceKey]*experienceSum{}, 0
	e.mu.Unlock()
	if lost > 0 {
		e.log.Warn("gains for the experience history were lost: the login service did not take them in time", slog.Int("gains", lost))
	}
	keys := slices.SortedFunc(maps.Keys(sums), func(a, b experienceKey) int {
		return cmp.Or(cmp.Compare(a.hour, b.hour), cmp.Compare(a.account, b.account), cmp.Compare(a.skill, b.skill))
	})
	for some := range slices.Chunk(keys, experienceBatch) {
		var gains []*loginpb.ExperienceGain
		for _, k := range some {
			s := sums[k]
			gains = append(gains, &loginpb.ExperienceGain{AccountId: k.account, Skill: k.skill, Hour: k.hour,
				Gained: s.gained, Total: s.total, Level: int32(s.level), At: timestamppb.New(s.at)})
		}
		reports = append(reports, gains)
	}
	return reports
}

// run sends what players gained, once a minute until ctx ends and then what is
// left. A report is tried until it arrives, and only then is there another:
// what is gained in the meantime is added up for that one, so a login service
// that is away for an hour costs little.
func (e *experienceReports) run(ctx context.Context) {
	if e == nil {
		return
	}
	var reports [][]*loginpb.ExperienceGain
	tick := time.NewTicker(experienceEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			continue
		case <-tick.C:
		}
		if len(reports) == 0 {
			reports = e.next()
		}
		for len(reports) > 0 && e.send(ctx, bridgeCallTimeout, reports[0]) {
			reports = reports[1:]
		}
	}
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), experienceLastTry)
	defer cancel()
	for reports = append(reports, e.next()...); len(reports) > 0; reports = reports[1:] {
		if !e.send(last, experienceLastTry, reports[0]) {
			e.log.Warn("the world ends with reports for the experience history that the login service did not take", slog.Int("reports", len(reports)))
			return
		}
	}
}

// send reports whether the report is done with: it arrived, or it never will.
func (e *experienceReports) send(ctx context.Context, timeout time.Duration, gains []*loginpb.ExperienceGain) bool {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := e.client.ReportExperience(callCtx, &loginpb.ReportExperienceRequest{NodeId: e.nodeID, Profile: e.profile, Source: e.source, Batch: e.batch + 1, Gains: gains})
	switch status.Code(err) {
	case codes.OK:
	case codes.Unimplemented:
		e.log.Info("the login service is older than this world and has no experience history; nothing is reported to it")
		e.mu.Lock()
		defer e.mu.Unlock()
		e.off, e.sums = true, nil
	case codes.InvalidArgument:
		e.log.Warn("the login service refused a report for the experience history", slog.Int("gains", len(gains)), slog.Any("err", err))
	default:
		if ctx.Err() == nil {
			e.log.Debug("report for the experience history not sent; trying again", slog.Any("err", err))
		}
		return false
	}
	e.batch++
	return true
}
