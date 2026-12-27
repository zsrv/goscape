package login

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// emitLogin publishes a RAW login auth event through the telemetry seam. The
// seam is dormant (no-op) unless the telemetry telemetry shipper has
// installed an emitter. Geo enrichment and the device fingerprint are derived
// downstream by the telemetry geoenrich module from the ip + uid carried
// here; this module performs no external lookups and no hashing.
//
// BOTH halves of the origin come off the PlayerLoginRequest, because the
// login service is revision- and profile-agnostic: one login server serves
// every profile, and (the central DB being revision-agnostic too) it may
// serve worlds of several revisions at once.
//
// profile is the ORIGINATING world's deployment profile, carried on the
// PlayerLoginRequest — the same value every DB query in this handler scopes
// by. One login server serves every profile (account.id is global, while
// account_login is keyed by (account_id, profile)), so the request's profile,
// not this process's config, is what the event came from.
//
// worldRevision is the CALLING world binary's revision.Expected, likewise off
// the request. A zero value means the world build predates that field, so the
// event falls back to this login binary's own revision.Expected — the value
// stamped before the field existed, which is correct for the deployments that
// have one login server per revision.
//
// owner is the account service's answer with auth_mode: account: the portal
// account that owns the character, and what the event says about it. nil with
// auth_mode: local, where there is none.
func emitLogin(accountID int64, owner *accountpb.VerifyGameLoginResponse, worldID int32, worldRevision uint32, profile, ip string, uid int32) {
	if worldRevision == 0 {
		worldRevision = revision.Expected
	}
	login := &eventspb.LoginEvent{Ip: ip, Uid: uid}
	if owner != nil {
		login.AccountAgeDays = owner.AccountAgeDays
		login.DisposableEmail = owner.DisposableEmail
		login.DiscordAgeDays = owner.DiscordAgeDays
	}
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion:   1,
		EventId:         uuid.New().String(),
		Ts:              timestamppb.Now(),
		AccountId:       accountID,
		PortalAccountId: owner.GetPortalAccountId(),
		WorldId:         worldID,
		Revision:        worldRevision,
		Profile:         profile,
		Payload:         &eventspb.AuthEnvelope_Login{Login: login},
	})
}

// loginFailedReason says whether a PlayerLogin result is a refusal, and which.
// The three results that admit the player are not; every other one is, and a
// result this function has not been taught is reported as unspecified rather
// than dropped (TestLoginFailedReason_CoversEveryResult keeps the list whole).
func loginFailedReason(result loginpb.LoginResult) (eventspb.LoginFailedEvent_Reason, bool) {
	switch result {
	case loginpb.LoginResult_LOGIN_RESULT_OK,
		loginpb.LoginResult_LOGIN_RESULT_NEW_PLAYER,
		loginpb.LoginResult_LOGIN_RESULT_RECONNECT_OK:
		return eventspb.LoginFailedEvent_REASON_UNSPECIFIED, false
	case loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS:
		return eventspb.LoginFailedEvent_REASON_INVALID_CREDENTIALS, true
	case loginpb.LoginResult_LOGIN_RESULT_ACCOUNT_DISABLED:
		return eventspb.LoginFailedEvent_REASON_ACCOUNT_DISABLED, true
	case loginpb.LoginResult_LOGIN_RESULT_IP_BANNED:
		return eventspb.LoginFailedEvent_REASON_IP_BANNED, true
	case loginpb.LoginResult_LOGIN_RESULT_ALREADY_LOGGED_IN:
		return eventspb.LoginFailedEvent_REASON_ALREADY_LOGGED_IN, true
	case loginpb.LoginResult_LOGIN_RESULT_NOT_A_MEMBER:
		return eventspb.LoginFailedEvent_REASON_NOT_A_MEMBER, true
	case loginpb.LoginResult_LOGIN_RESULT_LOGIN_IN_PROGRESS:
		return eventspb.LoginFailedEvent_REASON_LOGIN_IN_PROGRESS, true
	case loginpb.LoginResult_LOGIN_RESULT_RATE_LIMITED:
		return eventspb.LoginFailedEvent_REASON_RATE_LIMITED, true
	case loginpb.LoginResult_LOGIN_RESULT_HOP_TIMER:
		return eventspb.LoginFailedEvent_REASON_HOP_TIMER, true
	case loginpb.LoginResult_LOGIN_RESULT_ADDRESS_UNCONFIRMED:
		return eventspb.LoginFailedEvent_REASON_ADDRESS_UNCONFIRMED, true
	case loginpb.LoginResult_LOGIN_RESULT_STAFF_NEEDS_TWO_FACTOR:
		return eventspb.LoginFailedEvent_REASON_STAFF_NEEDS_TWO_FACTOR, true
	default:
		return eventspb.LoginFailedEvent_REASON_UNSPECIFIED, true
	}
}

