package world

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/zsrv/goscape/pkg/cache"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/io/protocol"
	loginreq "github.com/zsrv/goscape/pkg/io/protocol/login/req"
	loginresp "github.com/zsrv/goscape/pkg/io/protocol/login/resp"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/loginpb"
	util "github.com/zsrv/goscape/pkg/util/jstring"
	applog "github.com/zsrv/goscape/pkg/util/log"
)

// expectedRevision is the RS2 client build revision this world accepts.
// TS World.ts revision check equivalent.
const expectedRevision = revision.Expected

func (c *client) handleData() error {
	switch c.state {
	case ClientStateLogin:
		return c.handleLogin()
	default:
		c.log.Warn("unhandled client state", "state", c.state)
		return errors.New("unhandled client state")
	}
}

func (c *client) handleLogin() error {
	opcode, err := c.in.Peek(1)
	if err != nil {
		c.log.Error("failed to read opcode", "opcode", opcode)
		return errors.New("failed to read opcode")
	}

	switch opcode[0] {
	default:
		return fmt.Errorf("unexpected opcode in login state: %d", opcode[0])
	case loginreq.OpReqInitGameConnection.Opcode, loginreq.OpReqGameReconnect.Opcode:
		var req loginreq.GameLogin

		pLen, ok := protocol.CheckPacketLength(c.in, loginreq.OpReqInitGameConnection)
		if !ok {
			applog.Trace(c.log, "partial packet data received, waiting for more", "opcode", loginreq.OpReqInitGameConnection, "length", pLen)
			return protocol.ErrPayloadTooSmall
		}

		// Address-based login rate limit. TS World.ts:2106-2117 fires
		// before RSA decrypt so brute-force attempts can't even burn RSA
		// CPU. We mirror by gating here, just before req.UnmarshalBinary
		// (which performs the RSA decrypt). Only enforced when
		// NodeProduction=true and NodeRateLimitAddressLogin>0.
		if c.server != nil && c.server.addressLoginRateLimitExceeded(c.conn.RemoteAddr().String()) {
			return c.sendLoginError(loginresp.OpTooManyAttempts.Opcode)
		}

		// TS World.ts:2118-2160 gates the revision (2119) and CRC (2131)
		// checks on the cleartext header BEFORE calling rsadec (2139), so a
		// stale-revision or bad-CRC client never burns RSA CPU — the same
		// rationale as the address rate-limit gate above. Decode the header
		// first, validate rev+CRC, then decrypt the RSA tail. L37.
		r := packet.NewPacket(c.in.Next(pLen))
		if err := req.UnmarshalHeader(r); err != nil {
			// Malformed cleartext header — tell client it's out of date.
			return c.sendLoginError(loginresp.OpClientOutOfDate.Opcode)
		}
		c.lowMemory = req.LowMemory

		if req.Revision != expectedRevision {
			return c.sendLoginError(loginresp.OpClientOutOfDate.Opcode)
		}

		crcSnap := cache.CRC()
		if !slices.Equal(crcSnap.Table, req.ArchiveChecksums[:]) {
			// LOG-1: full CRC tables are bulky and only useful at debug time.
			c.log.Info("invalid checksum", "remote_addr", c.conn.RemoteAddr())
			c.log.Debug("invalid checksum detail", "crc_table", crcSnap.Table, "req_checksums", req.ArchiveChecksums)
			return c.sendLoginError(loginresp.OpClientOutOfDate.Opcode)
		}

		rsaKey := protocol.DefaultRSAKey
		if c.server != nil && c.server.rsaKey != nil {
			rsaKey = c.server.rsaKey
		}
		if err := req.UnmarshalRSA(r, rsaKey); err != nil {
			// RSA failure or malformed encrypted block — out of date.
			return c.sendLoginError(loginresp.OpClientOutOfDate.Opcode)
		}

		// LOG-1: full req struct (incl. CRC table + password hash + ISAAC
		// seed) at Info is noisy per-login. Demote to Debug; keep contextual
		// Info-level success log at the end of handleLogin (line 955-ish).
		// SEC1 M-7: GameLogin.LogValue redacts password/seed/CRC table.
		c.log.Debug("unmarshalled OpReqInitGameConnection", "req", req)

		c.decryptor = io2.New(req.ISAACSeed)
		for i := range req.ISAACSeed {
			req.ISAACSeed[i] += 50
		}
		c.encryptor = io2.New(req.ISAACSeed)

		// Device-based login rate limit. TS World.ts:2163-2174 fires
		// after RSA decrypt + uid/username unpack so we can key on
		// `${uid}@${ip}`. Only enforced when NodeProduction=true and
		// NodeRateLimitDeviceLogin>0.
		if c.server != nil && c.server.deviceLoginRateLimitExceeded(req.UID, c.conn.RemoteAddr().String()) {
			return c.sendLoginError(loginresp.OpTooManyAttempts.Opcode)
		}

		if len(req.Username) < 1 || len(req.Username) > 12 {
			return c.sendLoginError(loginresp.OpInvalidUsernameOrPassword.Opcode)
		}

		if len(req.Password) < 1 || len(req.Password) > 20 {
			return c.sendLoginError(loginresp.OpInvalidUsernameOrPassword.Opcode)
		}

		safeName := util.ToSafeName(req.Username)

		// TS World.ts:2188-2192 — reject when world is past its
		// configured connected-player cap. Uses NodeMaxConnected
		// (default 1000) which mirrors Environment.NODE_MAX_CONNECTED.
		if c.server != nil && c.server.getTotalPlayers() > c.server.cfg.NodeMaxConnected {
			return c.sendLoginError(loginresp.OpServerFull.Opcode)
		}

		// The pre-shutdown reject (reply 14) is decided in processLogins,
		// where TS has it (World.ts:881-889 @e1dea19f) — after the reconnect
		// handover, which is still allowed while the world is shutting down.

		// TS World.ts:2194-2199 — `if (this.logoutRequests.has(username))`:
		// reject while the previous session's save is still on its way to
		// the login server.
		if c.server != nil && c.server.isUsernameLoggingOut(safeName) {
			return c.sendLoginError(loginresp.OpDuplicate.Opcode)
		}

		reconnecting := opcode[0] == loginreq.OpReqGameReconnect.Opcode
		c.reconnecting = reconnecting
		// TS World.ts:2213 @e1dea19f: `hasSave: client.opcode === 18 ? typeof
		// this.getPlayerByUsername(username) !== 'undefined' : false`. When
		// the player being reconnected to is still in this world, the world
		// holds the live character and the login server must NOT go looking
		// for a save file — for an account that has never been saved there
		// is none, and goscape, which always sent false, answered such a
		// reconnect with reply 11.
		c.reconnectHasSave = reconnecting && c.server != nil &&
			c.server.playerInWorldByUsername(safeName) != nil

		var reply byte
		if c.server != nil && c.server.loginClient != nil {
			loginReq := &loginpb.PlayerLoginRequest{
				NodeId:        int32(c.server.cfg.NodeID),
				Profile:       c.server.cfg.NodeProfile,
				NodeMembers:   c.server.cfg.NodeMembers,
				Username:      safeName,
				Password:      req.Password,
				Uid:           int32(req.UID),
				RemoteAddress: c.conn.RemoteAddr().String(),
				Reconnecting:  reconnecting,
				HasSave:       c.reconnectHasSave,
				// The login service is revision-agnostic and may serve
				// worlds of several revisions at once, so the auth event's
				// revision has to travel with the request: this world's
				// own wire revision, not the login binary's.
				Revision: revision.Expected,
			}

			var err error
			reply, err = c.callPlayerLoginRPC(loginReq, safeName)
			if err != nil {
				return c.sendLoginError(reply)
			}
		} else {
			// login server not configured — reject with try again
			reply = loginresp.OpTryAgain.Opcode
		}

		// Non-accepting replies: send the byte and close the connection.
		switch reply {
		case loginresp.OpOK.Opcode, loginresp.OpReconnectOK.Opcode, loginresp.OpLoginOKWithRights.Opcode:
			// accepted — fall through to post-login handling below.
			// (OpLoginOKWithRights here is unreachable: loginResultToRS2 never
			// returns 18 — the staff byte is chosen by processLogins when it
			// writes the reply, not by the RPC mapping. Kept for defensive
			// symmetry.)
		default:
			return c.sendLoginError(reply)
		}

		// TS World.onLoginMessage (World.ts:1908-1918 @e1dea19f), after the
		// save is loaded and before the player is queued for login:
		//
		//	if (!Environment.NODE_MEMBERS && !this.gameMap.isFreeToPlay(player.x, player.z)) {
		//	    // in a p2p zone when logging into f2p
		//	    if (player.members) {
		//	        client.send(Uint8Array.from([17]));
		//	        client.close();
		//	        this.loginThread.postMessage({ type: 'player_force_logout', username });
		//	        return;
		//	    }
		//	    player.teleport(3221, 3219, 0);
		//	}
		//
		// The member half has to happen here, before the login-OK reply; the
		// non-member relocation is applied when the save is decoded
		// (processLogins). The login server has already marked the account
		// logged in, hence the force-logout.
		if c.members && c.saveInMembersAreaOnFreeWorld() {
			c.log.Info("login rejected: member save is in a members-only area on a free world",
				"safename", safeName)
			c.forceLogoutLoginSession(safeName)
			return c.sendLoginError(loginresp.OpMembersOnlyArea.Opcode)
		}

		c.log.Info("login accepted", "safename", safeName, "reply", reply, "reconnecting", reconnecting)
		return c.queueLogin()

	}
}

