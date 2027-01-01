// Package friends hosts the friends-server gRPC module. The Repository
// keeps presence state (worlds, players, privateChat, staffLvl) in
// memory and persists friend / ignore lists to the central database via
// *gamedb.DB. The schema lives at pkg/gamedb/migrations/.
package friends

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/zsrv/goscape/pkg/friendspb"
	"github.com/zsrv/goscape/pkg/gamedb"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// errAccountMissing is ResolvePrivateMessageEndpoints' sentinel for "an
// endpoint account does not exist". Mirrors TS FriendServer.ts:270-271,
// where executeTakeFirstOrThrow throws and the outer catch drops the
// PM. The handler maps it to a silent drop (no delivery, success RPC).
var errAccountMissing = errors.New("account missing")

// How many friends a player may have: 100, and a member 200 in worlds from 244
// on, `account.members ? 200 : 100` (FriendServerRepository.ts:229). At 225 it
// is 100 for everybody. The ignore list holds 100 everywhere
// (FriendServerRepository.ts:270).
const (
	friendListLimit        = 100
	membersFriendListLimit = 200
	membersFriendsSince    = 244
	ignoreListLimit        = 100
)

// repositories is the lazily-populated per-profile Repository registry.
// Mirrors TS 244 FriendServer.repositories[profile]
// (FriendServer.ts:64-67 declaration, :439-447 lazy creation in
// initializeWorld). All Repositories share one *gamedb.DB; profile
// scoping happens inside each Repository's SQL (r.profile) and in-memory
// maps.
type repositories struct {
	mu sync.Mutex
	db *gamedb.DB
	by map[string]*Repository
}

func newRepositories(db *gamedb.DB) *repositories {
	return &repositories{db: db, by: make(map[string]*Repository)}
}

// get returns the profile's Repository, creating it on first use
// (TS FriendServer.ts:443-445 `if (!this.repositories[profile])`).
func (rs *repositories) get(profile string) *Repository {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r, ok := rs.by[profile]
	if !ok {
		r = NewRepository(rs.db, profile)
		rs.by[profile] = r
	}
	return r
}

// Repository is the friends/ignores/presence store. Presence (worlds,
// players, privateChat, staffLvl) lives in-memory and is guarded by mu.
// Friends and ignores persist to the central database via db. profile
// scopes every SQL operation, mirroring the TS FriendServerRepository(profile)
// ctor.
type Repository struct {
	mu      sync.RWMutex
	db      *gamedb.DB
	profile string
	worlds  map[int32]*worldState
	players map[uint64]*playerState
}

type worldState struct {
	playerCount int
	limit       int

	// slots is the world's player table, TS playersByWorld[world]
	// (FriendServerRepository.ts:13-16 @1d25566c): limit entries, each a
	// logged-in player or free. A login takes the first free slot and a
	// logout frees its slot, so the table's order is not login order. It
	// is the order a world's online friends are listed in (getFriends,
	// FriendServerRepository.ts:138-141).
	slots []rosterSlot
}

// rosterSlot is one entry of a world's player table.
type rosterSlot struct {
	taken      bool
	username37 uint64
}

func newWorldState(limit int) *worldState {
	return &worldState{limit: limit, slots: make([]rosterSlot, max(limit, 0))}
}

// Placement is a logged-in player and the world it is on.
type Placement struct {
	WorldId    int32
	Username37 uint64
}

// playerState tracks a logged-in player's world placement and chat-mode
// settings. privateChat is the TS ChatModePrivate enum: 0=ON, 1=FRIENDS,
// 2=OFF (see Engine-TS ChatModes.ts).
type playerState struct {
	worldId     int32
	privateChat int32
	staffLvl    int32
}

func NewRepository(db *gamedb.DB, profile string) *Repository {
	return &Repository{
		db:      db,
		profile: profile,
		worlds:  make(map[int32]*worldState),
		players: make(map[uint64]*playerState),
	}
}

// GetWorld returns the world id the player is logged in to, or 0 if the
// player is not currently registered.
func (r *Repository) GetWorld(username37 uint64) int32 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if ps, ok := r.players[username37]; ok {
		return ps.worldId
	}
	return 0
}

