package login

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"uuid"

	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/loginpb"
)

// handler implements loginpb.LoginServiceServer.
type handler struct {
	loginpb.UnimplementedLoginServiceServer

	db   *gamedb.DB
	cfg  Config
	acct accountpb.AccountServiceClient // non-nil only when cfg.AuthMode == AuthModeAccount
	log  *slog.Logger

	// loginRequests tracks usernames whose login flow is currently in progress,
	// so duplicate attempts (racing login) can be rejected cleanly.
	// Key: username (string), value: struct{}.
	loginRequests sync.Map

	// saving lets one save of a character be handled at a time.
	saving saveLocks
}

// extractIP strips the port from a "host:port" remote address.
// If the address cannot be parsed, it is returned unchanged.
func extractIP(remoteAddr string) string {
	if remoteAddr == "" {
		return remoteAddr
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return host
	}
	// SplitHostPort failed — address is already a bare IP with no port.
	return remoteAddr
}

// WorldStartup clears all login sessions for the given node+profile.
func (h *handler) WorldStartup(ctx context.Context, req *loginpb.WorldStartupRequest) (*emptypb.Empty, error) {
	// PORTING-EXCEPTION (rev244-b5-startup-profile, world_startup keeps
	// profile): TS 244 dropped `profile` from the world_startup message
	// (LoginClient.ts:13-27) but LoginServer.ts:161-170 still filters the
	// account_login reset by the now-undefined profile — the upstream
	// reset matches nothing at the pin. goscape keeps the field and the
	// per-profile reset (correct behavior over broken-line fidelity;
	// rev244-b3-ws-origin precedent). See docs/PORTING.md.
	if err := clearWorldSessions(ctx, h.db, int(req.NodeId), req.Profile); err != nil {
		return nil, status.Errorf(codes.Internal, "clearWorldSessions: %v", err)
	}
	return &emptypb.Empty{}, nil
}

// PlayerLogin performs the full auth flow.
func (h *handler) PlayerLogin(ctx context.Context, req *loginpb.PlayerLoginRequest) (*loginpb.PlayerLoginResponse, error) {
	resp, err := h.playerLogin(ctx, req)
	// A login the service refused leaves an event (goscape extension: TS
	// records nothing for one). The reply is not touched. An RPC that failed
	// instead of answering — the database, a save that cannot be trusted — is
	// the server's failure, not a refused login, and is not reported here.
	if err == nil && resp != nil {
		if reason, refused := loginFailedReason(resp.Result); refused {
			accountID, portalAccountID := h.refusedAccount(ctx, req.Username, int64(resp.AccountId))
			emitLoginFailed(accountID, portalAccountID, req.NodeId, req.GetRevision(), req.Profile,
				extractIP(req.RemoteAddress), req.Uid, reason)
		}
	}
	return resp, err
}

// refusedAccount says whose login was refused, for the event: the game
// account, and the portal account that owns it.
//
// known is the game account the reply itself names (0 when it names none).
// With auth_mode: account most refusals come from the account service, which
// answers with a result and nothing else, so the reply names nobody; but the
// name the world sent is then a character name some portal account may own,
// and the central database says which. With auth_mode: local there are no
// portal accounts and the reply is all there is.
//
// A lookup that fails is logged and the event goes out without the ids: the
// refusal itself has already been answered.
func (h *handler) refusedAccount(ctx context.Context, username string, known int64) (accountID, portalAccountID int64) {
	if h.cfg.AuthMode != AuthModeAccount {
		return known, 0
	}
	gameID, portalID, found, err := portalOwner(ctx, h.db, username)
	if err != nil {
		if ctx.Err() == nil {
			h.log.Warn("refused login: owner not looked up", slog.Any("err", err))
		}
		return known, 0
	}
	if !found || (known != 0 && known != gameID) {
		return known, 0
	}
	return gameID, portalID
}