// saveInMembersAreaOnFreeWorld reports whether this is a non-members world
// and the accepted session's save places the player outside the free-to-play
// area — the condition of TS World.ts:1908. A new player (empty save) starts
// at the default spawn, which is free-to-play, so an absent position is "no".
//
// Safe from the connection goroutine: cfg is immutable after boot and the
// free map is written only while the map loads, before the listener accepts.
func (c *client) saveInMembersAreaOnFreeWorld() bool {
	s := c.server
	if s == nil || s.cfg.NodeMembers || s.gamemap == nil {
		return false
	}
	x, z, _, ok := saveCoord(c.savePayload)
	if !ok {
		return false
	}
	return !s.gamemap.IsFreeToPlay(x, z)
}

// forceLogoutLoginSession tells the login server to drop the logged-in flag
// it set when it accepted this session, without writing a save — TS
// `loginThread.postMessage({ type: 'player_force_logout', username })`. Used
// when the world turns away a session the login server had accepted.
// Best-effort and bounded like the other login bridges.
func (c *client) forceLogoutLoginSession(username string) {
	s := c.server
	if s == nil || s.loginClient == nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.bridgesCtx, bridgeCallTimeout)
	defer cancel()
	s.loginClient.PlayerForceLogout(ctx, &loginpb.PlayerForceLogoutRequest{
		NodeId:   int32(s.cfg.NodeID),
		Profile:  s.cfg.NodeProfile,
		Username: username,
	})
}