// InitializeWorld makes the world known, with nobody in it, unless it is
// already (TS FriendServerRepository.initializeWorld,
// FriendServerRepository.ts:48-54).
func (r *Repository) InitializeWorld(worldId int32, limit int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.worlds[worldId]; ok {
		return
	}
	r.worlds[worldId] = newWorldState(limit)
}

// ReplaceWorld makes players all who are in the world, in the order of its
// player table, and returns those for whom that changed something, whether
// they are in it now or were before.
//
// Somebody who is in another world that is connected stays there: a player
// changes worlds by logging out of one and into the other, so that the list is
// older than what the other world said.
func (r *Repository) ReplaceWorld(worldId int32, limit int, players []*friendspb.OnlinePlayer, connected func(worldId int32) bool) []uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	before := map[uint64]playerState{}
	if ws, ok := r.worlds[worldId]; ok {
		for _, s := range ws.slots {
			if p, ok := r.players[s.username37]; s.taken && ok {
				before[s.username37] = *p
				delete(r.players, s.username37)
			}
		}
	}
	ws := newWorldState(limit)
	r.worlds[worldId] = ws
	var changed []uint64
	for _, p := range players {
		if was, ok := r.players[p.Username37]; ok {
			if was.worldId == worldId || connected(was.worldId) {
				continue
			}
			r.remove(p.Username37)
		}
		if !r.place(worldId, p.Username37, coercePrivateChat(p.PrivateChat), p.StaffLvl) {
			break
		}
		if before[p.Username37] != *r.players[p.Username37] {
			changed = append(changed, p.Username37)
		}
		delete(before, p.Username37)
	}
	return append(changed, slices.Sorted(maps.Keys(before))...)
}

// Register places the player on the given world, in the first free slot
// of its player table. Returns false iff the table is full, or the world
// has not been initialized. Callers must Unregister the player first to
// dedupe across worlds (TS does this in PLAYER_LOGIN, FriendServer.ts:125-127).
// TS FriendServerRepository.register (FriendServerRepository.ts:71-91
// @1d25566c).
func (r *Repository) Register(worldId int32, username37 uint64, privateChat, staffLvl int32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.place(worldId, username37, privateChat, staffLvl)
}

// place is Register for whoever holds the lock.
func (r *Repository) place(worldId int32, username37 uint64, privateChat, staffLvl int32) bool {
	ws, ok := r.worlds[worldId]
	if !ok {
		return false
	}
	slot := slices.IndexFunc(ws.slots, func(s rosterSlot) bool { return !s.taken })
	if slot == -1 {
		return false
	}
	ws.slots[slot] = rosterSlot{taken: true, username37: username37}
	r.players[username37] = &playerState{
		worldId:     worldId,
		privateChat: privateChat,
		staffLvl:    staffLvl,
	}
	ws.playerCount++
	return true
}

// Unregister removes the player from whichever world they're on and
// decrements that world's playerCount. No-op if the player is not
// registered (TS FriendServer unregister is also a no-op on miss).
func (r *Repository) Unregister(username37 uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.remove(username37)
}

// remove is Unregister for whoever holds the lock.
func (r *Repository) remove(username37 uint64) {
	ps, ok := r.players[username37]
	if !ok {
		return
	}
	if ws, ok := r.worlds[ps.worldId]; ok {
		if ws.playerCount > 0 {
			ws.playerCount--
		}
		// FriendServerRepository.ts:100-104: the first slot holding the
		// player is freed.
		slot := slices.IndexFunc(ws.slots, func(s rosterSlot) bool { return s.taken && s.username37 == username37 })
		if slot != -1 {
			ws.slots[slot] = rosterSlot{}
		}
	}
	delete(r.players, username37)
}