// playerLogin is the PlayerLogin RPC: the port of the reference's
// player_login handler. PlayerLogin wraps it only to report refusals.
func (h *handler) playerLogin(ctx context.Context, req *loginpb.PlayerLoginRequest) (*loginpb.PlayerLoginResponse, error) {
	// 1. Duplicate in-flight check.
	if _, loaded := h.loginRequests.LoadOrStore(req.Username, struct{}{}); loaded {
		return &loginpb.PlayerLoginResponse{
			Result: loginpb.LoginResult_LOGIN_RESULT_LOGIN_IN_PROGRESS,
		}, nil
	}
	defer h.loginRequests.Delete(req.Username)

	// Per-login UUID. Used for the session-table insert and stamped on
	// every positive response so the world can assign Player.session =
	// <uuid>. Mirrors TS crypto.randomUUID().
	sessionUUID := uuid.New().String()

	// 2. IP ban check.
	ip := extractIP(req.RemoteAddress)
	banned, err := ipBanned(ctx, h.db, ip)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "ipBanned: %v", err)
	}
	if banned {
		return &loginpb.PlayerLoginResponse{
			Result: loginpb.LoginResult_LOGIN_RESULT_IP_BANNED,
		}, nil
	}

	// 3/4. Credential verification — mode-dispatched.
	var account *accountRow
	// What the account service said about the portal account that owns the
	// character: only with auth_mode: account. It goes into the login event,
	// and the account's id with the reply to the world for its logout event.
	var owner *accountpb.VerifyGameLoginResponse
	if h.cfg.AuthMode == AuthModeAccount {
		// 3/4 (account mode): delegate credential verification to the
		// account module. Password travels VERBATIM — the TS lowercase
		// quirk is local-mode-only (spec: config-gated divergence).
		vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		vresp, verr := h.acct.VerifyGameLogin(vctx, &accountpb.VerifyGameLoginRequest{
			CharacterName: req.Username,
			Password:      req.Password,
			RemoteAddress: req.RemoteAddress,
		})
		cancel()
		if verr != nil {
			// Transport/deadline failure: surface a gRPC error so the
			// world maps it to login-server-offline, exactly like a dead
			// login server.
			return nil, status.Errorf(codes.Unavailable, "account service: %v", verr)
		}
		switch vresp.Result {
		case accountpb.VerifyResult_VERIFY_RESULT_OK:
			owner = vresp
			// fall through to row load below
		case accountpb.VerifyResult_VERIFY_RESULT_INVALID_CREDENTIALS:
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
			}, nil
		case accountpb.VerifyResult_VERIFY_RESULT_THROTTLED:
			// Too many wrong passwords in a row for the account: the
			// account service did not look at this one. The client shows
			// its "login attempts exceeded" screen, as for the world's
			// own per-address limit.
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_RATE_LIMITED,
			}, nil
		case accountpb.VerifyResult_VERIFY_RESULT_ADDRESS_UNCONFIRMED:
			// The password was right, but the account's owner has not
			// approved game logins from this network. The account service
			// has the login on record and has told the owner; the player
			// approves it on the website and logs in again.
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_ADDRESS_UNCONFIRMED,
			}, nil
		case accountpb.VerifyResult_VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR:
			// The password was right, but a staff character may log in only
			// while its account has two-factor login. The website says so.
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_STAFF_NEEDS_TWO_FACTOR,
			}, nil
		case accountpb.VerifyResult_VERIFY_RESULT_ACCOUNT_DISABLED,
			accountpb.VerifyResult_VERIFY_RESULT_EMAIL_UNVERIFIED:
			// Both render as the client's "account disabled" screen; the
			// portal dashboard is where the player learns which it was.
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_ACCOUNT_DISABLED,
			}, nil
		default:
			return nil, status.Errorf(codes.Internal, "account service returned %v", vresp.Result)
		}
		var aerr error
		account, aerr = accountByID(ctx, h.db, vresp.GameAccountId, req.Profile)
		if aerr != nil {
			return nil, status.Errorf(codes.Internal, "accountByID: %v", aerr)
		}
		if account == nil {
			// Portal creation inserts the game row in the same tx as the
			// character, so this indicates DB divergence — refuse.
			return nil, status.Errorf(codes.Internal, "account row %d missing for verified character %q", vresp.GameAccountId, req.Username)
		}
		if account.Deleted {
			// Deleted between the account service's answer and here.
			return &loginpb.PlayerLoginResponse{
				Result: loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
			}, nil
		}
	} else {
		// 3/4 (local mode): UNCHANGED existing lookup / auto-register /
		// bcrypt-compare block, verbatim.

		// 3. Account lookup / auto-registration.
		var err error
		account, err = accountByUsername(ctx, h.db, req.Username, req.Profile)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "accountByUsername: %v", err)
		}
		if account == nil {
			if !h.cfg.AutoRegister {
				return &loginpb.PlayerLoginResponse{
					Result: loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
				}, nil
			}
			// Lowercase before hash — mirrors TS LoginServer.ts:213
			// `bcrypt.hashSync(password.toLowerCase(), 10)`. Cross-server
			// account parity requires byte-identical hash input.
			hashed, err := bcrypt.GenerateFromPassword([]byte(strings.ToLower(req.Password)), h.cfg.BCryptCost)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "bcrypt hash: %v", err)
			}
			if _, err := insertAccount(ctx, h.db, req.Username, string(hashed), ip); errors.Is(err, charname.ErrTaken) {
				// A character that was renamed had the name until lately.
				return &loginpb.PlayerLoginResponse{
					Result: loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
				}, nil
			} else if err != nil {
				return nil, status.Errorf(codes.Internal, "insertAccount: %v", err)
			}
			account, err = accountByUsername(ctx, h.db, req.Username, req.Profile)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "accountByUsername (post-insert): %v", err)
			}
			if account == nil {
				return nil, status.Error(codes.Internal, "account not found after insert")
			}
		}

		// 3b. (retired at 2e3bcf43) The 43e02957-era per-attempt DB rate limit
		// (3 `login` rows per (account, ip) inside 5s → response 8) and its
		// attempt-log insert were REMOVED upstream — TS LoginServer.ts no
		// longer queries/inserts the `login` table (the table itself left
		// db/types.ts). Address/device login rate limiting now lives in the
		// world module's TTL caches (A4: World.ts:652-676 @2e3bcf43, reply
		// byte 16). The `login` table remains in goscape's migrations as
		// schema history only.

		// 4. Password check.
		// A row whose password is the portal's SentinelGamePassword
		// ("!portal-managed!", 16 bytes) cannot possibly be a bcrypt hash
		// (always exactly 60 bytes) — this happens when a portal-created
		// character logs in after a rollback to auth_mode=local.
		// bcrypt.CompareHashAndPassword on a too-short hash returns an
		// unexported hash-too-short error, NOT ErrMismatchedHashAndPassword,
		// so the generic error branch below would surface codes.Internal
		// instead of INVALID_CREDENTIALS. Short-circuit here instead.
		if len(account.Password) < 60 {
			return &loginpb.PlayerLoginResponse{
				Result:    loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
				AccountId: int32(account.ID),
			}, nil
		}
		// Lowercase before compare — mirrors TS LoginServer.ts:233
		// `bcrypt.compare(password.toLowerCase(), account.password)`.
		if err := bcrypt.CompareHashAndPassword([]byte(account.Password), []byte(strings.ToLower(req.Password))); err != nil {
			if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				return &loginpb.PlayerLoginResponse{
					Result:    loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
					AccountId: int32(account.ID),
				}, nil
			}
			return nil, status.Errorf(codes.Internal, "bcrypt compare: %v", err)
		}
	}

	// 5. Ban check (account-level).
	if account.BannedUntil.Valid && time.Now().Before(account.BannedUntil.Time) {
		return buildLoginResponse(loginpb.LoginResult_LOGIN_RESULT_ACCOUNT_DISABLED, account, nil, sessionUUID), nil
	}

	// 6. Members check.
	if account.Members == 0 && req.NodeMembers {
		if h.cfg.AutoSubscribeMembers {
			if err := setAccountMembers(ctx, h.db, account.ID); err != nil {
				return nil, status.Errorf(codes.Internal, "setAccountMembers: %v", err)
			}
			account.Members = 1
		} else {
			return buildLoginResponse(loginpb.LoginResult_LOGIN_RESULT_NOT_A_MEMBER, account, nil, sessionUUID), nil
		}
	}

	// 7. Already-logged-in / reconnect detection. Mirrors TS
	// LoginServer.ts:271,318 — an if/else-if over an account that is already
	// logged in (logged_in !== null && !== 0): the reconnect branch fires ONLY
	// for `reconnecting && logged_in === nodeId`; EVERY other already-logged-in
	// case falls to `else if` → response 3 (ALREADY_LOGGED_IN). That includes a
	// same-node FRESH (non-reconnect) login, which must be rejected rather than
	// admitted into a second full-login session (login-server-1). We do NOT gate
	// the reconnect branch on req.HasSave (M27) — the save is re-served inside it
	// when the client lost it.
	reconnect := false
	if account.HasLoginRow && account.LoggedIn == 1 {
		if account.NodeID == int(req.NodeId) && req.Reconnecting {
			reconnect = true
		} else {
			return buildLoginResponse(loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN, account, nil, sessionUUID), nil
		}
	} else if account.StaffModLevel < 2 &&
		account.LoggedOut != 0 &&
		account.LoggedOut != int(req.NodeId) &&
		account.LogoutTime.Valid {
		// Hop timer — TS LoginServer.ts:327-346 @2e3bcf43: a non-staff
		// account (staffmodlevel < 2) that gracefully logged out of a
		// DIFFERENT world (logged_out != 0 && != nodeId) still inside the
		// NODE_HOP_TIME cooldown is rejected with response 10 carrying the
		// remainder:
		//
		//	const remaining = new Date(account.logout_time).getTime() -
		//	    new Date(Date.now() - Environment.NODE_HOP_TIME).getTime();
		//	if (remaining > 0) { ... response: 10, remaining ... }
		//
		// i.e. remaining = logout_time + NODE_HOP_TIME - now, blocking
		// only while STRICTLY positive. The world renders remaining as
		// wire reply [21, min(255, remaining/1000)] (World.ts:1861-1866).
		// NODE_HOP_TIME is cfg.NodeHopTime (default 45s, Environment
		// default 45000 ms). logged_out/logout_time are the per-profile
		// columns from migration 000005 (login-server-7 closure). TS's
		// `logged_out !== null` collapses into != 0 (the column is
		// NOT NULL DEFAULT 0).
		if remaining := time.Until(account.LogoutTime.Time.Add(h.cfg.NodeHopTime)); remaining > 0 {
			return &loginpb.PlayerLoginResponse{
				Result:      loginpb.LoginResult_LOGIN_RESULT_HOP_TIMER,
				RemainingMs: remaining.Milliseconds(),
			}, nil
		}
	}

	// 9. Reconnect (TS LoginServer.ts:271-317): record a session row, and when
	// the client lost its save (!hasSave) read it back from disk + verify and
	// serve it; otherwise the client keeps its own copy. Always RECONNECT_OK,
	// no login-row upsert (already logged in on this node). M27: previously this
	// only fired when req.HasSave was set — which the world never sends — so
	// reconnects fell through to the full-login path and returned OK, not
	// RECONNECT_OK, and never re-served a lost save.
	if reconnect {
		if err := insertSession(ctx, h.db, sessionUUID, account.ID, req.Profile, int(req.NodeId), int(req.Uid), ip); err != nil {
			return nil, status.Errorf(codes.Internal, "insertSession (reconnect): %v", err)
		}
		var saveBytes []byte
		if !req.HasSave {
			b, err := os.ReadFile(filepath.Join(h.cfg.SavePath, req.Profile, account.SaveName+".sav"))
			if err != nil {
				// TS rejectLoginForSafety (LoginServer.ts:288-290): a reconnecting
				// client lost its save and we cannot read it back — reject rather
				// than resume the session with no character data.
				return nil, status.Errorf(codes.DataLoss, "reconnect save read for %q: %v", req.Username, err)
			}
			if !verifySave(b) {
				return nil, status.Errorf(codes.DataLoss, "reconnect save verify failed for %q", req.Username)
			}
			saveBytes = b
		}
		// 2e3bcf43: messageCount is the literal 0 on every reply — TS
		// deleted Messages.ts/getUnreadMessageCount and the message
		// tables (LoginServer.ts reconnect reply sends `messageCount: 0`).
		resp := buildLoginResponse(loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK, account, saveBytes, sessionUUID)
		resp.PortalAccountId = owner.GetPortalAccountId()
		resp.MessageCount = 0
		return resp, nil
	}

	// 8. Record session + login row atomically (docs/PORTING.md Arc 18 DB-1).
	// The intermediate save-file read sits inside the transaction window
	// but does not itself perform DB I/O; if it fails (non-ErrNotExist),
	// the deferred rollback drops the just-inserted session row so we
	// never leave orphan session rows without a matching login upsert.
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin tx: %v", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// The world goes on calling the character by the name it sent, so that has
	// to be its name still. It is only for a moment that it may not be: the
	// owner has renamed it since the password was checked.
	if still, err := charname.Playing(ctx, h.db, tx, int64(account.ID), req.Username); err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	} else if !still {
		return &loginpb.PlayerLoginResponse{
			Result: loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS,
		}, nil
	}

	if err := insertSessionTx(ctx, h.db, tx, sessionUUID, account.ID, req.Profile, int(req.NodeId), int(req.Uid), ip); err != nil {
		return nil, status.Errorf(codes.Internal, "insertSession: %v", err)
	}

	// 10. Read save file (idempotent file I/O; safe inside the tx window).
	savePath := filepath.Join(h.cfg.SavePath, req.Profile, account.SaveName+".sav")
	saveBytes, err := os.ReadFile(savePath)
	result := loginpb.LoginResult_LOGIN_RESULT_OK
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// M25 (TS LoginServer.ts:397-403): a missing save is only benign for
			// an account that never logged in on THIS profile. If the per-profile
			// logout_time is set the player logged out before, so a save SHOULD
			// exist — its absence is data loss, not a new player. Reject for
			// safety rather than silently resetting a real character to fresh.
			// The deferred rollback drops the just-inserted session row.
			// (TS rejectLoginForSafety → resp 7.)
			// login-server-7 CLOSED (rev-244 B5): logout_time is now read from
			// account_login.logout_time (per-profile) via the accountByUsername
			// LEFT-JOIN, eliminating spurious rejects on cross-profile first logins.
			if account.LogoutTime.Valid {
				return nil, status.Errorf(codes.DataLoss, "save missing but logout_time set for %q", req.Username)
			}
			result = loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER
			saveBytes = nil
		} else {
			return nil, status.Errorf(codes.Internal, "read save: %v", err)
		}
	} else if !verifySave(saveBytes) {
		// Safety check (TS LoginServer.ts:364-367, PlayerLoading.verify): an
		// existing save with bad magic/version/CRC must not be served to the
		// world. Reject the login (rollback drops the just-inserted session
		// row) rather than handing back corrupt data. TS "rejectLoginForSafety".
		return nil, status.Errorf(codes.DataLoss, "save verify failed for %q", req.Username)
	}

	// 11. Upsert login row.
	if err := upsertAccountLoginTx(ctx, h.db, tx, account.ID, req.Profile, int(req.NodeId)); err != nil {
		return nil, status.Errorf(codes.Internal, "upsertAccountLogin: %v", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, status.Errorf(codes.Internal, "commit tx: %v", err)
	}
	committed = true

	emitLogin(int64(account.ID), owner, req.NodeId, req.GetRevision(), req.Profile, ip, req.Uid)

	// 2e3bcf43: messageCount is the literal 0 on every reply (TS deleted
	// Messages.ts/getUnreadMessageCount; LoginServer success replies send
	// `messageCount: 0`).
	resp := buildLoginResponse(result, account, saveBytes, sessionUUID)
	resp.PortalAccountId = owner.GetPortalAccountId()
	if result == loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER {
		// TS LoginServer.ts:357-366 @1d25566c: the reply for an account
		// with no save yet (response 4) carries account_id, staffmodlevel,
		// muted_until and messageCount — and NOT `members`. The world reads
		// the missing field as falsy (World.ts:1920), so an account's very
		// first session on a world is a non-member one whatever the account
		// says. Upstream's omission; reproduced.
		resp.Members = false
	}
	resp.MessageCount = 0
	return resp, nil
}

