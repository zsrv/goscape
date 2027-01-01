package friends

import (
	"context"
	"errors"
	"log/slog"
	"time"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/telemetry"
)

// handler implements friendspb.FriendsServiceServer.
type handler struct {
	friendspb.UnimplementedFriendsServiceServer

	repos     *repositories
	subs      *subscriptions
	worldSubs *worldSubscriptions
	cfg       Config
	log       *slog.Logger

	// away is how long a world may be without a stream before its players are
	// shown offline.
	away       time.Duration
	background background
}

// profile returns the single profile this server serves. 254 pin
// (TS FriendServer @2e3bcf43): the friend server is single-profile —
// `private profile: string = Environment.NODE_PROFILE;` with one
// `repository` — so every routing decision uses the configured profile,
// never a request field (TS messages other than WORLD_CONNECT no longer
// carry a profile at the pin).
func (h *handler) profile() string {
	return h.cfg.Profile
}

// repo returns the single profile's repository (TS `this.repository`).
func (h *handler) repo() *Repository {
	return h.repos.get(h.profile())
}

// ensureWorld lazy-inits the world's player slot if not already known.
// TS-faithful behavior: FriendServer.ts lazily calls initializeWorld on
// the first non-WorldConnect message from a new world. Kept permanently.
//
// NAI-S1-D-LAZY-WORLDINIT — for reviewer traceability; not retired.
func (h *handler) ensureWorld(worldId int32) {
	h.repo().InitializeWorld(worldId, h.cfg.WorldPlayerLimit)
}

// WorldConnect initializes the world's slot. Mirrors TS FriendServer
// WORLD_CONNECT at 2e3bcf43 (FriendServer.ts:99-112). Re-init by the same
// world is a no-op that preserves that world's existing player counter
// (see Repository.InitializeWorld) — it does NOT reset it to 0.
//
// 254 pin: the profile-mismatch reject is BACK (244 had removed it) —
// TS closes the socket and logs:
//
//	if (profile === undefined || profile !== this.profile) {
//	    socket.close();
//	    console.error(`[Friends]: World ${world} tried to connect with incorrect profile: ${profile}`);
//	    return;
//	}
//
// goscape maps socket.close() to a FailedPrecondition gRPC error.
//
// The request says who is in the world now, and that replaces what was held
// about it: after a restart of this service nobody would be shown online until
// they logged in again, and after a crash of the world everybody would be. TS
// keeps the old table (FriendServerRepository.ts:48-54); see docs/PORTING.md.
// A world connects again whenever it has had to open SubscribeWorldEvents
// again.
//
// L45: TS WORLD_CONNECT also calls initializeWorld(world, socket),
// which terminates any prior socket for that world
// (`socketByWorld[world].terminate()`). goscape splits TS's single
// per-world WebSocket into two pieces — this one-shot WorldConnect init
// RPC and the persistent SubscribeWorldEvents push stream — so there is
// no socket to terminate HERE. The terminate-prior semantics are
// preserved in the equivalent layer: worldSubscriptions.register
// (world_subscriptions.go) closes the prior subscriber's done channel on
// re-subscribe. See NAI-S4A-D-PERPLAYER-NOT-PERWORLD-STREAM.
func (h *handler) WorldConnect(_ context.Context, req *friendspb.WorldConnectRequest) (*emptypb.Empty, error) {
	if req.Profile != h.profile() {
		h.log.Error("world tried to connect with incorrect profile",
			slog.Int("world", int(req.WorldId)), slog.String("profile", req.Profile))
		return nil, status.Errorf(codes.FailedPrecondition,
			"world %d tried to connect with incorrect profile: %s", req.WorldId, req.Profile)
	}
	h.replaceWorld(req.WorldId, req.Players)
	return &emptypb.Empty{}, nil
}