// callPlayerLoginRPC runs the PlayerLogin RPC against c.server.loginClient,
// maps the result to the RS2 wire reply byte, and caches accepted-session
// fields on c. Returns (reply, nil) on success; (loginresp.OpLoginServerOffline.Opcode, err)
// on RPC error so the caller can fail-fast via sendLoginError. Extracted from
// handleLogin to enable unit testing with a stubbed LoginClient.
func (c *client) callPlayerLoginRPC(req *loginpb.PlayerLoginRequest, safeName string) (byte, error) {
	// arch-29.3 fix wave (reviewer Critical): reject logins until the
	// WorldStartup registration has succeeded. WorldStartup blanket-clears
	// logged_in for this node+profile; a login admitted while the
	// background registration retry is still pending would have its LIVE
	// session's flag wiped by the eventually-successful retry, falsifying
	// the duplicate-login guard. A not-yet-registered world and a down
	// login server are operationally the same, so reuse the identical
	// offline reject (opcode 8). This also makes the steady-state variant
	// unreachable: the gate only opens after the wipe (worldStartupCall),
	// and the retry loop exits on first success.
	if !c.server.worldStartupDone.Load() {
		err := errors.New("world startup registration pending; rejecting login")
		c.log.Warn("PlayerLogin rejected: WorldStartup registration still pending",
			slog.String("username", safeName))
		return loginresp.OpLoginServerOffline.Opcode, err
	}
	// CTX-1: bound the login RPC by Server.bridgesCtx + bridgeCallTimeout so
	// Shutdown cancels in-flight calls promptly and a hung login server
	// doesn't deadlock the per-connection goroutine. Mirrors the pattern
	// shipped in Arc 19 R3 for friends/login bridges.
	ctx, cancel := context.WithTimeout(c.server.bridgesCtx, bridgeCallTimeout)
	defer cancel()
	resp, err := c.server.loginClient.PlayerLogin(ctx, req)
	if err != nil {
		c.log.Warn("PlayerLogin RPC failed", "error", err)
		// login-server-5: TS LoginServer's rejectLoginForSafety
		// (LoginServer.ts:115-124) — fired from the LoginServer.ts:287-290
		// reconnect-save / 346-347 missing-save-with-logout / 364-367
		// corrupt-save sites — sends response 7 which World.ts:1857-1861
		// maps to wire opcode 11 ("Login server rejected session. Please
		// try again."). goscape's login handler at modules/login/handler.go
		// :181/184/224/236 surfaces those four paths as codes.DataLoss;
		// translate that specific status back to OpLoginServerRejected
		// here so the world sends opcode 11 instead of opcode 8 (offline).
		// Any non-DataLoss error keeps the prior OpLoginServerOffline
		// posture — a real transport / Internal failure IS the login server
		// being unreachable, which is what opcode 8 reports.
		if st, ok := status.FromError(err); ok && st.Code() == codes.DataLoss {
			return loginresp.OpLoginServerRejected.Opcode, err
		}
		return loginresp.OpLoginServerOffline.Opcode, err
	}
	c.log.Debug("PlayerLogin RPC response", "result", resp.GetResult())

	result := resp.GetResult()
	reply := loginResultToRS2(result)

	// Only cache session details if the login was accepted.
	if result == loginpb.LoginResult_LOGIN_RESULT_OK ||
		result == loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER ||
		result == loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK {
		c.staffModLevel = resp.GetStaffModLevel()
		// TS LoginThread.ts:49-51 @e1dea19f:
		//
		//	if (!Environment.NODE_PRODUCTION) {
		//	    response.staffmodlevel = 4; // dev (destructive commands)
		//	}
		//
		// On a non-production world EVERY account logs in as a developer,
		// whatever the login server says — that is what makes the dev
		// cheats usable on a local world without editing the database.
		// goscape used the account's stored level, so on a fresh local
		// setup the developer commands were unreachable.
		if c.server != nil && !c.server.cfg.NodeProduction {
			c.staffModLevel = 4
		}
		c.members = resp.GetMembers()
		// TS World.ts:1897 — the mute deadline travels with the login
		// response and is put on the Player. goscape used to drop it, so
		// p.mutedUntil was only ever set by a mute issued while the player
		// was online: a muted account could chat again after relogging.
		c.mutedUntil = time.Time{}
		if mu := resp.GetMutedUntil(); mu != nil {
			c.mutedUntil = mu.AsTime()
		}
		c.username = safeName
		c.savePayload = resp.GetSave()
		c.sessionUUID = resp.GetSessionUuid()
		c.accountID = int64(resp.GetAccountId())
	}
	return reply, nil
}