// persistSave writes save to disk if it passes verifySave and would not roll
// back the player's progress (wouldResetSaveFile), and reports whether it did.
// The world drops its copy after the logout, so a save that is refused is kept
// next to the good one, as <file>.sav.rejected, for somebody to look at.
// Being refused is not an error; a failed write is. TS LoginServer.writeSave
// (LoginServer.ts:168-185 @fba2f4a3).
//
// file is what the character's save files are called, without the ending: its
// name, or the one it had when it was created (accountRow.SaveName).
func (h *handler) persistSave(profile, file string, save []byte) (bool, error) {
	var problem string
	if !verifySave(save) {
		problem = "the save is invalid"
	} else if reset, err := wouldResetSaveFile(filepath.Join(h.cfg.SavePath, profile, file+".sav"), save); err != nil {
		return false, fmt.Errorf("wouldResetSaveFile: %w", err)
	} else if reset {
		problem = "it would reset progress"
	}
	if problem == "" {
		return true, writeSave(h.cfg.SavePath, profile, file+".sav", save)
	}
	return false, h.rejectSave(profile, file, save, problem)
}

// rejectSave keeps a save that is not to be the character's as
// <file>.sav.rejected, and says why in the log.
func (h *handler) rejectSave(profile, file string, save []byte, problem string) error {
	file += ".sav.rejected"
	if err := writeSave(h.cfg.SavePath, profile, file, save); err != nil {
		return fmt.Errorf("keep the rejected save: %w", err)
	}
	h.log.Error("rejected a save and kept a copy of it",
		slog.String("problem", problem), slog.String("profile", profile), slog.String("copy", filepath.Join(h.cfg.SavePath, profile, file)))
	return nil
}