// PlacedAmong returns the logged-in players among candidates with the
// world each is on, ordered by world id and then by slot in that world's
// player table. This is the order TS getFriends walks to list a player's
// online friends (FriendServerRepository.ts:134-141 @1d25566c):
//
//	for (const [worldId, worldPlayers] of this.playersByWorld.entries()) {
//	    const friendsOnWorld = worldPlayers.filter(p => p !== null)
//	        .filter(p => this.playerFriends[username].includes(p));
func (r *Repository) PlacedAmong(candidates []uint64) []Placement {
	if len(candidates) == 0 {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []Placement
	for _, worldId := range slices.Sorted(maps.Keys(r.worlds)) {
		for _, slot := range r.worlds[worldId].slots {
			if slot.taken && slices.Contains(candidates, slot.username37) {
				out = append(out, Placement{WorldId: worldId, Username37: slot.username37})
			}
		}
	}
	return out
}

// SetChatMode updates the player's privateChat setting. No-op if the
// player is not registered.
func (r *Repository) SetChatMode(username37 uint64, privateChat int32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ps, ok := r.players[username37]; ok {
		ps.privateChat = privateChat
	}
}

// GetChatMode returns the player's privateChat setting, or 0 (ON) if the
// player is not registered.
func (r *Repository) GetChatMode(username37 uint64) int32 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if ps, ok := r.players[username37]; ok {
		return ps.privateChat
	}
	return 0
}

// accountID resolves username37 to its account row id via the central
// database — the friend server verifying a username IS this query
// (TS FriendServerRepository.ts:216-217/256; FriendServer.ts:270-271).
// ok=false with nil error when the account does not exist.
func (r *Repository) accountID(ctx context.Context, username37 uint64) (int64, bool, error) {
	var id int64
	err := r.db.QueryRowContext(ctx,
		r.db.Rebind(`SELECT id FROM account WHERE username = ? LIMIT 1`),
		jstring.FromBase37(username37),
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("accountID: %w", err)
	}
	return id, true, nil
}