// replaceWorld makes players all who are in the world, and lets the followers
// of everybody for whom that changes something know, which the caller does not
// wait for.
func (h *handler) replaceWorld(worldId int32, players []*friendspb.OnlinePlayer) {
	changed := h.repo().ReplaceWorld(worldId, h.cfg.WorldPlayerLimit, players, func(other int32) bool {
		return h.worldSubs.connected(h.profile(), other)
	})
	if len(changed) == 0 {
		return
	}
	h.log.Info("the players of a world were replaced", slog.Int("world_id", int(worldId)),
		slog.Int("players", len(players)), slog.Int("changed", len(changed)))
	h.background.run(0, func(ctx context.Context) {
		for _, p := range changed {
			if ctx.Err() != nil {
				return
			}
			h.broadcastWorldToFollowers(ctx, h.profile(), p)
		}
	})
}

// worldAway is handler.away in a running service. A world that opens its stream
// again right away, as it does after anything passing, never had anybody leave.
const worldAway = time.Minute

// coercePrivateChat clamps a TS ChatModePrivate value to the valid range.
// Invalid values become 0 (ON). Mirrors TS FriendServer.ts:120-123.
func coercePrivateChat(v int32) int32 {
	if v < 0 || v > 2 {
		return 0
	}
	return v
}

// PlayerLogin registers the player on the given world. Always returns OK;
// PlayerLoginResponse.Accepted is false iff the world's player cap is
// reached. The world acts on the rejection in modules/world/tick.go's
// processLogins callback (slice 4c).
func (h *handler) PlayerLogin(ctx context.Context, req *friendspb.PlayerLoginRequest) (*friendspb.PlayerLoginResponse, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	pc := coercePrivateChat(req.PrivateChat)
	// TS-faithful: PLAYER_LOGIN unregisters first to dedupe across worlds.
	repo.Unregister(req.Username37)
	accepted := repo.Register(req.WorldId, req.Username37, pc, req.StaffLvl)
	if !accepted {
		h.log.Warn("friends-server player cap reached",
			slog.Int("world_id", int(req.WorldId)),
			slog.Uint64("username37", req.Username37),
		)
		// No broadcast on rejection — player isn't on any world.
		return &friendspb.PlayerLoginResponse{Accepted: false}, nil
	}
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &friendspb.PlayerLoginResponse{Accepted: true}, nil
}