// hold finds the character that a world means by username, and has whoever
// wants to do something with its save wait until unlock is called. The world
// may be late, and the character renamed since. file is what its save files
// are called. account is nil when there is no such character.
func (h *handler) hold(ctx context.Context, username, profile string) (account *accountRow, file string, unlock func(), err error) {
	id, _, err := charname.Find(ctx, h.db, username, time.Now())
	if errors.Is(err, charname.ErrNotFound) {
		return nil, username, h.saving.lock(profile, username), nil
	}
	if err != nil {
		return nil, "", nil, err
	}
	account, err = accountByID(ctx, h.db, id, profile)
	if err != nil {
		return nil, "", nil, err
	}
	if account == nil {
		return nil, "", nil, fmt.Errorf("account %d is gone", id)
	}
	unlock = h.saving.lock(profile, account.SaveName)
	// Whoever had it before may have changed something. Not the files' name.
	account, err = accountByID(ctx, h.db, id, profile)
	if err == nil && account == nil {
		err = fmt.Errorf("account %d is gone", id)
	}
	if err != nil {
		unlock()
		return nil, "", nil, err
	}
	return account, account.SaveName, unlock, nil
}

// PlayerLogout writes the final save blob to disk and marks the account as logged out.
//
// A world sends it again until it is told that it arrived, so the same logout
// can come twice: when the first answer was lost, or came too late for the
// world to hear it. By then the player may be in another world. What that
// world holds is theirs now, so such a logout changes nothing: not the save,
// and above all not that they are logged in, which is what keeps the same
// character from being in two worlds. The same goes for one that has another
// name than the world says: a character is renamed only when it is not in the
// game, so it has been out of it since.
func (h *handler) PlayerLogout(ctx context.Context, req *loginpb.PlayerLogoutRequest) (*loginpb.PlayerLogoutResponse, error) {
	account, file, unlock, err := h.hold(ctx, req.Username, req.Profile)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "look up character: %v", err)
	}
	defer unlock()
	if account != nil && account.LoggedIn == 1 && (account.NodeID != int(req.NodeId) || account.Username != req.Username) {
		if err := h.rejectSave(req.Profile, file, req.Save, "the character has gone into the game again since"); err != nil {
			return nil, status.Errorf(codes.Internal, "write save: %v", err)
		}
		return &loginpb.PlayerLogoutResponse{Success: true}, nil
	}

	saved, err := h.persistSave(req.Profile, file, req.Save)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "write save: %v", err)
	}
	if account == nil {
		return nil, status.Errorf(codes.NotFound, "account %q not found", req.Username)
	}
	if err := setLoggedOut(ctx, h.db, account.ID, req.Profile, int(req.NodeId)); err != nil {
		return nil, status.Errorf(codes.Internal, "setLoggedOut: %v", err)
	}

	// Export the logged-out player's enabled-stat XP/levels to the hiscore
	// leaderboard tables. Mirrors TS LoginServer.ts:450 (the call site, right
	// after setLoggedOut). Best-effort: TS sends the logout response before
	// awaiting updateHiscores, so a hiscore failure must not fail the logout —
	// log it and still report success (login-server-9 / gap-db-datastruct-9).
	// A save that was refused does not count for the hiscores either
	// (LoginServer.ts:496-498 @fba2f4a3).
	if saved {
		if err := updateHiscores(ctx, h.db, account, req.Save, req.Profile); err != nil {
			h.log.Warn("updateHiscores failed; logout unaffected",
				slog.String("username", req.Username),
				slog.String("profile", req.Profile),
				slog.Any("err", err))
		}
	}

	return &loginpb.PlayerLogoutResponse{Success: true}, nil
}

