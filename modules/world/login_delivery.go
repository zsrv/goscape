package world

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Some of what the world tells the login service exists nowhere else once it
// is said: the last save of a player who has left the world, a ban or a mute,
// and that a login came to nothing. untilAccepted is how those are sent. A login service that is being
// restarted, or cannot be reached for an hour, delays them and loses nothing.
//
// TS keeps every save in World.logoutRequests and posts it again every 15
// seconds until the login server confirms it (World.ts:795-804). For bans and
// mutes it has `// todo: wait for confirmation? resend?` (LoginThread.ts).

// loginRetryMax is the longest pause between two attempts: the reference's 15
// seconds. The first pauses are shorter (Server.loginRetryDelay, doubling), so
// that a short interruption does not keep a player from logging in again.
const loginRetryMax = 15 * time.Second

// untilAccepted makes call again and again until the login service has
// accepted it. It blocks, so it runs on a goroutine of its own, tracked by
// saveWg. what and username are for the log.
//
// It gives up in two cases. The login service says that the call itself is at
// fault, so that the same call would never be accepted; or parent ends, which
// is bridgesCtx, or hangs on it: Shutdown ends it once it has waited for
// shutdown_save_timeout. Both lose what was to be told, and say so in the log.
func (s *Server) untilAccepted(parent context.Context, what, username string, call func(context.Context) error) {
	log := s.log.With(slog.String("what", what), slog.String("username", username))
	delay := s.loginRetryDelay
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(parent, bridgeCallTimeout)
		err := call(ctx)
		cancel()
		if err == nil {
			if attempt > 1 {
				log.Info("the login service has accepted it", slog.Int("attempts", attempt))
			}
			return
		}
		if parent.Err() != nil || neverAccepted(err) {
			log.Error("lost: the login service has not accepted it",
				slog.Int("attempts", attempt), slog.Any("err", err))
			return
		}
		if attempt == 1 {
			// Once for each: a long interruption with many players leaving
			// would fill the log otherwise.
			log.Warn("the login service has not accepted it; trying until it does", slog.Any("err", err))
		} else {
			log.Debug("the login service has not accepted it yet",
				slog.Int("attempts", attempt), slog.Any("err", err))
		}
		s.pauseBeforeRetry(parent, delay)
		delay = min(2*delay, loginRetryMax)
	}
}

// pauseBeforeRetry waits for d, or until the world is told to stop. A world
// that is stopping has only so long, so it tries at the shortest pace.
func (s *Server) pauseBeforeRetry(ctx context.Context, d time.Duration) {
	stopping := s.quit
	select {
	case <-stopping:
		stopping = nil
		d = s.loginRetryDelay
	default:
	}
	select {
	case <-time.After(d):
	case <-stopping:
	case <-ctx.Done():
	}
}

// logoutsContext is what the delivery of the saves hangs on: it ends with
// bridgesCtx, or when an operator gives up on them (ClearLogouts).
func (s *Server) logoutsContext() context.Context {
	s.logoutRequestsMu.Lock()
	defer s.logoutRequestsMu.Unlock()
	if s.logoutsCtx == nil {
		s.logoutsCtx, s.logoutsCancel = context.WithCancel(s.bridgesCtx)
	}
	return s.logoutsCtx
}

// clearLogoutRequests is TS `this.logoutRequests.clear()`: the saves that the
// login service has not accepted are given up, and their players can log in
// again. It returns how many players that is.
func (s *Server) clearLogoutRequests() int {
	s.logoutRequestsMu.Lock()
	defer s.logoutRequestsMu.Unlock()
	if s.logoutsCancel != nil {
		s.logoutsCancel()
	}
	s.logoutsCtx, s.logoutsCancel = nil, nil
	return len(s.logoutRequests)
}

// neverAccepted reports whether the login service refused the call for what it
// says. Everything else can pass: a service that is away, a database that does
// not answer, a disk that is full, a wrong token that somebody corrects.
func neverAccepted(err error) bool {
	switch status.Code(err) {
	case codes.InvalidArgument, codes.NotFound:
		return true
	}
	return false
}