// PlayerLogout removes the player from the world that says so. Idempotent on
// unknown players. Broadcasts the (now-offline) world to followers after
// Unregister. Somebody who has changed worlds is left alone: the word of the
// world they left can arrive after that of the one they are in, and TS, which
// goes by the name only (FriendServer.ts:143-165), shows them offline then.
func (h *handler) PlayerLogout(ctx context.Context, req *friendspb.PlayerLogoutRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	if in := repo.GetWorld(req.Username37); in != 0 && in != req.WorldId {
		return &emptypb.Empty{}, nil
	}
	repo.Unregister(req.Username37)
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// ChatSetMode updates the player's privateChat setting. Invalid values
// are coerced to 0 (ON), matching TS FriendServer.ts:176-179. No-op on
// unknown player (state lives at the player record, which doesn't exist
// pre-login).
func (h *handler) ChatSetMode(ctx context.Context, req *friendspb.ChatSetModeRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	repo.SetChatMode(req.Username37, coercePrivateChat(req.PrivateChat))
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// FriendlistAdd appends target to the player's friend set (idempotent).
// Sends a single-friend update to the adder for `target` (TS
// sendPlayerWorldUpdate at FriendServer.ts:200) and then broadcasts the
// adder's world to all followers (TS FriendServer.ts:204).
func (h *handler) FriendlistAdd(ctx context.Context, req *friendspb.FriendlistAddRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	if err := repo.AddFriend(ctx, req.Revision, req.Username37, req.TargetUsername37); err != nil {
		return nil, status.Errorf(codes.Internal, "AddFriend: %v", err)
	}
	h.sendPlayerWorldUpdate(ctx, h.profile(), req.Username37, req.TargetUsername37)
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// FriendlistDel removes target from the player's friend set (idempotent).
// Broadcasts the remover's world to followers (TS FriendServer.ts:221).
func (h *handler) FriendlistDel(ctx context.Context, req *friendspb.FriendlistDelRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	if err := repo.DeleteFriend(ctx, req.Username37, req.TargetUsername37); err != nil {
		return nil, status.Errorf(codes.Internal, "DeleteFriend: %v", err)
	}
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// IgnorelistAdd appends target to the player's ignore set (idempotent).
// Broadcasts the adder's world to followers (TS FriendServer.ts:238).
func (h *handler) IgnorelistAdd(ctx context.Context, req *friendspb.IgnorelistAddRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	if err := repo.AddIgnore(ctx, req.Username37, req.TargetUsername37); err != nil {
		return nil, status.Errorf(codes.Internal, "AddIgnore: %v", err)
	}
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// IgnorelistDel removes target from the player's ignore set (idempotent).
// Broadcasts the remover's world to followers (TS FriendServer.ts:255).
func (h *handler) IgnorelistDel(ctx context.Context, req *friendspb.IgnorelistDelRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	if err := repo.DeleteIgnore(ctx, req.Username37, req.TargetUsername37); err != nil {
		return nil, status.Errorf(codes.Internal, "DeleteIgnore: %v", err)
	}
	h.broadcastWorldToFollowers(ctx, h.profile(), req.Username37)
	return &emptypb.Empty{}, nil
}

// PrivateMessage resolves both endpoint accounts, emits the PM's
// PrivateChatEvent (chat is Kafka-only — documented TS divergence,
// spec docs/superpowers/specs/2026-07-07-chat-kafka-only-design.md;
// TS FriendServer.ts:266-284 inserts a private_chat row here instead),
// and routes a PrivateMessageDelivery to the target's open stream.
// Either endpoint missing → the PM is dropped silently — no event, no
// delivery, successful result (TS throws inside the message handler
// and the outer catch swallows it). Other resolve failures keep the
// codes.Internal posture.
//
// req.Coord rides the event (otherwise unused for routing). req.WorldId
// is unused for routing because the registry is keyed solely by
// (profile, username37); cross-world routing therefore falls out for free.
func (h *handler) PrivateMessage(ctx context.Context, req *friendspb.PrivateMessageRequest) (*emptypb.Empty, error) {
	repo := h.repo()
	h.ensureWorld(req.WorldId)
	fromID, toID, err := repo.ResolvePrivateMessageEndpoints(ctx, req.Username37, req.TargetUsername37)
	if err != nil {
		if errors.Is(err, errAccountMissing) {
			return &emptypb.Empty{}, nil
		}
		return nil, status.Errorf(codes.Internal, "ResolvePrivateMessageEndpoints: %v", err)
	}
	telemetry.Get().EmitPlayerInput(&eventspb.PlayerInputEnvelope{
		SchemaVersion: 1,
		EventId:       uuid.New().String(),
		Ts:            timestamppb.Now(),
		AccountId:     fromID,
		WorldId:       req.WorldId,
		Revision:      req.Revision,
		// The ORIGINATING world's profile (bridges.go sends cfg.NodeProfile
		// on every PrivateMessageRequest), matching req.WorldId on the line
		// above — not h.profile(), this friends server's own. WorldConnect
		// makes the two equal here by rejecting a profile mismatch, but the
		// event describes where the PM came from, so it reads it from the
		// request like world_id does.
		Profile: req.Profile,
		Payload: &eventspb.PlayerInputEnvelope_PrivateChat{
			PrivateChat: &eventspb.PrivateChatEvent{
				RecipientAccountId: toID,
				Text:               req.Chat,
				Coord:              req.Coord,
			},
		},
	})
	h.subs.message(h.profile(), req.TargetUsername37, &friendspb.PrivateMessageDelivery{
		FromUsername37: req.Username37,
		StaffLvl:       req.StaffLvl,
		PmId:           req.PmId,
		Chat:           req.Chat,
	})
	return &emptypb.Empty{}, nil
}

// SubscribeUpdates streams server -> world friends updates for one
// (profile, worldId, username37) triple. Mirrors TS FriendServer's
// WebSocket-per-world push channel, but proto-typed per (world, player).
// Sends initial UPDATE_FRIENDLIST + UPDATE_IGNORELIST snapshots on
// attach, then drains the subscriber's channel until the stream context
// or done signal.
//
// Replaces the slice-1 codes.Unimplemented stub.
//
// NAI-S4A-D-PERPLAYER-NOT-PERWORLD-STREAM — proto-baked architectural
// choice; TS keeps one socket per (profile, world), goscape one stream
// per (profile, world, player). Permanent.
func (h *handler) SubscribeUpdates(req *friendspb.SubscribeUpdatesRequest, stream friendspb.FriendsService_SubscribeUpdatesServer) error {
	h.ensureWorld(req.WorldId)

	sub := newSubscriber(h.profile(), req.WorldId, req.Username37)
	h.subs.register(sub)
	defer h.subs.deregister(sub)

	ctx := stream.Context()

	// Initial snapshots (TS FriendServer sendFriendsListToPlayer +
	// sendIgnoreListToPlayer, FriendServer.ts:138-139, but on subscribe
	// instead of login).
	if err := h.sendInitialFriendlist(ctx, h.profile(), stream, req.Username37); err != nil {
		return err
	}
	if err := h.sendInitialIgnorelist(ctx, h.profile(), stream, req.Username37); err != nil {
		return err
	}

	return sub.serve(ctx, stream.Send, h.repo().GetWorld)
}

// sendInitialFriendlist mirrors TS sendFriendsListToPlayer
// (FriendServer.ts:421-431 @1d25566c): one FriendlistUpdate with every
// friend and the world it is on, 0 if offline or hidden from the viewer.
//
// The order is the one TS getFriends builds
// (FriendServerRepository.ts:130-159), and the client lists friends in the
// order it is told about them:
//
//  1. Friends the viewer can see online, world by world in ascending world
//     id, and within a world in the order of that world's player table.
//  2. Everyone else on the friend list (offline, or online but hidden by
//     their private-chat setting or ignore list), with world 0, in
//     friend-list order (oldest first).
//
// goscape used to send the whole list in friend-list order.
func (h *handler) sendInitialFriendlist(ctx context.Context, profile string, stream friendspb.FriendsService_SubscribeUpdatesServer, viewer uint64) error {
	repo := h.repos.get(profile)
	friends, err := repo.GetFriends(ctx, viewer)
	if err != nil {
		return status.Errorf(codes.Internal, "GetFriends: %v", err)
	}

	entries := make([]*friendspb.FriendEntry, 0, len(friends))
	listed := make(map[uint64]bool, len(friends))
	for _, placed := range repo.PlacedAmong(friends) {
		if !h.visibleTo(ctx, profile, viewer, placed.Username37) {
			continue
		}
		entries = append(entries, &friendspb.FriendEntry{WorldId: placed.WorldId, Username37: placed.Username37})
		listed[placed.Username37] = true
	}
	for _, f := range friends {
		if !listed[f] {
			entries = append(entries, &friendspb.FriendEntry{WorldId: 0, Username37: f})
		}
	}

	return stream.Send(&friendspb.FriendsUpdate{
		Update: &friendspb.FriendsUpdate_Friendlist{
			Friendlist: &friendspb.FriendlistUpdate{Entries: entries},
		},
	})
}

// sendInitialIgnorelist mirrors TS sendIgnoreListToPlayer
// (FriendServer.ts:461-471).
func (h *handler) sendInitialIgnorelist(ctx context.Context, profile string, stream friendspb.FriendsService_SubscribeUpdatesServer, viewer uint64) error {
	repo := h.repos.get(profile)
	ignores, err := repo.GetIgnores(ctx, viewer)
	if err != nil {
		return status.Errorf(codes.Internal, "GetIgnores: %v", err)
	}
	return stream.Send(&friendspb.FriendsUpdate{
		Update: &friendspb.FriendsUpdate_Ignorelist{
			Ignorelist: &friendspb.IgnorelistUpdate{Username37: ignores},
		},
	})
}

// visibleTo reports whether viewer may see that other is online, for the
// initial snapshot. A failed lookup counts as not visible. For the
// broadcast hot path use IsVisibleToMany.
func (h *handler) visibleTo(ctx context.Context, profile string, viewer, other uint64) bool {
	visible, err := h.repos.get(profile).IsVisibleTo(ctx, viewer, other)
	if err != nil {
		h.log.Warn("IsVisibleTo failed; treating as not visible",
			slog.String("profile", profile),
			slog.Uint64("viewer", viewer),
			slog.Uint64("other", other),
			slog.Any("err", err))
		return false
	}
	return visible
}

// broadcastWorldToFollowers fans out a one-entry FriendlistUpdate to
// each of `other`'s followers that has an open subscription. Mirrors
// TS FriendServer.broadcastWorldToFollowers (FriendServer.ts:473-479).
// Errors are logged at Warn but never block the RPC caller; the
// friends-server is best-effort by design.
//
// NAI-S1-D-NO-FOLLOWER-BROADCAST — slice 4a retires this tag by wiring
// this helper into the seven mutating RPC handlers.
func (h *handler) broadcastWorldToFollowers(ctx context.Context, profile string, other uint64) {
	repo := h.repos.get(profile)
	followers, err := repo.GetFollowers(ctx, other)
	if err != nil {
		h.log.Warn("broadcastWorldToFollowers: GetFollowers failed",
			slog.String("profile", profile),
			slog.Uint64("other", other),
			slog.Any("err", err))
		return
	}
	followers = h.subs.listening(profile, followers)
	if len(followers) == 0 {
		return
	}
	visibility, err := repo.IsVisibleToMany(ctx, followers, other)
	if err != nil {
		h.log.Warn("broadcastWorldToFollowers: IsVisibleToMany failed",
			slog.String("profile", profile),
			slog.Uint64("other", other),
			slog.Any("err", err))
		return
	}
	for _, viewer := range followers {
		h.subs.friend(profile, viewer, other, visibility[viewer])
	}
}

// sendPlayerWorldUpdate pushes a single-friend update to viewer's
// subscription. Mirrors TS FriendServer.sendPlayerWorldUpdate
// (FriendServer.ts:490-506). Called by FriendlistAdd to notify the
// adder of the new friend's current world.
func (h *handler) sendPlayerWorldUpdate(ctx context.Context, profile string, viewer, other uint64) {
	repo := h.repos.get(profile)
	visible, err := repo.IsVisibleTo(ctx, viewer, other)
	if err != nil {
		h.log.Warn("sendPlayerWorldUpdate: IsVisibleTo failed",
			slog.String("profile", profile),
			slog.Uint64("viewer", viewer),
			slog.Uint64("other", other),
			slog.Any("err", err))
		visible = false
	}
	h.subs.friend(profile, viewer, other, visible)
}

// --- slice 5a: RELAY_* admin relay handlers ---
//
// All Relay* methods forward a WorldEvent to the target (profile, world)'s
// SubscribeWorldEvents subscriber. No-op if no world is subscribed for
// (req.Profile, req.TargetWorldId) (matches TS FriendServer.ts:298-302
// silent-drop on missing socketByWorld[profile][world]). No auth check
// at this layer.
//
// NAI-S5A-D-NO-ADMIN-AUTH-AT-SERVER — friends-server is dumb routing;
//   admin checks live on both sender and receiver world. Permanent.
// NAI-S5A-D-DISPATCHER-NO-ACTION — slice 5a default WorldEventsDispatcher
//   on the receiving side logs only; slice 5b retires this piecewise as
//   each opcode's world-state action is wired.

func (h *handler) RelayMute(ctx context.Context, req *friendspb.RelayMuteRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Mute{Mute: &friendspb.MuteEvent{
			Username37:   req.Username37,
			MutedUntilMs: req.MutedUntilMs,
		}},
	})
}

func (h *handler) RelayKick(ctx context.Context, req *friendspb.RelayKickRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Kick{Kick: &friendspb.KickEvent{Username37: req.Username37}},
	})
}

func (h *handler) RelayShutdown(ctx context.Context, req *friendspb.RelayShutdownRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Shutdown{Shutdown: &friendspb.ShutdownEvent{DurationTicks: req.DurationTicks}},
	})
}