// PlayerAutosave writes the save blob to disk (best-effort; failures log and return success).
func (h *handler) PlayerAutosave(ctx context.Context, req *loginpb.PlayerAutosaveRequest) (*emptypb.Empty, error) {
	account, file, unlock, err := h.hold(ctx, req.Username, req.Profile)
	if err == nil {
		defer unlock()
		if account != nil && account.Username != req.Username {
			// Renamed since, so it has left the game since, and the save of
			// that is the one that counts.
			return &emptypb.Empty{}, nil
		}
		_, err = h.persistSave(req.Profile, file, req.Save)
	}
	if err != nil {
		h.log.Warn("autosave write failed",
			slog.String("profile", req.Profile),
			slog.String("username", req.Username),
			slog.Any("err", err),
		)
	}
	return &emptypb.Empty{}, nil
}

// PlayerForceLogout clears the logged-in flag for a given account/profile.
// Mirrors TS LoginServer.ts:477-487, which writes only `logged_in:0,
// login_time:null` — NOT logout_time. Force-logout is meant to release the
// logged-in lock (e.g. when a sibling world detects a dangling session) so
// the player can reconnect cleanly; stamping logout_time would arm the M25
// "save missing but logout_time set" safety reject on the next login.
// [login-server-2]
func (h *handler) PlayerForceLogout(ctx context.Context, req *loginpb.PlayerForceLogoutRequest) (*emptypb.Empty, error) {
	account, err := accountByUsername(ctx, h.db, req.Username, req.Profile)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "accountByUsername: %v", err)
	}
	if account == nil {
		return nil, status.Errorf(codes.NotFound, "account %q not found", req.Username)
	}
	if err := clearLoggedInFlag(ctx, h.db, account.ID, req.Profile); err != nil {
		return nil, status.Errorf(codes.Internal, "clearLoggedInFlag: %v", err)
	}
	return &emptypb.Empty{}, nil
}