// emitLoginFailed publishes a refused login. The origin is the originating
// world's, off the request, exactly as for emitLogin. accountID is 0 when the
// login service does not know which account the attempt named; the name the
// client typed is never sent (people type passwords into the name field).
// portalAccountID is the portal account that owns the character named, 0 when
// none is known (see refusedAccount).
func emitLoginFailed(accountID, portalAccountID int64, worldID int32, worldRevision uint32, profile, ip string, uid int32, reason eventspb.LoginFailedEvent_Reason) {
	if worldRevision == 0 {
		worldRevision = revision.Expected
	}
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion:   1,
		EventId:         uuid.New().String(),
		Ts:              timestamppb.Now(),
		AccountId:       accountID,
		PortalAccountId: portalAccountID,
		WorldId:         worldID,
		Revision:        worldRevision,
		Profile:         profile,
		Payload: &eventspb.AuthEnvelope_LoginFailed{
			LoginFailed: &eventspb.LoginFailedEvent{Ip: ip, Uid: uid, Reason: reason},
		},
	})
}

// emitRestriction publishes a ban or mute issued from the game, or the
// lifting of one, once it has been stored. Nothing is published when username
// names no account: then nothing was banned or muted.
//
// A ban or mute is account-wide and its request names no world or profile, so
// the envelope carries world 0, an empty profile, and this binary's revision.
// A failed lookup is logged and the event dropped; the restriction itself is
// already in place.
func (h *handler) emitRestriction(ctx context.Context, kind moderationKind, staff, username string, until, now time.Time) {
	target, staffID, owner, found, err := moderationAccounts(ctx, h.db, staff, username)
	if err != nil {
		h.log.Warn("restriction event not sent", slog.String("username", username), slog.Any("err", err))
		return
	}
	if !found {
		return
	}
	evKind := eventspb.RestrictionEvent_KIND_MUTE
	if kind == moderationBan {
		evKind = eventspb.RestrictionEvent_KIND_BAN
	}
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion:   1,
		EventId:         uuid.New().String(),
		Ts:              timestamppb.New(now),
		AccountId:       target,
		PortalAccountId: owner,
		WorldId:         0,
		Revision:        revision.Expected,
		Profile:         "",
		Payload: &eventspb.AuthEnvelope_Restriction{
			Restriction: &eventspb.RestrictionEvent{
				Kind:           evKind,
				Lifted:         !until.After(now),
				UntilUnixMs:    until.UnixMilli(),
				StaffAccountId: staffID,
			},
		},
	})
}

// emitAccountDeleted says that a character is gone because its owner's account
// was deleted. As with a restriction, no world or profile is behind it, so the
// envelope carries world 0, an empty profile, and this binary's revision; the
// owner is no longer on record.
func emitAccountDeleted(accountID int64, deletedAt time.Time) {
	telemetry.Get().EmitAuth(&eventspb.AuthEnvelope{
		SchemaVersion: 1,
		EventId:       uuid.New().String(),
		Ts:            timestamppb.Now(),
		AccountId:     accountID,
		WorldId:       0,
		Revision:      revision.Expected,
		Profile:       "",
		Payload: &eventspb.AuthEnvelope_AccountDeleted{
			AccountDeleted: &eventspb.AccountDeletedEvent{DeletedUnixMs: deletedAt.UnixMilli()},
		},
	})
}