func (h *handler) RelayBroadcast(ctx context.Context, req *friendspb.RelayBroadcastRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Broadcast{Broadcast: &friendspb.BroadcastEvent{Message: req.Message}},
	})
}

func (h *handler) RelayTrack(ctx context.Context, req *friendspb.RelayTrackRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Track{Track: &friendspb.TrackEvent{Username37: req.Username37, State: req.State}},
	})
}

func (h *handler) RelayReload(ctx context.Context, req *friendspb.RelayReloadRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_Reload{Reload: &friendspb.ReloadEvent{}},
	})
}

func (h *handler) RelayClearLogins(ctx context.Context, req *friendspb.RelayClearLoginsRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_ClearLogins{ClearLogins: &friendspb.ClearLoginsEvent{}},
	})
}

func (h *handler) RelayClearLogouts(ctx context.Context, req *friendspb.RelayClearLogoutsRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_ClearLogouts{ClearLogouts: &friendspb.ClearLogoutsEvent{}},
	})
}

func (h *handler) RelayQueueScript(ctx context.Context, req *friendspb.RelayQueueScriptRequest) (*friendspb.RelayResponse, error) {
	return h.relay(ctx, req.Profile, req.TargetWorldId, &friendspb.WorldEvent{
		Event: &friendspb.WorldEvent_QueueScript{QueueScript: &friendspb.QueueScriptEvent{
			ScriptName: req.ScriptName,
			Username37: req.Username37,
		}},
	})
}