// nameNow is the name that the character has now that the game calls username.
// A ban or a mute can arrive late, or be given by somebody who only knows what
// the character was called before, and a new name is no way out of either.
func (h *handler) nameNow(ctx context.Context, username string) (string, error) {
	_, now, err := charname.Find(ctx, h.db, username, time.Now())
	if errors.Is(err, charname.ErrNotFound) {
		return username, nil // which is then found out by whoever looks for it
	}
	return now, err
}

// PlayerBan sets the banned_until timestamp for an account.
func (h *handler) PlayerBan(ctx context.Context, req *loginpb.PlayerBanRequest) (*loginpb.PlayerBanResponse, error) {
	username, err := h.nameNow(ctx, req.Username)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if err := setAccountBanned(ctx, h.db, username, req.Until.AsTime()); err != nil {
		return nil, status.Errorf(codes.Internal, "setAccountBanned: %v", err)
	}
	h.recordModeration(ctx, moderationBan, req.Staff, username, req.Until.AsTime())
	return &loginpb.PlayerBanResponse{}, nil
}

// PlayerMute sets the muted_until timestamp for an account.
func (h *handler) PlayerMute(ctx context.Context, req *loginpb.PlayerMuteRequest) (*loginpb.PlayerMuteResponse, error) {
	username, err := h.nameNow(ctx, req.Username)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%v", err)
	}
	if err := setAccountMuted(ctx, h.db, username, req.Until.AsTime()); err != nil {
		return nil, status.Errorf(codes.Internal, "setAccountMuted: %v", err)
	}
	h.recordModeration(ctx, moderationMute, req.Staff, username, req.Until.AsTime())
	return &loginpb.PlayerMuteResponse{}, nil
}

