package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/charname"
	"github.com/zsrv/goscape/pkg/moderation"
	"github.com/zsrv/goscape/pkg/staffpb"
)

// staffHandler is StaffService: what staff do about players, accounts and
// worlds from outside the game. proto/staff/staff.proto says what each call is
// for and what its key must never be able to do. Three things here hold that:
//
//   - every call that changes something goes through begin, which refuses one
//     that does not say who it is by;
//   - every one about a character or an account gets it from character or
//     account, which refuse what belongs to an administrator or to staff;
//   - what was done is on record with who did it and why (record,
//     moderation.Apply).
//
// The work itself is the portal's own, so that an account is disabled, or a
// character renamed, in one way.
type staffHandler struct {
	staffpb.UnimplementedStaffServiceServer
	p *portal
}

// withStaff has the server answer StaffService, by means of the portal.
func withStaff(p *portal) grpcOption {
	return func(h *grpcHandler) { h.staff = &staffHandler{p: p} }
}

const (
	maxStaffName  = 64
	maxReason     = 500
	staffHistory  = 50 // lines of the audit log
	minStaffQuery = 2
	staffFound    = 50 // characters that a search returns at most
)

// begin checks who does it. It is the first thing that every call does that
// changes something.
func (h *staffHandler) begin(ctx context.Context, by *staffpb.By) (*staffpb.By, error) {
	by = &staffpb.By{Name: strings.TrimSpace(by.GetName()), AccountId: by.GetAccountId(), Reason: strings.TrimSpace(by.GetReason())}
	switch n := utf8.RuneCountInString(by.Name); {
	case n == 0:
		return nil, status.Error(codes.InvalidArgument, "by.name is missing: who does it?")
	case n > maxStaffName:
		return nil, status.Errorf(codes.InvalidArgument, "by.name must be at most %d characters", maxStaffName)
	}
	// Both end up in one line of the audit log, name=value.
	if strings.ContainsFunc(by.Name, func(r rune) bool { return r == '=' || !unicode.IsPrint(r) }) {
		return nil, status.Error(codes.InvalidArgument, "by.name must be printable and without =")
	}
	if utf8.RuneCountInString(by.Reason) > maxReason {
		return nil, status.Errorf(codes.InvalidArgument, "the reason must be at most %d characters", maxReason)
	}
	if strings.ContainsFunc(by.Reason, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return nil, status.Error(codes.InvalidArgument, "the reason must be on one line")
	}
	if by.AccountId != 0 {
		acct, err := h.p.store.AccountByID(ctx, by.AccountId)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, h.internal("staff member", err)
		}
		if err != nil || acct.Status != StatusActive {
			return nil, status.Error(codes.PermissionDenied, "your own account is disabled or deleted")
		}
	}
	return by, nil
}

// internal is the answer to what is nobody's fault but the server's.
func (h *staffHandler) internal(what string, err error) error {
	h.p.log.Error("staff service", slog.String("what", what), slog.Any("err", err))
	return status.Error(codes.Internal, "something went wrong on the server")
}

// record puts what was done into the audit log.
func (h *staffHandler) record(ctx context.Context, by *staffpb.By, action, target, details string) {
	d := "by the staff portal, staff=" + by.Name
	if details != "" {
		d += " " + details
	}
	if err := h.p.store.AppendAudit(ctx, by.AccountId, action, target, moderation.WithReason(d, by.Reason)); err != nil {
		h.p.log.Error("audit failed", slog.String("action", action), slog.String("target", target), slog.String("staff", by.Name), slog.Any("err", err))
	}
}

var (
	errStaffReach     = status.Error(codes.PermissionDenied, "that is an administrator's or a staff member's: use the account portal's admin pages")
	errNoAccount      = status.Error(codes.NotFound, "there is no such account")
	errNoCharacter    = status.Error(codes.NotFound, "there is no such character")
	errNoWorlds       = status.Error(codes.FailedPrecondition, "this server cannot reach its worlds (account.friends_server_addresses is not set)")
	errNoMail         = status.Error(codes.FailedPrecondition, "this server sends no mail (account.smtp.host is not set)")
	errTooMuchMail    = status.Error(codes.ResourceExhausted, "enough mail was sent to that address for now: try again in an hour")
	errRelaysFailed   = status.Error(codes.Unavailable, "the friends service, which passes it on to the worlds, does not answer")
	errDeletedAlready = status.Error(codes.FailedPrecondition, "its account was deleted")
)

