package world

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

// LoginClient is the world-side interface to the login service.
// Production impl: grpcLoginClient (this file). Test impl:
// fakeLoginClient (login_client_fake_test.go).
type LoginClient interface {
	WorldStartup(ctx context.Context, nodeID int32, profile string) error
	PlayerLogin(ctx context.Context, req *loginpb.PlayerLoginRequest) (*loginpb.PlayerLoginResponse, error)
	PlayerLogout(ctx context.Context, req *loginpb.PlayerLogoutRequest) (*loginpb.PlayerLogoutResponse, error)
	PlayerAutosave(ctx context.Context, req *loginpb.PlayerAutosaveRequest)
	PlayerForceLogout(ctx context.Context, req *loginpb.PlayerForceLogoutRequest) error
	PlayerBan(ctx context.Context, req *loginpb.PlayerBanRequest) error
	PlayerMute(ctx context.Context, req *loginpb.PlayerMuteRequest) error
	ReportFeedEvents(ctx context.Context, req *loginpb.ReportFeedEventsRequest) error
	ReportExperience(ctx context.Context, req *loginpb.ReportExperienceRequest) error
	Close() error
}

// grpcLoginClient wraps the gRPC connection to the login server.
type grpcLoginClient struct {
	conn   *grpc.ClientConn
	client loginpb.LoginServiceClient
	log    *slog.Logger
}

// NewLoginClient creates a non-blocking gRPC client to the login server.
// grpc.NewClient does not block — connection is established lazily with automatic retry.
// Extra dial options are appended last, so an embedder can supply
// grpc.WithContextDialer to run the RPC over an in-memory transport.
func NewLoginClient(addr string, log *slog.Logger, opts ...grpc.DialOption) (LoginClient, error) {
	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		worldClientKeepalive(),
		worldClientReconnect(),
	}, opts...)
	conn, err := grpc.NewClient(addr, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("grpc dial login server: %w", err)
	}
	return &grpcLoginClient{
		conn:   conn,
		client: loginpb.NewLoginServiceClient(conn),
		log:    log,
	}, nil
}

// Close releases the gRPC connection.
func (c *grpcLoginClient) Close() error {
	return c.conn.Close()
}

// WorldStartup notifies the login server that this world is starting.
// Clears any stale sessions from a previous (ungraceful) shutdown. Returns
// the RPC error (in addition to logging it) so the caller can retry —
// arch-29.3: this is the only mechanism that clears stale
// account_login.logged_in rows, so a swallowed failure here used to strand
// every crashed-out player at ALREADY_LOGGED_IN until an operator
// intervened.
func (c *grpcLoginClient) WorldStartup(ctx context.Context, nodeID int32, profile string) error {
	_, err := c.client.WorldStartup(ctx, &loginpb.WorldStartupRequest{
		NodeId:   nodeID,
		Profile:  profile,
		Revision: revision.Expected,
	})
	if err != nil {
		c.log.Warn("WorldStartup RPC failed", slog.Any("err", err))
	}
	return err
}

// errLoginUnanswered is the error of a login that the login service may have
// accepted: it was asked, and the answer never came. The character counts as
// logged in there then, until the login is taken back (Server.takeLoginBack).
var errLoginUnanswered = errors.New("the login service was asked and has not answered")

// PlayerLogin runs the full auth flow on the login server and returns the response.
func (c *grpcLoginClient) PlayerLogin(ctx context.Context, req *loginpb.PlayerLoginRequest) (*loginpb.PlayerLoginResponse, error) {
	var asked peer.Peer // stays empty if there was no connection to ask on
	resp, err := c.client.PlayerLogin(ctx, req, grpc.Peer(&asked))
	if err != nil && asked.Addr != nil {
		switch status.Code(err) {
		case codes.DeadlineExceeded, codes.Canceled, codes.Unavailable:
			return nil, fmt.Errorf("%w: %w", errLoginUnanswered, err)
		}
	}
	return resp, err
}

// PlayerLogout marks the player as logged out and persists their save file.
func (c *grpcLoginClient) PlayerLogout(ctx context.Context, req *loginpb.PlayerLogoutRequest) (*loginpb.PlayerLogoutResponse, error) {
	return c.client.PlayerLogout(ctx, req)
}

// PlayerAutosave persists a player save without logging out (best-effort; called periodically).
func (c *grpcLoginClient) PlayerAutosave(ctx context.Context, req *loginpb.PlayerAutosaveRequest) {
	if _, err := c.client.PlayerAutosave(ctx, req); err != nil {
		c.log.Warn("PlayerAutosave RPC failed",
			slog.String("username", req.Username),
			slog.Any("err", err),
		)
	}
}

// PlayerForceLogout takes a login back: the character no longer counts as
// logged in, and no save is written — TS `player_force_logout`. The caller sends
// it again until the login service has accepted it (Server.untilAccepted).
func (c *grpcLoginClient) PlayerForceLogout(ctx context.Context, req *loginpb.PlayerForceLogoutRequest) error {
	_, err := c.client.PlayerForceLogout(ctx, req)
	return err
}

// PlayerBan sets the banned_until timestamp on the login server. The caller sends
// it again until the login service has accepted it (Server.untilAccepted).
func (c *grpcLoginClient) PlayerBan(ctx context.Context, req *loginpb.PlayerBanRequest) error {
	_, err := c.client.PlayerBan(ctx, req)
	return err
}

// PlayerMute sets the muted_until timestamp on the login server. The caller sends
// it again until the login service has accepted it (Server.untilAccepted).
func (c *grpcLoginClient) PlayerMute(ctx context.Context, req *loginpb.PlayerMuteRequest) error {
	_, err := c.client.PlayerMute(ctx, req)
	return err
}

// ReportFeedEvents tells the login service what happened to players that the
// public event feed may say. What to do about an error is feedReports' matter.
func (c *grpcLoginClient) ReportFeedEvents(ctx context.Context, req *loginpb.ReportFeedEventsRequest) error {
	_, err := c.client.ReportFeedEvents(ctx, req)
	return err
}

// ReportExperience tells the login service what players gained. What to do
// about an error is experienceReports' matter.
func (c *grpcLoginClient) ReportExperience(ctx context.Context, req *loginpb.ReportExperienceRequest) error {
	_, err := c.client.ReportExperience(ctx, req)
	return err
}
