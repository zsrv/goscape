package login

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/loginpb"
)

// ReportFeedEvents writes down for the public event feed what happened to a
// world's players (goscape extension). The worlds have no database, so this is
// how it gets there; what may be known of it is pkg/feed's to say.
//
// A kind of event this service does not know, from a world that is newer, is
// left out: the world has nothing better to do with it than this has.
func (h *handler) ReportFeedEvents(ctx context.Context, req *loginpb.ReportFeedEventsRequest) (*emptypb.Empty, error) {
	reports := make([]feed.Report, 0, len(req.GetEvents()))
	for _, e := range req.GetEvents() {
		up := e.GetLevelUp()
		if up == nil {
			continue
		}
		if e.GetEventId() == "" || e.GetAccountId() == 0 || !e.GetAt().IsValid() {
			return nil, status.Error(codes.InvalidArgument, "an event needs an id, an account and a time")
		}
		reports = append(reports, feed.Report{
			ID:        e.GetEventId(),
			AccountID: e.GetAccountId(),
			At:        e.GetAt().AsTime(),
			LevelUp: feed.LevelUp{
				Profile:       req.GetProfile(),
				Skill:         up.GetSkill(),
				Level:         int(up.GetToLevel()),
				PreviousLevel: int(up.GetFromLevel()),
				TotalLevel:    int(up.GetTotalLevel()),
			},
		})
	}
	if err := feed.Publish(ctx, h.db, time.Now(), reports); err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	return &emptypb.Empty{}, nil
}
