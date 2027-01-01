package account

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/grpcauth"
	"github.com/zsrv/goscape/pkg/staffpb"
)

// grpcHandler implements accountpb.AccountServiceServer. Admin RPCs are
// guarded by adminAuthInterceptor, not per-method checks.
type grpcHandler struct {
	accountpb.UnimplementedAccountServiceServer

	cfg     Config
	store   *Store
	log     *slog.Logger
	hashing *hashing      // the portal's, so that there is one bound for both
	guard   *loginGuard   // every check of a password goes through it; see throttle.go
	gate    *addressGate  // whether a game login may come from where it does; see gameaddress.go
	games   *gameSessions // logs an account's characters out of the game; nil-safe
	staff   *staffHandler // StaffService; nil: not served
}

// grpcOption adjusts the handler newGRPCServer builds.
type grpcOption func(*grpcHandler)

// withLockNotice has the handler tell notify the first time a run of wrong
// game passwords puts an account into a wait (the module mails the owner).
func withLockNotice(notify func(accountID int64, via string)) grpcOption {
	return func(h *grpcHandler) { h.guard.onLock = notify }
}

// withNewPlaceNotice has the handler tell notify of a game login from a
// network the account has not logged in from before.
func withNewPlaceNotice(notify func(accountID int64, via, remoteAddr string)) grpcOption {
	return func(h *grpcHandler) { h.guard.onNewPlace = notify }
}

// withApprovalNotice has the handler tell notify when a game login is held
// for its owner's approval (the module mails the owner).
func withApprovalNotice(notify func(approvalNotice)) grpcOption {
	return func(h *grpcHandler) { h.gate.notify = notify }
}

// withHashing has the handler hash passwords within the bound of another's.
func withHashing(hs *hashing) grpcOption {
	return func(h *grpcHandler) { h.hashing = hs }
}

// withGameSessions gives the handler the means to log a disabled account's
// characters out of the game.
func withGameSessions(g *gameSessions) grpcOption {
	return func(h *grpcHandler) { h.games = g }
}

func newGRPCServer(cfg Config, store *Store, log *slog.Logger, opts ...grpcOption) *grpc.Server {
	// Same keepalive posture as the login module (arch-29.2): permit
	// the world's/login's 30s probes.
	s := grpc.NewServer(
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             15 * time.Second,
			PermitWithoutStream: true,
		}),
		grpc.UnaryInterceptor(adminAuthInterceptor(cfg.AdminToken, cfg.InternalToken, cfg.StaffToken)),
		grpc.StreamInterceptor(streamAuthInterceptor(cfg.AdminToken, cfg.StaffToken)),
	)
	h := &grpcHandler{
		cfg: cfg, store: store, log: log,
		hashing: newHashing(cfg.Argon2),
		guard:   newLoginGuard(cfg, store, log),
		gate:    newAddressGate(cfg, store, log),
	}
	for _, opt := range opts {
		opt(h)
	}
	accountpb.RegisterAccountServiceServer(s, h)
	if h.staff != nil {
		staffpb.RegisterStaffServiceServer(s, h.staff)
	}
	reflection.Register(s)
	return s
}

// healthMethodPrefix is the gRPC Health Checking Protocol's method prefix.
// The app root registers that service on this server (whole-process health),
// and kubelet probes and service meshes cannot present an admin token, so the
// interceptor lets it through unauthenticated — the same posture as the
// unauthenticated VerifyGameLogin RPC. It exposes nothing but a SERVING /
// NOT_SERVING enum for the process.
var healthMethodPrefix = "/" + grpc_health_v1.Health_ServiceDesc.ServiceName + "/"

var staffMethodPrefix = "/" + staffpb.StaffService_ServiceDesc.ServiceName + "/"

// adminAuthInterceptor gates every RPC except VerifyGameLogin and the gRPC
// health service behind `authorization: Bearer <token>` metadata. Empty
// configured token = admin surface disabled (PermissionDenied), distinct from
// a bad credential (Unauthenticated).
//
// VerifyGameLogin is the login server's RPC, not an administrator's, so the
// admin token is not what it asks for. It checks a password for anyone who
// calls it, with none of the portal's rate limits in the way, so when the
// services share a secret (internal_grpc.token, pkg/grpcauth) the caller must
// present that one. With no shared secret it stays open, as it always was.
//
// StaffService (staff_service.go) asks for a token of its own, and for no
// other: what its token may do is less than an administrator's, on purpose. A
// new service on this server is an administrator's until it says otherwise
// here.
//
// This is a unary interceptor only, which is enough: the health service's one
// streaming method, Watch, is deliberately unimplemented (see
// pkg/dskit/grpcutil).
func adminAuthInterceptor(adminToken, internalToken, staffToken string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod == accountpb.AccountService_VerifyGameLogin_FullMethodName {
			if err := grpcauth.Check(ctx, internalToken); err != nil {
				return nil, err
			}
			return handler(ctx, req)
		}
		if strings.HasPrefix(info.FullMethod, healthMethodPrefix) {
			return handler(ctx, req)
		}
		token, whose := adminToken, "admin"
		if strings.HasPrefix(info.FullMethod, staffMethodPrefix) {
			token, whose = staffToken, "staff"
		}
		if token == "" {
			return nil, status.Errorf(codes.PermissionDenied, "%s RPCs disabled: account.%[1]s_token not configured", whose)
		}
		md, _ := metadata.FromIncomingContext(ctx)
		vals := md.Get("authorization")
		if len(vals) != 1 || subtle.ConstantTimeCompare([]byte(vals[0]), []byte("Bearer "+token)) != 1 {
			return nil, status.Errorf(codes.Unauthenticated, "invalid %s token", whose)
		}
		return handler(ctx, req)
	}
}

