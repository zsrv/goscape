package login

import (
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/loginpb"
)

func TestReportExperience(t *testing.T) {
	h, _ := newTestHandler(t)
	id := insertTestAccount(t, h.db, "zezima", "pw")
	at := time.Now().UTC().Truncate(time.Second)
	hour := experience.Hour(at)
	if err := experience.Serving(t.Context(), h.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	gain := func(change func(*loginpb.ExperienceGain)) *loginpb.ExperienceGain {
		g := &loginpb.ExperienceGain{AccountId: id, Skill: "mining", Hour: hour, Gained: 175, Total: 13400, Level: 30, At: timestamppb.New(at)}
		change(g)
		return g
	}
	good := gain(func(*loginpb.ExperienceGain) {})
	for name, bad := range map[string]*loginpb.ReportExperienceRequest{
		"no source":  {Batch: 1, Gains: []*loginpb.ExperienceGain{good}},
		"no number":  {Source: "w", Gains: []*loginpb.ExperienceGain{good}},
		"no account": {Source: "w", Batch: 1, Gains: []*loginpb.ExperienceGain{good, gain(func(g *loginpb.ExperienceGain) { g.AccountId = 0 })}},
		"no skill":   {Source: "w", Batch: 1, Gains: []*loginpb.ExperienceGain{gain(func(g *loginpb.ExperienceGain) { g.Skill = "" })}},
		"no amount":  {Source: "w", Batch: 1, Gains: []*loginpb.ExperienceGain{gain(func(g *loginpb.ExperienceGain) { g.Gained = 0 })}},
		"no time":    {Source: "w", Batch: 1, Gains: []*loginpb.ExperienceGain{gain(func(g *loginpb.ExperienceGain) { g.At = nil })}},
	} {
		if _, err := h.ReportExperience(t.Context(), bad); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	report := &loginpb.ReportExperienceRequest{NodeId: 7, Profile: "beta", Source: "w", Batch: 1, Gains: []*loginpb.ExperienceGain{good}}
	for range 2 { // the second time is one that was sent again
		if _, err := h.ReportExperience(t.Context(), report); err != nil {
			t.Fatal(err)
		}
	}
	list, _, err := experience.Read(t.Context(), h.db, experience.Query{AccountID: id, Profile: "beta", To: hour + 1, Limit: 10})
	want := experience.Interval{Place: experience.Place{Hour: hour, Skill: "mining"}, Gained: 175, Total: 13400, Level: 30}
	if err != nil || len(list) != 1 || list[0] != want {
		t.Errorf("%+v %v, want %+v", list, err, want)
	}
	h.db.Close()
	report.Batch = 2
	if _, err := h.ReportExperience(t.Context(), report); status.Code(err) != codes.Internal {
		t.Errorf("without a database: %v", err)
	}
}