// tell tells an owner by mail what staff did.
func (h *staffHandler) tell(acct *PortalAccount) func(what string) {
	return func(what string) { h.p.tellByStaff(acct, what) }
}

// account is an account that is about to be changed.
func (h *staffHandler) account(ctx context.Context, id int64) (*PortalAccount, error) {
	acct, err := h.p.store.AccountByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errNoAccount
	}
	if err != nil {
		return nil, h.internal("account", err)
	}
	protected, err := h.p.store.Protected(ctx, id)
	if err != nil {
		return nil, h.internal("account", err)
	}
	if protected {
		return nil, errStaffReach
	}
	return acct, nil
}

// character is a character that something is about to be done to.
func (h *staffHandler) character(ctx context.Context, gameID int64) (staffCharacter, error) {
	c, err := h.p.store.StaffCharacter(ctx, gameID)
	if errors.Is(err, ErrNotFound) {
		return c, errNoCharacter
	}
	if err != nil {
		return c, h.internal("character", err)
	}
	if c.Deleted.Valid {
		return c, errDeletedAlready
	}
	protected := c.StaffLevel > 0
	if !protected && c.AccountID != 0 {
		if protected, err = h.p.store.Protected(ctx, c.AccountID); err != nil {
			return c, h.internal("character", err)
		}
	}
	if protected {
		return c, errStaffReach
	}
	return c, nil
}

func stampOf(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

func characterPB(c staffCharacter, now time.Time) *staffpb.Character {
	out := &staffpb.Character{
		Id: c.GameID, Name: c.Name, PublicId: c.PublicID, StaffLevel: int32(c.StaffLevel), Members: c.Members == 1,
		Online: presencePB(c.Online), AccountId: c.AccountID,
	}
	if c.Banned.Valid && c.Banned.Time.After(now) {
		out.BannedUntil = stampOf(c.Banned.Time)
	}
	if c.Muted.Valid && c.Muted.Time.After(now) {
		out.MutedUntil = stampOf(c.Muted.Time)
	}
	if c.Deleted.Valid {
		out.DeletedAt = stampOf(c.Deleted.Time)
	}
	return out
}

func presencePB(logins []gameLogin) []*staffpb.Presence {
	var out []*staffpb.Presence
	for _, l := range logins {
		out = append(out, &staffpb.Presence{WorldId: l.World, Profile: l.Profile})
	}
	return out
}

func auditPB(e AuditEntry) *staffpb.AuditEntry {
	return &staffpb.AuditEntry{At: stampOf(e.CreatedAt), Action: e.Action, Target: e.Target, Details: e.Details, ActorAccountId: e.Actor.Int64}
}

// history is what the audit log has about accounts and characters. An entry
// about a character is given its new name when it is renamed.
func (h *staffHandler) history(ctx context.Context, targets ...string) ([]*staffpb.AuditEntry, error) {
	entries, err := h.p.store.RecentAudit(ctx, staffHistory, targets...)
	if err != nil {
		return nil, h.internal("history", err)
	}
	var out []*staffpb.AuditEntry
	for _, e := range entries {
		out = append(out, auditPB(e))
	}
	return out, nil
}

// staffQuery is what somebody typed to find something with.
func staffQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(q); n < minStaffQuery || n > 200 {
		return "", status.Errorf(codes.InvalidArgument, "type at least %d characters to search for", minStaffQuery)
	}
	return q, nil
}

func (h *staffHandler) SearchCharacters(ctx context.Context, req *staffpb.SearchCharactersRequest) (*staffpb.SearchCharactersResponse, error) {
	q, err := staffQuery(req.Query)
	if err != nil {
		return nil, err
	}
	// As names are stored: "Big Bob" is big_bob.
	q = strings.ReplaceAll(strings.ToLower(q), " ", "_")
	found, err := h.p.store.FindCharacters(ctx, q, staffFound+1)
	if err != nil {
		return nil, h.internal("search", err)
	}
	resp := &staffpb.SearchCharactersResponse{More: len(found) > staffFound}
	now := h.p.now()
	for _, c := range found[:min(len(found), staffFound)] {
		resp.Characters = append(resp.Characters, characterPB(c, now))
	}
	return resp, nil
}

