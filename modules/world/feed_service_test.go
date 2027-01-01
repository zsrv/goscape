package world

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/goscape/goscape-services/pkg/dskit/services"
	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/cache"
)

// feedLoginServer is a login service at the other end of a real call.
type feedLoginServer struct {
	stubLoginServer
	got    chan *loginpb.ReportFeedEventsRequest
	gained chan *loginpb.ReportExperienceRequest
}

func (s *feedLoginServer) ReportFeedEvents(_ context.Context, req *loginpb.ReportFeedEventsRequest) (*emptypb.Empty, error) {
	s.got <- req
	return &emptypb.Empty{}, nil
}

func (s *feedLoginServer) ReportExperience(_ context.Context, req *loginpb.ReportExperienceRequest) (*emptypb.Empty, error) {
	s.gained <- req
	return &emptypb.Empty{}, nil
}

// A world that runs as the app runs it takes what is reported in it to the
// login service, and what is left when it stops as well.
func TestWorldService_SendsWhatIsReported(t *testing.T) {
	// A world that starts notes what its cache is like for the whole process.
	crcs := cache.CRC()
	t.Cleanup(func() { cache.SetCRCForTest(crcs) })
	t.Cleanup(cache.ResetPreloadForTest)

	lis := bufconn.Listen(64 * 1024)
	login := &feedLoginServer{got: make(chan *loginpb.ReportFeedEventsRequest, 10), gained: make(chan *loginpb.ReportExperienceRequest, 10)}
	srv := grpc.NewServer()
	loginpb.RegisterLoginServiceServer(srv, login)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	// The reference's cache, or the test is skipped: a world does not start
	// without one.
	cfg := bootConfig(t, brokenScriptPack(t, func(dat []byte) []byte { return dat }))
	cfg.Enable, cfg.Listener, cfg.ShutdownSaveTimeout = true, bufconn.Listen(1024), time.Minute
	cfg.NodeID, cfg.NodeProfile = 7, "beta"
	cfg.LoginServerEnabled, cfg.LoginServerAddress = true, "passthrough:///login"
	cfg.LoginServerDialer = func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }
	DisableSignalHandling(&cfg)
	w, err := New(cfg, discardLogger(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewWorldService(w.Server, w.GetLoginClient(), nil, func() []services.Service { return nil })
	if err := services.StartAndAwaitRunning(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	// An earlier one may come twice: the world stops before it has the answer,
	// and sends it again. It has an id, by which it counts once.
	arrives := func(id string) {
		t.Helper()
		for timeout := time.After(10 * time.Second); ; {
			select {
			case req := <-login.got:
				if req.NodeId != 7 || req.Profile != "beta" {
					t.Errorf("reported %v", req)
				}
				if slices.ContainsFunc(req.Events, func(e *loginpb.FeedEvent) bool { return e.EventId == id }) {
					return
				}
			case <-timeout:
				t.Fatalf("%s was not reported", id)
			}
		}
	}
	w.Server.feedReports.add(&loginpb.FeedEvent{EventId: "one"})
	arrives("one")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	w.Server.feedReports.add(&loginpb.FeedEvent{EventId: "the last"})
	w.Server.experienceReports.add(991, "mining", 10, 100, 1, time.Now())
	if err := services.StopAndAwaitTerminated(ctx, s); err != nil {
		t.Fatal(err)
	}
	arrives("the last")
	select {
	case req := <-login.gained:
		if req.NodeId != 7 || req.Profile != "beta" || len(req.Gains) != 1 || req.Gains[0].AccountId != 991 {
			t.Errorf("reported %v", req)
		}
	default:
		t.Error("what a player gained last was not reported")
	}
}