// AddFriend adds target to owner's friend list, resolving both accounts
// against the central database like TS FriendServerRepository.addFriend
// (FriendServerRepository.ts:204-245): either account missing → silent
// no-op; duplicate → no-op; cap 100 or 200, by the revision of the world. TS counts the cap
// across ALL profiles (no profile filter on the count query,
// FriendServerRepository.ts:224-228) — quirk mirrored. The whole
// read-modify-write runs in one tx so a concurrent DeleteFriend cannot
// interleave (retained from the DB-2-era fix).
func (r *Repository) AddFriend(ctx context.Context, revision uint32, owner, target uint64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("AddFriend: begin tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var ownerID, members int64
	err = tx.QueryRowContext(ctx,
		r.db.Rebind(`SELECT id, members FROM account WHERE username = ? LIMIT 1`),
		jstring.FromBase37(owner),
	).Scan(&ownerID, &members)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // TS :219-222 — missing owner, drop silently
	}
	if err != nil {
		return fmt.Errorf("AddFriend: resolve owner: %w", err)
	}

	var targetID int64
	err = tx.QueryRowContext(ctx,
		r.db.Rebind(`SELECT id FROM account WHERE username = ? LIMIT 1`),
		jstring.FromBase37(target),
	).Scan(&targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // TS :219-222 — missing target, drop silently
	}
	if err != nil {
		return fmt.Errorf("AddFriend: resolve target: %w", err)
	}

	var dup int
	err = tx.QueryRowContext(ctx,
		r.db.Rebind(`SELECT COUNT(*) FROM friendlist WHERE profile = ? AND account_id = ? AND friend_account_id = ?`),
		r.profile, ownerID, targetID,
	).Scan(&dup)
	if err != nil {
		return fmt.Errorf("AddFriend: dup check: %w", err)
	}
	if dup == 0 {
		var total int
		err = tx.QueryRowContext(ctx,
			r.db.Rebind(`SELECT COUNT(*) FROM friendlist WHERE account_id = ?`),
			ownerID,
		).Scan(&total)
		if err != nil {
			return fmt.Errorf("AddFriend: cap check: %w", err)
		}
		limit := friendListLimit
		if members != 0 && revision >= membersFriendsSince {
			limit = membersFriendListLimit
		}
		if total >= limit {
			if err := tx.Commit(); err != nil {
				return fmt.Errorf("AddFriend: commit: %w", err)
			}
			committed = true
			return nil
		}
		if _, err = tx.ExecContext(ctx,
			r.db.Rebind(`INSERT INTO friendlist (profile, account_id, friend_account_id) VALUES (?, ?, ?)`),
			r.profile, ownerID, targetID,
		); err != nil {
			if gamedb.IsForeignKeyViolation(err) {
				// Account deleted between resolve and insert (possible
				// under Postgres read-committed) — same outcome as the
				// TS missing-account path: drop silently (spec §Error
				// handling). Deferred rollback cleans up.
				return nil
			}
			return fmt.Errorf("AddFriend: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("AddFriend: commit: %w", err)
	}
	committed = true
	return nil
}

// DeleteFriend removes target from owner's friend list via account
// subqueries (TS FriendServerRepository.deleteFriend,
// FriendServerRepository.ts:196-201). No-op when either username has
// no account or the row does not exist.
func (r *Repository) DeleteFriend(ctx context.Context, owner, target uint64) error {
	_, err := r.db.ExecContext(ctx,
		r.db.Rebind(`DELETE FROM friendlist
		 WHERE profile = ?
		   AND account_id IN (SELECT id FROM account WHERE username = ?)
		   AND friend_account_id IN (SELECT id FROM account WHERE username = ?)`),
		r.profile, jstring.FromBase37(owner), jstring.FromBase37(target),
	)
	if err != nil {
		return fmt.Errorf("DeleteFriend: %w", err)
	}
	return nil
}

// GetFriends returns owner's friend list as username37s, oldest entry
// first. Mirrors TS loadFriends' double INNER JOIN + orderBy f.created
// asc (FriendServerRepository.ts:356-370).
func (r *Repository) GetFriends(ctx context.Context, owner uint64) ([]uint64, error) {
	rows, err := r.db.QueryContext(ctx,
		r.db.Rebind(`SELECT a.username FROM account AS a
		 INNER JOIN friendlist AS f ON a.id = f.friend_account_id
		 INNER JOIN account AS local ON local.id = f.account_id
		 WHERE local.username = ? AND f.profile = ?
		 ORDER BY f.created ASC`),
		jstring.FromBase37(owner), r.profile,
	)
	if err != nil {
		return nil, fmt.Errorf("GetFriends: %w", err)
	}
	defer rows.Close()

	var out []uint64
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, fmt.Errorf("GetFriends scan: %w", err)
		}
		out = append(out, jstring.ToBase37(u))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetFriends rows: %w", err)
	}
	return out, nil
}

// AddIgnore mirrors TS addIgnore (FriendServerRepository.ts:247-296):
// resolves the OWNER only (missing → no-op); the target is stored as a
// raw username string with NO existence check — ignoring a player who
// doesn't exist is allowed. Cap 100, counted across ALL profiles (TS
// quirk, :264-268). ON CONFLICT DO NOTHING matches TS's sqlite branch
// (:284-285) and is valid on both goscape backends.
func (r *Repository) AddIgnore(ctx context.Context, owner, target uint64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("AddIgnore: begin tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	var ownerID int64
	err = tx.QueryRowContext(ctx,
		r.db.Rebind(`SELECT id FROM account WHERE username = ? LIMIT 1`),
		jstring.FromBase37(owner),
	).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // TS :258-260
	}
	if err != nil {
		return fmt.Errorf("AddIgnore: resolve owner: %w", err)
	}

	var total int
	err = tx.QueryRowContext(ctx,
		r.db.Rebind(`SELECT COUNT(*) FROM ignorelist WHERE account_id = ?`),
		ownerID,
	).Scan(&total)
	if err != nil {
		return fmt.Errorf("AddIgnore: cap check: %w", err)
	}
	if total >= ignoreListLimit {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("AddIgnore: commit: %w", err)
		}
		committed = true
		return nil
	}

	if _, err = tx.ExecContext(ctx,
		r.db.Rebind(`INSERT INTO ignorelist (profile, account_id, value) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`),
		r.profile, ownerID, jstring.FromBase37(target),
	); err != nil {
		if gamedb.IsForeignKeyViolation(err) {
			return nil // owner deleted mid-flight — TS missing-owner outcome
		}
		return fmt.Errorf("AddIgnore: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("AddIgnore: commit: %w", err)
	}
	committed = true
	return nil
}

