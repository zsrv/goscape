package developer

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// invitationTTL is how long an invitation is good for.
const invitationTTL = 7 * 24 * time.Hour

// invitation is a link that lets one person into a team. Whoever has the link
// is who it is for: the team sends it to them by its own means, so this site
// neither mails anybody nor says who has an account.
type invitation struct {
	ID        string
	Role      role
	CreatedBy string // the name of whoever made it, "" when they have none
	CreatedAt time.Time
	ExpiresAt time.Time
}

// invitations lists the team's open invitations, the newest first.
func (s *store) invitations(ctx context.Context, t team) ([]invitation, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT i.public_id, i.role, i.created_at, i.expires_at, n.username FROM developer_invitation i`+nameJoins("i.created_by")+`
		 WHERE i.team_id = ? AND i.expires_at > ? ORDER BY i.id DESC`), t.row, s.now().UTC())
	out, err := collect(rows, err, func(r *sql.Rows) (i invitation, err error) {
		var name sql.NullString
		err = r.Scan(&i.ID, &i.Role, &i.CreatedAt, &i.ExpiresAt, &name)
		i.CreatedBy = shownName(name)
		return i, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: invitations: %w", err)
	}
	return out, nil
}

// createInvitation makes an invitation and returns the token of its link,
// which is not to be had again.
func (s *store) createInvitation(ctx context.Context, actor int64, teamID string, as role) (string, error) {
	token := rand.Text()
	err := s.change(ctx, actor, teamID, roleLead, func(tx *sql.Tx, t team) error {
		if t.Personal {
			return errPersonal
		}
		now := s.now().UTC()
		open, err := s.count(ctx, tx, "count invitations", `SELECT COUNT(*) FROM developer_invitation WHERE team_id = ? AND expires_at > ?`, t.row, now)
		if err != nil {
			return err
		}
		if t.Members+open >= s.limits.MembersPerTeam {
			return errFull(s.limits.MembersPerTeam)
		}
		id := uuid.New().String()
		if _, err := s.exec(ctx, tx, "create invitation", `INSERT INTO developer_invitation
			(public_id, team_id, token_hash, role, created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, t.row, apiaccess.Hash(token), string(as), actor, now, now.Add(invitationTTL)); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "invitation_create", teamTarget(teamID), fmt.Sprintf("invitation=%s role=%s", id, as))
	})
	return token, err
}

func (s *store) revokeInvitation(ctx context.Context, actor int64, teamID, id string) error {
	return s.change(ctx, actor, teamID, roleLead, func(tx *sql.Tx, t team) error {
		n, err := s.exec(ctx, tx, "take back invitation", `DELETE FROM developer_invitation WHERE team_id = ? AND public_id = ?`, t.row, id)
		if err != nil || n == 0 {
			// Gone already, which is what was asked for.
			return err
		}
		return s.audit(ctx, tx, actor, "invitation_revoke", teamTarget(teamID), "invitation="+id)
	})
}

// offer is what an invitation says to the person who has its link.
type offer struct {
	invitation
	TeamID, Team string
}

// openInvitation finds an invitation by its token: errInvited when there is
// none that is good. It is the one question here that somebody who is not in
// the team can ask about it.
func (s *store) openInvitation(ctx context.Context, q querier, token string) (offer, error) {
	var (
		o    offer
		name sql.NullString
	)
	err := q.QueryRowContext(ctx, s.db.Rebind(
		`SELECT i.public_id, i.role, i.created_at, i.expires_at, n.username, t.public_id, t.name
		 FROM developer_invitation i JOIN developer_team t ON t.id = i.team_id`+nameJoins("i.created_by")+`
		 WHERE i.token_hash = ? AND i.expires_at > ?`), apiaccess.Hash(token), s.now().UTC()).
		Scan(&o.ID, &o.Role, &o.CreatedAt, &o.ExpiresAt, &name, &o.TeamID, &o.Team)
	if errors.Is(err, sql.ErrNoRows) {
		return offer{}, errInvited
	}
	if err != nil {
		return offer{}, fmt.Errorf("developer: invitation: %w", err)
	}
	o.CreatedBy = shownName(name)
	return o, nil
}

// acceptInvitation takes account into the team that the token invites to, and
// returns the team's id. The invitation is used up by it.
func (s *store) acceptInvitation(ctx context.Context, account int64, token string) (string, error) {
	o, err := s.openInvitation(ctx, s.db, token)
	if err != nil {
		return "", err
	}
	return o.TeamID, s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockTeam(ctx, tx, o.TeamID); err != nil {
			return err
		}
		switch _, err := s.oneTeam(ctx, tx, account, o.TeamID); {
		case err == nil:
			return errMember
		case !errors.Is(err, errNotFound):
			return err
		}
		now := s.now().UTC()
		// Whoever deletes the row is the one it lets in.
		n, err := s.exec(ctx, tx, "use invitation", `DELETE FROM developer_invitation WHERE public_id = ? AND expires_at > ?`, o.ID, now)
		if err != nil {
			return err
		}
		if n == 0 {
			return errInvited
		}
		if err := s.addMember(ctx, tx, o.TeamID, account, o.Role, now); err != nil {
			return err
		}
		return s.audit(ctx, tx, account, "member_join", teamTarget(o.TeamID), fmt.Sprintf("invitation=%s role=%s", o.ID, o.Role))
	})
}