func (h *staffHandler) GetCharacter(ctx context.Context, req *staffpb.GetCharacterRequest) (*staffpb.GetCharacterResponse, error) {
	id := req.GetId()
	if name := req.GetName(); name != "" {
		var err error
		id, _, err = charname.Find(ctx, h.p.store.db, strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "_"), h.p.now())
		if errors.Is(err, charname.ErrNotFound) {
			return nil, errNoCharacter
		}
		if err != nil {
			return nil, h.internal("character", err)
		}
	}
	c, err := h.p.store.StaffCharacter(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, errNoCharacter
	}
	if err != nil {
		return nil, h.internal("character", err)
	}
	resp := &staffpb.GetCharacterResponse{Character: characterPB(c, h.p.now())}
	former, err := h.p.store.FormerNames(ctx, id)
	if err != nil {
		return nil, h.internal("character", err)
	}
	for _, f := range former {
		n := &staffpb.FormerName{Name: f.Name, GivenUpAt: stampOf(f.GivenUpAt)}
		if f.HeldUntil.Valid {
			n.HeldUntil = stampOf(f.HeldUntil.Time)
		}
		resp.FormerNames = append(resp.FormerNames, n)
	}
	resp.History, err = h.history(ctx, characterTarget(c.Name))
	return resp, err
}

// nextPage cuts a list that was asked for with one more than fits, and says
// where the next page begins.
func nextPage(page []staffCharacter) ([]staffCharacter, string) {
	if len(page) <= staffPage {
		return page, ""
	}
	return page[:staffPage], page[staffPage-1].Name
}

func restrictionKind(r staffpb.Restriction) (moderation.Kind, error) {
	switch r {
	case staffpb.Restriction_RESTRICTION_BAN:
		return moderation.Ban, nil
	case staffpb.Restriction_RESTRICTION_MUTE:
		return moderation.Mute, nil
	}
	return 0, status.Error(codes.InvalidArgument, "kind must be a ban or a mute")
}

func (h *staffHandler) ListRestricted(ctx context.Context, req *staffpb.ListRestrictedRequest) (*staffpb.ListRestrictedResponse, error) {
	kind, err := restrictionKind(req.Kind)
	if err != nil {
		return nil, err
	}
	now := h.p.now()
	page, err := h.p.store.RestrictedCharacters(ctx, kind == moderation.Mute, now, req.PageToken)
	if err != nil {
		return nil, h.internal("restricted", err)
	}
	resp := &staffpb.ListRestrictedResponse{}
	page, resp.NextPageToken = nextPage(page)
	var targets []string
	for _, c := range page {
		targets = append(targets, characterTarget(c.Name))
	}
	given, err := h.p.store.LatestAudit(ctx, moderation.Order{Kind: kind, Until: now.Add(time.Hour)}.Action(now), targets)
	if err != nil {
		return nil, h.internal("restricted", err)
	}
	for _, c := range page {
		e := &staffpb.ListRestrictedResponse_Entry{Character: characterPB(c, now)}
		if g, ok := given[characterTarget(c.Name)]; ok {
			e.Given = auditPB(g)
		}
		resp.Characters = append(resp.Characters, e)
	}
	return resp, nil
}

func (h *staffHandler) ListOnline(ctx context.Context, req *staffpb.ListOnlineRequest) (*staffpb.ListOnlineResponse, error) {
	page, total, err := h.p.store.OnlineCharacters(ctx, req.PageToken)
	if err != nil {
		return nil, h.internal("online", err)
	}
	resp := &staffpb.ListOnlineResponse{Total: int32(total)}
	page, resp.NextPageToken = nextPage(page)
	now := h.p.now()
	for _, c := range page {
		resp.Characters = append(resp.Characters, characterPB(c, now))
	}
	return resp, nil
}