// DeleteIgnore removes value from owner's ignore list
// (TS FriendServerRepository.deleteIgnore, :310-315: where profile,
// value, account-subquery).
func (r *Repository) DeleteIgnore(ctx context.Context, owner, target uint64) error {
	_, err := r.db.ExecContext(ctx,
		r.db.Rebind(`DELETE FROM ignorelist
		 WHERE profile = ? AND value = ?
		   AND account_id IN (SELECT id FROM account WHERE username = ?)`),
		r.profile, jstring.FromBase37(target), jstring.FromBase37(owner),
	)
	if err != nil {
		return fmt.Errorf("DeleteIgnore: %w", err)
	}
	return nil
}

// GetIgnores returns owner's ignore list as username37s, oldest first
// (TS loadIgnores, :372-386: join owner account, select i.value,
// orderBy i.created asc; values round-trip through toBase37).
func (r *Repository) GetIgnores(ctx context.Context, owner uint64) ([]uint64, error) {
	rows, err := r.db.QueryContext(ctx,
		r.db.Rebind(`SELECT i.value FROM account AS local
		 INNER JOIN ignorelist AS i ON local.id = i.account_id
		 WHERE local.username = ? AND i.profile = ?
		 ORDER BY i.created ASC`),
		jstring.FromBase37(owner), r.profile,
	)
	if err != nil {
		return nil, fmt.Errorf("GetIgnores: %w", err)
	}
	defer rows.Close()

	var out []uint64
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("GetIgnores scan: %w", err)
		}
		out = append(out, jstring.ToBase37(v))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetIgnores rows: %w", err)
	}
	return out, nil
}

// GetFollowers returns the username37s of all players who have target
// in their friend list. TS computes this from its in-memory cache
// (FriendServerRepository.ts:176-180); goscape keeps its established
// SQL mechanism, now id-keyed, backed by idx_friendlist_friend.
func (r *Repository) GetFollowers(ctx context.Context, target uint64) ([]uint64, error) {
	rows, err := r.db.QueryContext(ctx,
		r.db.Rebind(`SELECT local.username FROM friendlist AS f
		 INNER JOIN account AS local ON local.id = f.account_id
		 INNER JOIN account AS a ON a.id = f.friend_account_id
		 WHERE f.profile = ? AND a.username = ?`),
		r.profile, jstring.FromBase37(target),
	)
	if err != nil {
		return nil, fmt.Errorf("GetFollowers: %w", err)
	}
	defer rows.Close()

	var out []uint64
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, fmt.Errorf("GetFollowers scan: %w", err)
		}
		out = append(out, jstring.ToBase37(u))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("GetFollowers rows: %w", err)
	}
	return out, nil
}

// IsVisibleTo applies TS visibility rules (FriendServerRepository.isVisibleTo,
// FriendServerRepository.ts:332-355), in order:
//
//  1. viewer is staff (staffLvl > 1)   -> always visible
//  2. other has ignored viewer         -> never visible
//  3. other.privateChat 0 (ON)         -> always visible
//     other.privateChat 1 (FRIENDS)    -> visible only if viewer is in other's friend set
//     other.privateChat 2 (OFF)        -> never visible
//
// If other is not registered (no presence row), returns (false, nil).
//
// Locking discipline: r.mu is released before any SQL call to avoid holding
// the in-memory mutex across I/O.
func (r *Repository) IsVisibleTo(ctx context.Context, viewer, other uint64) (bool, error) {
	r.mu.RLock()
	ps, ok := r.players[other]
	if !ok {
		r.mu.RUnlock()
		return false, nil
	}
	mode := ps.privateChat
	viewerStaff := r.isStaffLocked(viewer)
	r.mu.RUnlock()

	// 1. Staff see everyone (TS playerStaff = registered with staffLvl > 1).
	if viewerStaff {
		return true, nil
	}

	// 2. If other has ignored viewer, other's online status is hidden.
	ignored, err := r.isIgnoredBy(ctx, other, viewer)
	if err != nil {
		return false, err
	}
	if ignored {
		return false, nil
	}

	switch mode {
	case 0: // ON
		return true, nil
	case 1: // FRIENDS
		var count int
		err := r.db.QueryRowContext(ctx,
			r.db.Rebind(`SELECT COUNT(*) FROM friendlist AS f
			 INNER JOIN account AS local ON local.id = f.account_id
			 INNER JOIN account AS a ON a.id = f.friend_account_id
			 WHERE f.profile = ? AND local.username = ? AND a.username = ?`),
			r.profile, jstring.FromBase37(other), jstring.FromBase37(viewer),
		).Scan(&count)
		if err != nil {
			return false, fmt.Errorf("IsVisibleTo: %w", err)
		}
		return count > 0, nil
	default: // OFF or unknown
		return false, nil
	}
}