// recordModeration leaves a record of a ban or mute that came from the game:
// a line in the log and a row in the audit log the portal's admin pages show.
//
// TS LoginServer.ts has `// todo: audit log` at both spots and reads `_staff`
// off the message without using it; this is that record. It changes nothing a
// player or a world can observe: the ban or mute has already been stored when
// this runs, and a failure here is logged and otherwise ignored — a moderation
// action must not be lost because its paper trail could not be written.
func (h *handler) recordModeration(ctx context.Context, kind moderationKind, staff, username string, until time.Time) {
	now := time.Now()
	action := kind.action(until, now)
	// The event first and on its own: it must not depend on the audit row,
	// whose table belongs to the portal.
	h.emitRestriction(ctx, kind, staff, username, until, now)
	recorded, err := appendModerationAudit(ctx, h.db, action, staff, username, until)
	if err != nil {
		h.log.Error("moderation audit row not written",
			slog.String("action", action), slog.String("staff", staff),
			slog.String("username", username), slog.Time("until", until.UTC()), slog.Any("err", err))
		return
	}
	if !recorded {
		// No such account: the UPDATE matched nothing, so nothing happened.
		h.log.Warn("moderation action named an unknown account",
			slog.String("action", action), slog.String("staff", staff), slog.String("username", username))
		return
	}
	h.log.Info("moderation action",
		slog.String("action", action), slog.String("staff", staff),
		slog.String("username", username), slog.Time("until", until.UTC()))
}