func (h *staffHandler) RestrictCharacter(ctx context.Context, req *staffpb.RestrictCharacterRequest) (*staffpb.RestrictCharacterResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	kind, err := restrictionKind(req.Kind)
	if err != nil {
		return nil, err
	}
	now := h.p.now()
	until := now.UTC()
	if req.Until != nil {
		if err := req.Until.CheckValid(); err != nil || !req.Until.AsTime().After(now) {
			return nil, status.Error(codes.InvalidArgument, "until must be in the future")
		}
		until = req.Until.AsTime()
	}
	c, err := h.character(ctx, req.CharacterId)
	if err != nil {
		return nil, err
	}
	switch had := map[moderation.Kind]bool{
		moderation.Ban: c.Banned.Valid && c.Banned.Time.After(now), moderation.Mute: c.Muted.Valid && c.Muted.Time.After(now),
	}[kind]; {
	case req.Until == nil && !had && kind == moderation.Ban:
		return nil, status.Error(codes.FailedPrecondition, "it is not banned")
	case req.Until == nil && !had:
		return nil, status.Error(codes.FailedPrecondition, "it is not muted")
	}
	found, err := moderation.Apply(ctx, h.p.store.db, h.p.log, moderation.Order{
		Kind: kind, Character: c.Name, Until: until, Staff: by.Name, By: by.AccountId, Reason: by.Reason,
	})
	if err != nil {
		return nil, h.internal("restrict", err)
	}
	if !found { // renamed at this very moment
		return nil, status.Error(codes.Aborted, "it was changed at the same time: try again")
	}

	// It is on record now. What follows is so that a character that is in the
	// game notices, and a world that cannot be told does not undo the ban.
	resp := &staffpb.RestrictCharacterResponse{Told: presencePB(h.p.games.restrict(ctx, c, kind))}
	if c, err = h.p.store.StaffCharacter(ctx, req.CharacterId); err != nil {
		return nil, h.internal("restrict", err)
	}
	resp.Character = characterPB(c, now)
	return resp, nil
}

func (h *staffHandler) KickCharacter(ctx context.Context, req *staffpb.KickCharacterRequest) (*staffpb.KickCharacterResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	c, err := h.character(ctx, req.CharacterId)
	if err != nil {
		return nil, err
	}
	if !h.p.games.reachesWorlds() {
		return nil, errNoWorlds
	}
	if len(c.Online) == 0 {
		return nil, status.Error(codes.FailedPrecondition, "it is not in the game")
	}
	told, err := h.p.games.tell(ctx, c.Online, relayKick)
	if err != nil {
		h.p.log.Warn("kick not passed on to every world", slog.String("character", c.Name), slog.Any("err", err))
	}
	if len(told) == 0 && err != nil {
		return nil, errRelaysFailed
	}
	if len(told) == 0 {
		return nil, status.Error(codes.FailedPrecondition, "the world it is on is not connected")
	}
	h.record(ctx, by, "character.kick", characterTarget(c.Name), "")
	return &staffpb.KickCharacterResponse{Told: presencePB(told)}, nil
}

func (h *staffHandler) RenameCharacter(ctx context.Context, req *staffpb.RenameCharacterRequest) (*staffpb.RenameCharacterResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	c, err := h.character(ctx, req.CharacterId)
	if err != nil {
		return nil, err
	}
	if c.AccountID == 0 {
		return nil, status.Error(codes.FailedPrecondition, "it belongs to no account")
	}
	acct, err := h.account(ctx, c.AccountID)
	if err != nil {
		return nil, err
	}
	chars, err := h.p.store.CharactersByAccount(ctx, c.AccountID)
	if err != nil {
		return nil, h.internal("rename", err)
	}
	i := slices.IndexFunc(chars, func(ch Character) bool { return ch.GameAccountID == c.GameID })
	if i < 0 {
		return nil, errNoCharacter
	}
	old, details, err := h.p.renameByAdmin(ctx, acct, chars[i].ID, req.Name, req.BlockOldName, h.tell(acct))
	if why, ok := errors.AsType[errNotDone](err); ok {
		return nil, status.Error(codes.FailedPrecondition, string(why))
	}
	if err != nil {
		return nil, h.internal("rename", err)
	}
	h.record(ctx, by, "character.rename", accountTarget(acct.ID), details)
	return &staffpb.RenameCharacterResponse{OldName: old}, nil
}

func (h *staffHandler) accountPB(ctx context.Context, a *PortalAccount) (*staffpb.Account, error) {
	protected, err := h.p.store.Protected(ctx, a.ID)
	if err != nil {
		return nil, h.internal("account", err)
	}
	return &staffpb.Account{Id: a.ID, Email: a.Email, EmailVerified: a.EmailVerified, Status: a.Status, CreatedAt: stampOf(a.CreatedAt), Protected: protected}, nil
}