// isStaffLocked reports whether username37 is registered with staffLvl > 1.
// Mirrors TS playerStaff membership (FriendServerRepository.ts:82-83 @dee467c8).
// Caller must hold r.mu (read or write).
func (r *Repository) isStaffLocked(username37 uint64) bool {
	ps, ok := r.players[username37]
	return ok && ps.staffLvl > 1
}

// isIgnoredBy reports whether owner has target on its ignore list
// (TS playerIgnores[other].includes(viewer), FriendServerRepository.ts:339).
func (r *Repository) isIgnoredBy(ctx context.Context, owner, target uint64) (bool, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		r.db.Rebind(`SELECT COUNT(*) FROM ignorelist AS i
		 INNER JOIN account AS local ON local.id = i.account_id
		 WHERE i.profile = ? AND local.username = ? AND i.value = ?`),
		r.profile, jstring.FromBase37(owner), jstring.FromBase37(target),
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("isIgnoredBy: %w", err)
	}
	return count > 0, nil
}

// IsVisibleToMany is the batched analogue of IsVisibleTo. Returns a
// map[viewer]bool with one entry per input viewer. The empty result is
// a valid response — callers must check the map, not nil.
//
// Locking discipline: same as IsVisibleTo — r.mu is released before any
// SQL call.
//
// Algorithm:
//
//	other.privateChat 0 (ON)      -> all viewers true
//	other.privateChat 1 (FRIENDS) -> one SQL IN query against friendlist
//	                                 where owner = other and target IN
//	                                 viewers; viewers in result are true
//	other.privateChat 2 (OFF)     -> all viewers false
//	other has no presence row     -> all viewers false
//
// Slice 4a uses this from handler.broadcastWorldToFollowers to avoid
// the N+1 round trips that a scalar-IsVisibleTo loop would incur.
func (r *Repository) IsVisibleToMany(ctx context.Context, viewers []uint64, other uint64) (map[uint64]bool, error) {
	out := make(map[uint64]bool, len(viewers))
	if len(viewers) == 0 {
		return out, nil
	}

	r.mu.RLock()
	ps, ok := r.players[other]
	if !ok {
		r.mu.RUnlock()
		for _, v := range viewers {
			out[v] = false
		}
		return out, nil
	}
	mode := ps.privateChat
	staff := make(map[uint64]bool, len(viewers))
	for _, v := range viewers {
		if r.isStaffLocked(v) {
			staff[v] = true
		}
	}
	r.mu.RUnlock()

	// Viewers that `other` has ignored — hidden regardless of chat mode.
	ignored, err := r.ignoreValuesAmong(ctx, other, viewers)
	if err != nil {
		return nil, fmt.Errorf("IsVisibleToMany: %w", err)
	}

	// For FRIENDS mode, the set of viewers in other's friend list.
	var friends map[uint64]bool
	if mode == 1 {
		friends, err = r.friendTargetsAmong(ctx, other, viewers)
		if err != nil {
			return nil, fmt.Errorf("IsVisibleToMany: %w", err)
		}
	}

	for _, v := range viewers {
		switch {
		case staff[v]: // 1. staff see everyone
			out[v] = true
		case ignored[v]: // 2. other ignores viewer
			out[v] = false
		case mode == 0: // ON
			out[v] = true
		case mode == 1: // FRIENDS
			out[v] = friends[v]
		default: // OFF or unknown
			out[v] = false
		}
	}
	return out, nil
}