// loginResultToRS2 maps a gRPC LoginResult enum to the RS2 wire response byte
// that the Java client understands.
func loginResultToRS2(result loginpb.LoginResult) byte {
	switch result {
	case loginpb.LoginResult_LOGIN_RESULT_OK:
		return loginresp.OpOK.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER:
		return loginresp.OpOK.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK:
		return loginresp.OpReconnectOK.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS:
		return loginresp.OpInvalidUsernameOrPassword.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN:
		return loginresp.OpDuplicate.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_ACCOUNT_DISABLED:
		return loginresp.OpBanned.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_NOT_A_MEMBER:
		return loginresp.OpNeedMembersAccount.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_LOGIN_IN_PROGRESS:
		return loginresp.OpTooManyAttempts.Opcode
	case loginpb.LoginResult_LOGIN_RESULT_IP_BANNED:
		return loginresp.OpLoginServerRejected.Opcode
	default:
		// UNSPECIFIED / unknown future values
		return loginresp.OpIPLimit.Opcode
	}
}

// disconnectSessionLogEvent classifies a per-conn read-side error into the
// TS-faithful ENGINE session-log message (and optional extra args). Mirrors
// the three TcpServer.ts:44-67 handlers:
//
//   - s.on('close') → "TCP socket closed"   (io.EOF / net.ErrClosed)
//   - s.on('timeout') → "TCP socket timeout" (net.Error.Timeout())
//   - s.on('error')   → "TCP socket error"   (any other error, with err.Error()
//     joined per AddSessionLog's TS args-join quirk)
//
// goscape collapses TS's three socket event handlers into one read-error
// branch because Go's net.Conn surfaces all three failure modes through a
// single Read() return — the discrimination happens by error type rather
// than by event source.
func disconnectSessionLogEvent(err error) (string, []string) {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return "TCP socket closed", nil
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return "TCP socket timeout", nil
	}
	return "TCP socket error", []string{err.Error()}
}