// relayTimeout is how long a relay waits for the world it is for to take the
// event.
const relayTimeout = 3 * time.Second

// relay hands ev to the world it is for, and says whether it went out on that
// world's stream. A world of another profile is another friends service's.
func (h *handler) relay(ctx context.Context, profile string, world int32, ev *friendspb.WorldEvent) (*friendspb.RelayResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, relayTimeout)
	defer cancel()
	sent := profile == h.profile() && h.worldSubs.send(ctx, profile, world, ev)
	return &friendspb.RelayResponse{Sent: sent}, nil
}

// ListWorlds names the worlds that a relay reaches.
func (h *handler) ListWorlds(context.Context, *friendspb.ListWorldsRequest) (*friendspb.ListWorldsResponse, error) {
	resp := &friendspb.ListWorldsResponse{}
	for _, w := range h.worldSubs.list() {
		resp.Worlds = append(resp.Worlds, &friendspb.ListWorldsResponse_World{WorldId: w.worldId, Profile: w.profile})
	}
	return resp, nil
}

// SubscribeWorldEvents streams server -> world admin events for one
// (profile, world) pair. One subscriber per (profile, worldId);
// re-subscribe terminates the prior. Slice 5a opens the stream; slice 5b
// layers world-state action handlers on the world side via
// WorldEventsDispatcher.
//
// Replaces the slice-1 codes.Unimplemented stub.
func (h *handler) SubscribeWorldEvents(req *friendspb.SubscribeWorldEventsRequest, stream friendspb.FriendsService_SubscribeWorldEventsServer) error {
	sub := newWorldSubscriber(h.profile(), req.WorldId)
	h.worldSubs.register(sub)
	err := sub.serve(stream.Context(), stream.Send)
	h.worldSubs.deregister(sub)

	h.background.run(h.away, func(context.Context) {
		if !h.worldSubs.connected(h.profile(), req.WorldId) {
			h.replaceWorld(req.WorldId, nil)
		}
	})
	return err
}