// writeSave atomically and durably writes save bytes to
// {basePath}/{profile}/{file}. It writes to a temp file, fsyncs it,
// renames it into place (atomic), then fsyncs the directory so both the file
// contents and the rename survive a power loss / kernel panic — not just a
// graceful process exit.
func writeSave(basePath, profile, file string, save []byte) error {
	dir := filepath.Join(basePath, profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+file+".tmp*")
	if err != nil {
		return fmt.Errorf("create temp save: %w", err)
	}
	tmpName := tmp.Name()
	if _, err = tmp.Write(save); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write temp save: %w", err)
	}
	// fsync the temp file so its contents are on stable storage before the
	// rename publishes it as the live save (otherwise a crash could leave the
	// renamed file pointing at unflushed/zeroed data).
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("fsync temp save: %w", err)
	}
	if err = tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp save: %w", err)
	}
	if err = os.Rename(tmpName, filepath.Join(dir, file)); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("rename save: %w", err)
	}
	// fsync the directory so the rename (the new directory entry) is durable.
	// Best-effort: the save is already written and renamed, so a fsync failure
	// here only weakens power-loss durability — it must not fail the save.
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// buildLoginResponse constructs a PlayerLoginResponse with account-derived fields populated.
func buildLoginResponse(result loginpb.LoginResult, account *accountRow, save []byte, sessionUUID string) *loginpb.PlayerLoginResponse {
	resp := &loginpb.PlayerLoginResponse{
		Result:        result,
		AccountId:     int32(account.ID),
		StaffModLevel: int32(account.StaffModLevel),
		Members:       account.Members == 1,
		SessionUuid:   sessionUUID,
	}
	if len(save) > 0 {
		resp.Save = save
	}
	if account.MutedUntil.Valid && time.Now().Before(account.MutedUntil.Time) {
		resp.MutedUntil = timestamppb.New(account.MutedUntil.Time)
	}
	return resp
}
