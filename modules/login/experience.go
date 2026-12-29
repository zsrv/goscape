package login

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/loginpb"
)

// ReportExperience writes down what a world's players gained (goscape
// extension). As with ReportFeedEvents, this is where it reaches the database;
// what is kept is pkg/experience's to say.
func (h *handler) ReportExperience(ctx context.Context, req *loginpb.ReportExperienceRequest) (*emptypb.Empty, error) {
	if req.GetSource() == "" || req.GetBatch() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "a report needs a source and a number")
	}
	r := experience.Report{Source: req.GetSource(), Batch: req.GetBatch(), Profile: req.GetProfile()}
	for _, g := range req.GetGains() {
		if g.GetAccountId() == 0 || g.GetSkill() == "" || g.GetGained() <= 0 || !g.GetAt().IsValid() {
			return nil, status.Error(codes.InvalidArgument, "a gain needs an account, a skill, an amount and a time")
		}
		r.Gains = append(r.Gains, experience.Gain{AccountID: g.GetAccountId(), Skill: g.GetSkill(), Hour: g.GetHour(),
			Gained: g.GetGained(), Total: g.GetTotal(), Level: int(g.GetLevel()), At: g.GetAt().AsTime()})
	}
	if err := experience.Record(ctx, h.db, time.Now(), r); err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	return &emptypb.Empty{}, nil
}