// streamAuthInterceptor is the same for streams: the health service's is for
// everybody, and any other, which is reflection, for whoever holds the key of a
// service that it describes.
func streamAuthInterceptor(tokens ...string) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if strings.HasPrefix(info.FullMethod, healthMethodPrefix) {
			return handler(srv, ss)
		}
		md, _ := metadata.FromIncomingContext(ss.Context())
		vals := md.Get("authorization")
		ok := false
		for _, token := range tokens {
			if token != "" && len(vals) == 1 && subtle.ConstantTimeCompare([]byte(vals[0]), []byte("Bearer "+token)) == 1 {
				ok = true
			}
		}
		if !ok {
			return status.Error(codes.Unauthenticated, "invalid token")
		}
		return handler(srv, ss)
	}
}

// VerifyGameLogin resolves character name → portal account and checks
// the account password. Password is verified BEFORE account-state
// checks so a caller without valid credentials cannot probe account
// status. Returns statuses, never gRPC errors, for auth outcomes;
// gRPC errors mean infrastructure failure (login maps them to
// login-server-offline).
//
// The check goes through the login guard: after too many wrong passwords
// in a row for the account, attempts are answered THROTTLED without the
// password being looked at, until the wait is over. The right password
// from the player's address makes that address's network one the account
// has logged in from, which the guard counts apart from everyone else's.
func (h *grpcHandler) VerifyGameLogin(ctx context.Context, req *accountpb.VerifyGameLoginRequest) (*accountpb.VerifyGameLoginResponse, error) {
	fail := func(r accountpb.VerifyResult) *accountpb.VerifyGameLoginResponse {
		return &accountpb.VerifyGameLoginResponse{Result: r}
	}
	ch, acct, err := h.store.CharacterWithAccount(ctx, req.CharacterName)
	if errors.Is(err, ErrNotFound) {
		return fail(accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS), nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "character lookup: %v", err)
	}
	leave, err := h.hashing.enter(ctx, gamePatience)
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	defer leave()
	attempt, err := h.guard.begin(ctx, acct.ID, req.RemoteAddress, viaGame)
	if errors.Is(err, errLoginThrottled) {
		return fail(accountpb.VerifyResult_VERIFY_RESULT_THROTTLED), nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "login guard: %v", err)
	}
	ok, err := VerifyPassword(req.Password, acct.PasswordHash)
	leave()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "password verify: %v", err)
	}
	if !ok {
		attempt.failed(ctx)
		return fail(accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS), nil
	}
	attempt.passed(ctx)
	if acct.Status != StatusActive {
		return fail(accountpb.VerifyResult_VERIFY_RESULT_ACCOUNT_DISABLED), nil
	}
	if !acct.EmailVerified {
		return fail(accountpb.VerifyResult_VERIFY_RESULT_EMAIL_UNVERIFIED), nil
	}
	// A staff character is worth more to somebody who has the password than
	// the account's other ones, which this does not touch.
	if h.cfg.TwoFactor.StaffRequired {
		blocked, err := h.store.StaffWithoutTwoFactor(ctx, acct.ID)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "staff check: %v", err)
		}
		if slices.Contains(blocked, ch.Username) {
			h.log.Info("staff character refused: its account has no two-factor login with an app", slog.Int64("account", acct.ID), slog.String("character", ch.Username))
			return fail(accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR), nil
		}
	}
	// The password is right and the account may play. What is left is the
	// second factor of a game login: whether the owner has approved the
	// place it comes from.
	admitted, approved, err := h.gate.admit(ctx, acct.ID, ch.Username, req.RemoteAddress)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "address gate: %v", err)
	}
	if !admitted {
		return fail(accountpb.VerifyResult_VERIFY_RESULT_ADDRESS_UNCONFIRMED), nil
	}
	via := viaGame
	if approved {
		via = "" // the owner knows of this place, having approved it
	}
	h.guard.seen(ctx, acct.ID, req.RemoteAddress, via)
	resp := &accountpb.VerifyGameLoginResponse{
		Result:          accountpb.VerifyResult_VERIFY_RESULT_OK,
		GameAccountId:   ch.GameAccountID,
		PortalAccountId: acct.ID,
	}
	h.ownerFacts(ctx, acct, resp)
	return resp, nil
}

// ownerFacts adds what the login event says about the account (see
// VerifyGameLoginResponse). A login does not fail over it.
func (h *grpcHandler) ownerFacts(ctx context.Context, acct *PortalAccount, resp *accountpb.VerifyGameLoginResponse) {
	now := time.Now()
	resp.AccountAgeDays = new(wholeDays(now.Sub(acct.CreatedAt)))
	resp.DisposableEmail = h.cfg.DisposableEmail.disposable(acct.Email)
	ids, err := h.store.IdentitiesByAccount(ctx, acct.ID)
	if err != nil {
		h.log.Warn("linked identities not read for the login event", slog.Int64("account", acct.ID), slog.Any("err", err))
		return
	}
	for _, id := range ids {
		if id.Provider != "discord" || id.RevokedAt.Valid {
			continue
		}
		if made, ok := discordMadeAt(id.ProviderUserID); ok {
			resp.DiscordAgeDays = new(wholeDays(now.Sub(made)))
		}
	}
}

func wholeDays(d time.Duration) uint32 { return uint32(max(0, d/(24*time.Hour))) }