// bareHost strips the trailing ":port" from a `host:port` form returned
// by net.Conn.RemoteAddr().String(), so the login rate-limit caches key
// on the bare IP (mirrors TS Node `socket.remoteAddress` semantics at
// Engine-TS/src/engine/World.ts:2107). If the input has no port (e.g.
// unix socket addr from tests), returns it unchanged.
func bareHost(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// addressLoginRateLimitExceeded records a login attempt from the given
// remote address (host:port) and reports whether the per-IP window quota
// has been crossed. Returns false when the gate is disabled (production
// off or limit <= 0). Mirrors TS World.ts:2106-2117.
func (s *Server) addressLoginRateLimitExceeded(remoteAddr string) bool {
	if !s.cfg.NodeProduction || s.cfg.NodeRateLimitAddressLogin <= 0 {
		return false
	}
	ip := bareHost(remoteAddr)
	last, _ := s.addressLoginCache.Get(ip)
	attempts := last + 1
	s.addressLoginCache.Set(ip, attempts)
	if attempts >= s.cfg.NodeRateLimitAddressLogin {
		s.log.Info("login attempts exceeded (address)", "ip", ip, "attempts", attempts)
		return true
	}
	return false
}

// deviceLoginRateLimitExceeded records a login attempt for the given
// (uid, remote address) pair and reports whether the per-device window
// quota has been crossed. Returns false when the gate is disabled.
// Mirrors TS World.ts:2163-2174.
func (s *Server) deviceLoginRateLimitExceeded(uid uint32, remoteAddr string) bool {
	if !s.cfg.NodeProduction || s.cfg.NodeRateLimitDeviceLogin <= 0 {
		return false
	}
	ip := bareHost(remoteAddr)
	key := strconv.FormatUint(uint64(uid), 10) + "@" + ip
	last, _ := s.deviceLoginCache.Get(key)
	attempts := last + 1
	s.deviceLoginCache.Set(key, attempts)
	if attempts >= s.cfg.NodeRateLimitDeviceLogin {
		s.log.Info("login attempts exceeded (device)", "key", key, "attempts", attempts)
		return true
	}
	return false
}