// friendTargetsAmong returns the subset of candidates present in
// owner's friend list, via one IN query over usernames (id-keyed
// analogue of the old username37 IN probe; avoids N+1).
func (r *Repository) friendTargetsAmong(ctx context.Context, owner uint64, candidates []uint64) (map[uint64]bool, error) {
	found := make(map[uint64]bool, len(candidates))
	if len(candidates) == 0 {
		return found, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(candidates)), ",")
	args := make([]any, 0, 2+len(candidates))
	args = append(args, r.profile, jstring.FromBase37(owner))
	for _, c := range candidates {
		args = append(args, jstring.FromBase37(c))
	}
	rows, err := r.db.QueryContext(ctx,
		r.db.Rebind(`SELECT a.username FROM friendlist AS f
		 INNER JOIN account AS local ON local.id = f.account_id
		 INNER JOIN account AS a ON a.id = f.friend_account_id
		 WHERE f.profile = ? AND local.username = ? AND a.username IN (`+placeholders+`)`),
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("friendTargetsAmong: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, fmt.Errorf("friendTargetsAmong scan: %w", err)
		}
		found[jstring.ToBase37(u)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("friendTargetsAmong rows: %w", err)
	}
	return found, nil
}

// ignoreValuesAmong is friendTargetsAmong against ignorelist.value
// (raw username strings, no target join).
func (r *Repository) ignoreValuesAmong(ctx context.Context, owner uint64, candidates []uint64) (map[uint64]bool, error) {
	found := make(map[uint64]bool, len(candidates))
	if len(candidates) == 0 {
		return found, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(candidates)), ",")
	args := make([]any, 0, 2+len(candidates))
	args = append(args, r.profile, jstring.FromBase37(owner))
	for _, c := range candidates {
		args = append(args, jstring.FromBase37(c))
	}
	rows, err := r.db.QueryContext(ctx,
		r.db.Rebind(`SELECT i.value FROM ignorelist AS i
		 INNER JOIN account AS local ON local.id = i.account_id
		 WHERE i.profile = ? AND local.username = ? AND i.value IN (`+placeholders+`)`),
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("ignoreValuesAmong: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("ignoreValuesAmong scan: %w", err)
		}
		found[jstring.ToBase37(v)] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ignoreValuesAmong rows: %w", err)
	}
	return found, nil
}

// ResolvePrivateMessageEndpoints resolves both PM endpoints to account
// ids — the resolve step of TS FriendServer.ts:266-284
// (executeTakeFirstOrThrow on from and to). Either endpoint missing →
// errAccountMissing: the handler drops the PM silently, matching the
// TS throw-and-catch. The TS insert into private_chat is retired —
// chat is Kafka-only (documented divergence, spec
// docs/superpowers/specs/2026-07-07-chat-kafka-only-design.md); the
// caller emits a PrivateChatEvent with the resolved ids instead.
func (r *Repository) ResolvePrivateMessageEndpoints(ctx context.Context, from, to uint64) (int64, int64, error) {
	fromID, ok, err := r.accountID(ctx, from)
	if err != nil {
		return 0, 0, fmt.Errorf("ResolvePrivateMessageEndpoints: %w", err)
	}
	if !ok {
		return 0, 0, fmt.Errorf("ResolvePrivateMessageEndpoints from %d: %w", from, errAccountMissing)
	}
	toID, ok, err := r.accountID(ctx, to)
	if err != nil {
		return 0, 0, fmt.Errorf("ResolvePrivateMessageEndpoints: %w", err)
	}
	if !ok {
		return 0, 0, fmt.Errorf("ResolvePrivateMessageEndpoints to %d: %w", to, errAccountMissing)
	}
	return fromID, toID, nil
}