func (h *staffHandler) SearchAccounts(ctx context.Context, req *staffpb.SearchAccountsRequest) (*staffpb.SearchAccountsResponse, error) {
	q, err := staffQuery(req.Query)
	if err != nil {
		return nil, err
	}
	found, err := h.p.store.SearchAccounts(ctx, q)
	if err != nil {
		return nil, h.internal("search", err)
	}
	resp := &staffpb.SearchAccountsResponse{}
	for i := range found {
		a, err := h.accountPB(ctx, &found[i])
		if err != nil {
			return nil, err
		}
		resp.Accounts = append(resp.Accounts, a)
	}
	return resp, nil
}

func (h *staffHandler) GetAccount(ctx context.Context, req *staffpb.GetAccountRequest) (*staffpb.GetAccountResponse, error) {
	acct, err := h.p.store.AccountByID(ctx, req.Id)
	if errors.Is(err, ErrNotFound) {
		return nil, errNoAccount
	}
	if err != nil {
		return nil, h.internal("account", err)
	}
	resp := &staffpb.GetAccountResponse{}
	if resp.Account, err = h.accountPB(ctx, acct); err != nil {
		return nil, err
	}
	step, err := h.p.store.SecondStep(ctx, acct.ID)
	if err != nil {
		return nil, h.internal("account", err)
	}
	resp.TwoFactor = map[secondStep]staffpb.TwoFactor{
		stepNone: staffpb.TwoFactor_TWO_FACTOR_OFF, stepMail: staffpb.TwoFactor_TWO_FACTOR_MAIL, stepApp: staffpb.TwoFactor_TWO_FACTOR_APP,
	}[step]
	if resp.Groups, err = h.p.store.GroupsByAccount(ctx, acct.ID); err != nil {
		return nil, h.internal("account", err)
	}
	ids, err := h.p.store.IdentitiesByAccount(ctx, acct.ID)
	if err != nil {
		return nil, h.internal("account", err)
	}
	for _, id := range ids {
		resp.Identities = append(resp.Identities, &staffpb.Identity{Provider: id.Provider, UserId: id.ProviderUserID, Username: id.ProviderUsername, Revoked: id.RevokedAt.Valid})
	}
	chars, err := h.p.store.staffCharacters(ctx, `WHERE pc.account_id = ? ORDER BY pc.id`, acct.ID)
	if err != nil {
		return nil, h.internal("account", err)
	}
	targets := []string{accountTarget(acct.ID)}
	now := h.p.now()
	for _, c := range chars {
		resp.Characters = append(resp.Characters, characterPB(c, now))
		targets = append(targets, characterTarget(c.Name))
	}
	due, err := h.p.store.DeletionDue(ctx, acct.ID)
	if err != nil {
		return nil, h.internal("account", err)
	}
	if !due.IsZero() {
		resp.DeletionDue = stampOf(due)
	}
	resp.History, err = h.history(ctx, targets...)
	return resp, err
}

func (h *staffHandler) SetAccountStatus(ctx context.Context, req *staffpb.SetAccountStatusRequest) (*emptypb.Empty, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	if req.Status != StatusActive && req.Status != StatusDisabled {
		return nil, status.Errorf(codes.InvalidArgument, "status must be %s or %s", StatusActive, StatusDisabled)
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	if acct.Status == req.Status {
		return nil, status.Errorf(codes.FailedPrecondition, "it is %s already", acct.Status)
	}
	if err := setStatus(ctx, h.p.store, h.p.games, h.p.log, acct.ID, req.Status); err != nil {
		return nil, h.internal("status", err)
	}
	h.record(ctx, by, "account.status", accountTarget(acct.ID), "status="+req.Status)
	return &emptypb.Empty{}, nil
}

func (h *staffHandler) ResetTwoFactor(ctx context.Context, req *staffpb.ResetTwoFactorRequest) (*emptypb.Empty, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	step, err := h.p.store.SecondStep(ctx, acct.ID)
	if err != nil {
		return nil, h.internal("two-factor", err)
	}
	if step == stepNone {
		return nil, status.Error(codes.FailedPrecondition, "it has no two-factor login")
	}
	if err := h.p.resetTwoFactor(ctx, acct, h.tell(acct)); err != nil {
		return nil, h.internal("two-factor", err)
	}
	h.record(ctx, by, "account.2fa_reset", accountTarget(acct.ID), "")
	return &emptypb.Empty{}, nil
}

// sendsMail checks that mail can be sent, and that the owner has not had
// enough of it already.
func (h *staffHandler) sendsMail(acct *PortalAccount) error {
	if h.p.cfg.SMTP.Host == "" {
		return errNoMail
	}
	if !h.p.rl.Allow(fmt.Sprintf("staff-mail:%d", acct.ID), mailLimit, mailWindow) {
		return errTooMuchMail
	}
	return nil
}

func (h *staffHandler) SendPasswordReset(ctx context.Context, req *staffpb.SendPasswordResetRequest) (*emptypb.Empty, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	if err := h.sendsMail(acct); err != nil {
		return nil, err
	}
	if err := h.p.sendResetEmail(ctx, acct); err != nil {
		return nil, h.internal("password reset", err)
	}
	h.record(ctx, by, "account.reset_password", accountTarget(acct.ID), "reset link mailed")
	return &emptypb.Empty{}, nil
}

func (h *staffHandler) SendVerification(ctx context.Context, req *staffpb.SendVerificationRequest) (*emptypb.Empty, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	if acct.EmailVerified {
		return nil, status.Error(codes.FailedPrecondition, "the address is confirmed already")
	}
	if err := h.sendsMail(acct); err != nil {
		return nil, err
	}
	if err := h.p.sendVerificationEmail(ctx, acct); err != nil {
		return nil, h.internal("verification", err)
	}
	h.record(ctx, by, "account.resend_verification", accountTarget(acct.ID), "")
	return &emptypb.Empty{}, nil
}

func (h *staffHandler) RequestAccountDeletion(ctx context.Context, req *staffpb.RequestAccountDeletionRequest) (*staffpb.RequestAccountDeletionResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	if h.p.cfg.Deletion.Wait == 0 {
		return nil, status.Error(codes.FailedPrecondition, "accounts cannot be deleted on this server (account.deletion.wait is 0)")
	}
	if due, err := h.p.store.DeletionDue(ctx, acct.ID); err != nil {
		return nil, h.internal("deletion", err)
	} else if !due.IsZero() {
		return nil, status.Errorf(codes.FailedPrecondition, "it is deleted on %s already", deletionDate(due))
	}
	due, err := h.p.scheduleDeletion(ctx, acct)
	if err != nil {
		return nil, h.internal("deletion", err)
	}
	h.record(ctx, by, "account.delete_request", accountTarget(acct.ID), "")
	return &staffpb.RequestAccountDeletionResponse{Due: stampOf(due)}, nil
}

func (h *staffHandler) CancelAccountDeletion(ctx context.Context, req *staffpb.CancelAccountDeletionRequest) (*emptypb.Empty, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	acct, err := h.account(ctx, req.AccountId)
	if err != nil {
		return nil, err
	}
	stopped, err := h.p.store.CancelDeletion(ctx, acct.ID)
	if err != nil {
		return nil, h.internal("deletion", err)
	}
	if !stopped {
		return nil, status.Error(codes.FailedPrecondition, "nobody has asked for it to be deleted")
	}
	h.record(ctx, by, "account.delete_cancel", accountTarget(acct.ID), "")
	return &emptypb.Empty{}, nil
}

func worldTarget(k worldKey) string { return fmt.Sprintf("world:%s/%d", k.Profile, k.World) }

// connected is the worlds that can be told things. A friends service that does
// not answer is an error only when none does.
func (h *staffHandler) connected(ctx context.Context) ([]connectedWorld, error) {
	if !h.p.games.reachesWorlds() {
		return nil, errNoWorlds
	}
	worlds, err := h.p.games.worlds(ctx)
	if err != nil {
		h.p.log.Warn("a friends service did not list its worlds", slog.Any("err", err))
		if len(worlds) == 0 {
			return nil, errRelaysFailed
		}
	}
	return worlds, nil
}

func (h *staffHandler) ListWorlds(ctx context.Context, _ *staffpb.ListWorldsRequest) (*staffpb.ListWorldsResponse, error) {
	connected, err := h.connected(ctx)
	if err != nil {
		return nil, err
	}
	players, err := h.p.store.PlayersByWorld(ctx)
	if err != nil {
		return nil, h.internal("worlds", err)
	}
	resp := &staffpb.ListWorldsResponse{}
	for _, w := range connected {
		resp.Worlds = append(resp.Worlds, &staffpb.World{WorldId: w.World, Profile: w.Profile, Connected: true, Players: int32(players[w.worldKey])})
		delete(players, w.worldKey)
	}
	for k, n := range players {
		resp.Worlds = append(resp.Worlds, &staffpb.World{WorldId: k.World, Profile: k.Profile, Players: int32(n)})
	}
	slices.SortFunc(resp.Worlds, func(a, b *staffpb.World) int {
		return worldKey{a.Profile, a.WorldId}.compare(worldKey{b.Profile, b.WorldId})
	})
	return resp, nil
}

// theWorlds finds the worlds that a call names among those that are
// connected. None named is all of them, where that is allowed.
func (h *staffHandler) theWorlds(ctx context.Context, named []*staffpb.WorldId) ([]connectedWorld, error) {
	all, err := h.connected(ctx)
	if err != nil {
		return nil, err
	}
	if len(named) == 0 {
		if len(all) == 0 {
			return nil, status.Error(codes.FailedPrecondition, "no world is connected")
		}
		return all, nil
	}
	var out []connectedWorld
	for _, n := range named {
		k := worldKey{n.GetProfile(), n.GetWorldId()}
		i := slices.IndexFunc(all, func(w connectedWorld) bool { return w.worldKey == k })
		if i < 0 {
			return nil, status.Errorf(codes.FailedPrecondition, "world %d of profile %q is not connected", k.World, k.Profile)
		}
		if !slices.ContainsFunc(out, func(w connectedWorld) bool { return w.worldKey == k }) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// eachWorld does something to each world and records it for those it reached.
func (h *staffHandler) eachWorld(ctx context.Context, by *staffpb.By, worlds []connectedWorld, action, details string, do func(connectedWorld) error) ([]*staffpb.WorldId, error) {
	var told []*staffpb.WorldId
	for _, w := range worlds {
		if err := do(w); err != nil {
			h.p.log.Warn("not passed on to a world", slog.String("action", action), slog.Int("world", int(w.World)), slog.String("profile", w.Profile), slog.Any("err", err))
			continue
		}
		h.record(ctx, by, action, worldTarget(w.worldKey), details)
		told = append(told, &staffpb.WorldId{WorldId: w.World, Profile: w.Profile})
	}
	if len(told) == 0 {
		return nil, errRelaysFailed
	}
	return told, nil
}

const (
	maxBroadcast = 200
	maxShutdown  = 3600
)

func (h *staffHandler) Broadcast(ctx context.Context, req *staffpb.BroadcastRequest) (*staffpb.BroadcastResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	msg := strings.TrimSpace(req.Message)
	if msg == "" || len(msg) > maxBroadcast || strings.ContainsFunc(msg, func(r rune) bool { return r < ' ' || r > '~' }) {
		return nil, status.Errorf(codes.InvalidArgument, "a message has 1 to %d characters of plain English text, on one line: the game can show no others", maxBroadcast)
	}
	worlds, err := h.theWorlds(ctx, req.Worlds)
	if err != nil {
		return nil, err
	}
	told, err := h.eachWorld(ctx, by, worlds, "world.broadcast", fmt.Sprintf("message=%q", msg), func(w connectedWorld) error { return w.broadcast(ctx, msg) })
	return &staffpb.BroadcastResponse{Told: told}, err
}

func (h *staffHandler) ScheduleShutdown(ctx context.Context, req *staffpb.ScheduleShutdownRequest) (*staffpb.ScheduleShutdownResponse, error) {
	by, err := h.begin(ctx, req.By)
	if err != nil {
		return nil, err
	}
	if req.Seconds < 0 || req.Seconds > maxShutdown {
		return nil, status.Errorf(codes.InvalidArgument, "seconds must be 0 to %d", maxShutdown)
	}
	if len(req.Worlds) == 0 {
		return nil, status.Error(codes.InvalidArgument, "name the worlds that should stop")
	}
	worlds, err := h.theWorlds(ctx, req.Worlds)
	if err != nil {
		return nil, err
	}
	told, err := h.eachWorld(ctx, by, worlds, "world.shutdown", fmt.Sprintf("seconds=%d", req.Seconds), func(w connectedWorld) error { return w.shutdown(ctx, time.Duration(req.Seconds)*time.Second) })
	return &staffpb.ScheduleShutdownResponse{Told: told}, err
}
