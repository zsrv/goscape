package developer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"
	"uuid"

	"github.com/zsrv/goscape/pkg/gamedb"
	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// store is the developer_* tables. Everything in it is asked for by somebody
// (an account id) and answered for the teams they are in: what belongs to
// another team is errNotFound, as if it were not there.
type store struct {
	db     *gamedb.DB
	limits LimitsConfig
	now    func() time.Time
}

// refusal is an answer for whoever asked: they, or what they asked for, are
// the reason that nothing was done. Every other error is the server's.
type refusal struct {
	status int
	text   string
}

func (r *refusal) Error() string { return "developer: " + r.text }

var (
	errNotFound = &refusal{http.StatusNotFound, "There is nothing at this address, or it belongs to a team you are not in."}
	errNotLead  = &refusal{http.StatusForbidden, "Only a lead of the team can do that."}
	errPersonal = &refusal{http.StatusConflict, "Your personal team is yours alone and stays as it is. Create a team to work with others."}
	errLastLead = &refusal{http.StatusConflict, "A team needs a lead. Make somebody else one first, or delete the team."}
	errMember   = &refusal{http.StatusConflict, "You are in this team already."}
	errInvited  = &refusal{http.StatusNotFound, "This invitation has been used, taken back or has run out. Ask for a new one."}
	errAsked    = &refusal{http.StatusConflict, "The team has asked for this already. Take that request back to send another."}
	errAnswered = &refusal{http.StatusConflict, "The request has been answered or taken back meanwhile, so nothing was done."}
	errSecrets  = &refusal{http.StatusConflict, "There are two secrets already. Delete the one that is not in use to create another."}
)

var errAddresses = &refusal{http.StatusConflict, fmt.Sprintf("There are %d addresses already, which is as many as there can be. Delete one that is not in use to add another.", addressesPerClient)}

var (
	errNoHooks    = &refusal{http.StatusConflict, "Nothing is sent to webhooks here at the moment, so none can be set up."}
	errHooks      = &refusal{http.StatusConflict, fmt.Sprintf("There are %d webhooks already, which is as many as there can be. Delete one that is not in use to set up another.", webhooksPerClient)}
	errHookThere  = &refusal{http.StatusConflict, "There is a webhook for this address already. To change its events, delete it and set it up anew."}
	errHookAccess = &refusal{http.StatusConflict, "Your app has no access to the event feed in production. Ask for it on the app's page."}
	errHookPaused = &refusal{http.StatusConflict, "Your app is paused, so nothing is sent to it."}
)

func errFull(n int) error {
	return &refusal{http.StatusConflict, fmt.Sprintf("A team can have %d people, open invitations included.", n)}
}

func errTeams(n int) error {
	return &refusal{http.StatusConflict, fmt.Sprintf("You lead %d teams already, which is as many as one person can.", n)}
}

func errApps(n int) error {
	return &refusal{http.StatusConflict, fmt.Sprintf("The team has %d apps already, which is as many as one team can have.", n)}
}

// role is what somebody is in a team. A member works with its apps; a lead
// also decides who is in it and deletes things for good.
type role string

const (
	roleLead   role = "lead"
	roleMember role = "member"
)

type team struct {
	ID        string
	Name      string
	Personal  bool
	Role      role // of whoever asked
	Members   int
	Apps      int
	CreatedAt time.Time

	row int64
}

// Lead is whether whoever asked is a lead.
func (t team) Lead() bool { return t.Role == roleLead }

func (s *store) inTx(ctx context.Context, do func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("developer: begin: %w", err)
	}
	if err := do(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("developer: commit: %w", err)
	}
	return nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// exec runs a statement in tx and returns how many rows it changed.
func (s *store) exec(ctx context.Context, tx *sql.Tx, what, query string, args ...any) (int64, error) {
	res, err := tx.ExecContext(ctx, s.db.Rebind(query), args...)
	if err != nil {
		return 0, fmt.Errorf("developer: %s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("developer: %s: %w", what, err)
	}
	return n, nil
}

func (s *store) count(ctx context.Context, q querier, what, query string, args ...any) (int, error) {
	var n int
	if err := q.QueryRowContext(ctx, s.db.Rebind(query), args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("developer: %s: %w", what, err)
	}
	return n, nil
}

// audit adds a row to the portal's audit log, in the transaction of what it
// reports: neither is there without the other.
func (s *store) audit(ctx context.Context, tx *sql.Tx, actor int64, action, target, details string) error {
	_, err := s.exec(ctx, tx, "audit", `INSERT INTO portal_audit_log (actor_account_id, action, target, details, created_at)
		VALUES (?, ?, ?, ?, ?)`, actor, "developer."+action, target, details, s.now().UTC())
	return err
}

func teamTarget(id string) string { return "developer_team:" + id }
func appTarget(id string) string  { return "developer_app:" + id }

// collect reads all rows of a query with scan.
func collect[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// teamsOf lists account's teams, their own first; with id, that one alone.
func (s *store) teamsOf(ctx context.Context, q querier, account int64, id string) ([]team, error) {
	query := `SELECT t.id, t.public_id, t.name, t.personal_account_id IS NOT NULL, t.created_at, m.role,
			(SELECT COUNT(*) FROM developer_member x WHERE x.team_id = t.id),
			(SELECT COUNT(*) FROM developer_app a WHERE a.team_id = t.id)
		FROM developer_team t JOIN developer_member m ON m.team_id = t.id
		WHERE m.account_id = ?`
	args := []any{account}
	if id != "" {
		query += ` AND t.public_id = ?`
		args = append(args, id)
	}
	query += ` ORDER BY (t.personal_account_id IS NULL), LOWER(t.name), t.id`
	rows, err := q.QueryContext(ctx, s.db.Rebind(query), args...)
	teams, err := collect(rows, err, func(r *sql.Rows) (t team, err error) {
		err = r.Scan(&t.row, &t.ID, &t.Name, &t.Personal, &t.CreatedAt, &t.Role, &t.Members, &t.Apps)
		return t, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: teams: %w", err)
	}
	return teams, nil
}

func (s *store) teams(ctx context.Context, account int64) ([]team, error) {
	return s.teamsOf(ctx, s.db, account, "")
}

func (s *store) team(ctx context.Context, account int64, id string) (team, error) {
	return s.oneTeam(ctx, s.db, account, id)
}

func (s *store) oneTeam(ctx context.Context, q querier, account int64, id string) (team, error) {
	if id == "" {
		return team{}, errNotFound
	}
	teams, err := s.teamsOf(ctx, q, account, id)
	if err != nil {
		return team{}, err
	}
	if len(teams) == 0 {
		return team{}, errNotFound
	}
	return teams[0], nil
}

// change does something to a team for actor, who has to be in it and, with
// need roleLead, a lead of it. It holds the team's row throughout, so what do
// has counted or looked at is still so when it writes: two people cannot both
// take the last place, or both stop being the last lead.
func (s *store) change(ctx context.Context, actor int64, id string, need role, do func(tx *sql.Tx, t team) error) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.lockTeam(ctx, tx, id); err != nil {
			return err
		}
		t, err := s.oneTeam(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if need == roleLead && !t.Lead() {
			return errNotLead
		}
		return do(tx, t)
	})
}

func (s *store) lockTeam(ctx context.Context, tx *sql.Tx, id string) error {
	n, err := s.exec(ctx, tx, "lock team", `UPDATE developer_team SET name = name WHERE public_id = ?`, id)
	if err == nil && n == 0 {
		return errNotFound
	}
	return err
}

// ensurePersonal makes sure that account has the team everybody has for
// themselves.
func (s *store) ensurePersonal(ctx context.Context, account int64) error {
	n, err := s.count(ctx, s.db, "personal team", `SELECT COUNT(*) FROM developer_team WHERE personal_account_id = ?`, account)
	if err != nil || n > 0 {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		id, now := uuid.New().String(), s.now().UTC()
		// Two pages asked for at once both come here; one of them is first.
		n, err := s.exec(ctx, tx, "create personal team", `INSERT INTO developer_team (public_id, name, personal_account_id, created_at)
			VALUES (?, 'Personal', ?, ?) ON CONFLICT (personal_account_id) DO NOTHING`, id, account, now)
		if err != nil || n == 0 {
			return err
		}
		return s.addMember(ctx, tx, id, account, roleLead, now)
	})
}

func (s *store) addMember(ctx context.Context, tx *sql.Tx, team string, account int64, as role, now time.Time) error {
	_, err := s.exec(ctx, tx, "add member", `INSERT INTO developer_member (public_id, team_id, account_id, role, joined_at)
		VALUES (?, (SELECT id FROM developer_team WHERE public_id = ?), ?, ?, ?)`,
		uuid.New().String(), team, account, string(as), now)
	return err
}

// createTeam makes a team that account leads, and returns its id.
func (s *store) createTeam(ctx context.Context, account int64, name string) (string, error) {
	id := uuid.New().String()
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		// Holds the account's row, so that two teams are not both the last
		// one there is room for.
		if n, err := s.exec(ctx, tx, "lock account", `UPDATE portal_account SET status = status WHERE id = ?`, account); err != nil {
			return err
		} else if n == 0 {
			return errNotFound
		}
		n, err := s.count(ctx, tx, "count teams", `SELECT COUNT(*) FROM developer_member m JOIN developer_team t ON t.id = m.team_id
			WHERE m.account_id = ? AND m.role = 'lead' AND t.personal_account_id IS NULL`, account)
		if err != nil {
			return err
		}
		if n >= s.limits.TeamsPerPerson {
			return errTeams(n)
		}
		now := s.now().UTC()
		if _, err := s.exec(ctx, tx, "create team", `INSERT INTO developer_team (public_id, name, created_at) VALUES (?, ?, ?)`, id, name, now); err != nil {
			return err
		}
		if err := s.addMember(ctx, tx, id, account, roleLead, now); err != nil {
			return err
		}
		return s.audit(ctx, tx, account, "team_create", teamTarget(id), "")
	})
	return id, err
}

func (s *store) renameTeam(ctx context.Context, actor int64, id, name string) error {
	return s.change(ctx, actor, id, roleLead, func(tx *sql.Tx, t team) error {
		if t.Personal {
			return errPersonal
		}
		if _, err := s.exec(ctx, tx, "rename team", `UPDATE developer_team SET name = ? WHERE id = ?`, name, t.row); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "team_rename", teamTarget(id), "")
	})
}

// deleteTeam deletes a team with its apps and their credentials.
func (s *store) deleteTeam(ctx context.Context, actor int64, id string) error {
	return s.change(ctx, actor, id, roleLead, func(tx *sql.Tx, t team) error {
		if t.Personal {
			return errPersonal
		}
		if _, err := s.exec(ctx, tx, "delete team", `DELETE FROM developer_team WHERE id = ?`, t.row); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "team_delete", teamTarget(id), fmt.Sprintf("apps=%d", t.Apps))
	})
}

// member is somebody in a team.
type member struct {
	ID       string
	Name     string // the name they go by, "" when they have not picked one
	Role     role
	You      bool
	JoinedAt time.Time

	account int64
}

// nameJoins finds the name that the account in column goes by: the character
// its owner picked (portal_display_name). It adds the column n.username.
func nameJoins(column string) string {
	return ` LEFT JOIN portal_display_name d ON d.account_id = ` + column + `
		LEFT JOIN portal_character n ON n.id = d.character_id AND n.account_id = d.account_id `
}

// shownName is a character's name as people read it.
func shownName(username sql.NullString) string {
	if !username.Valid {
		return ""
	}
	return jstring.ToDisplayName(username.String)
}

func (s *store) membersOf(ctx context.Context, q querier, account int64, t team) ([]member, error) {
	rows, err := q.QueryContext(ctx, s.db.Rebind(
		`SELECT m.public_id, m.account_id, m.role, m.joined_at, n.username FROM developer_member m`+nameJoins("m.account_id")+`
		 WHERE m.team_id = ? ORDER BY m.id`), t.row)
	members, err := collect(rows, err, func(r *sql.Rows) (m member, err error) {
		var name sql.NullString
		err = r.Scan(&m.ID, &m.account, &m.Role, &m.JoinedAt, &name)
		m.Name, m.You = shownName(name), m.account == account
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: members: %w", err)
	}
	return members, nil
}

func (s *store) members(ctx context.Context, account int64, t team) ([]member, error) {
	return s.membersOf(ctx, s.db, account, t)
}

// stillLed is errLastLead when m is the only lead among members.
func stillLed(members []member, m member) error {
	for _, other := range members {
		if other.Role == roleLead && other.ID != m.ID {
			return nil
		}
	}
	if m.Role == roleLead {
		return errLastLead
	}
	return nil
}

func (s *store) memberByID(ctx context.Context, tx *sql.Tx, actor int64, t team, id string) (m member, all []member, err error) {
	all, err = s.membersOf(ctx, tx, actor, t)
	if err != nil {
		return member{}, nil, err
	}
	for _, m := range all {
		if m.ID == id {
			return m, all, nil
		}
	}
	return member{}, nil, errNotFound
}

// dropInvitations takes back the invitations that account made for the team:
// somebody who is no longer a lead must not have a way back in, or to let
// others in, that they made before.
func (s *store) dropInvitations(ctx context.Context, tx *sql.Tx, t team, account int64) error {
	_, err := s.exec(ctx, tx, "take back invitations", `DELETE FROM developer_invitation WHERE team_id = ? AND created_by = ?`, t.row, account)
	return err
}

func (s *store) setRole(ctx context.Context, actor int64, teamID, memberID string, to role) error {
	return s.change(ctx, actor, teamID, roleLead, func(tx *sql.Tx, t team) error {
		m, all, err := s.memberByID(ctx, tx, actor, t, memberID)
		if err != nil || m.Role == to {
			return err
		}
		if to != roleLead {
			if err := stillLed(all, m); err != nil {
				return err
			}
			if err := s.dropInvitations(ctx, tx, t, m.account); err != nil {
				return err
			}
		}
		if _, err := s.exec(ctx, tx, "set role", `UPDATE developer_member SET role = ? WHERE public_id = ?`, string(to), memberID); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "member_role", teamTarget(teamID), fmt.Sprintf("account=%d role=%s", m.account, to))
	})
}

// removeMember takes somebody out of a team. Anybody can leave; taking out
// somebody else is a lead's.
func (s *store) removeMember(ctx context.Context, actor int64, teamID, memberID string) (left bool, err error) {
	err = s.change(ctx, actor, teamID, roleMember, func(tx *sql.Tx, t team) error {
		if t.Personal {
			return errPersonal
		}
		m, all, err := s.memberByID(ctx, tx, actor, t, memberID)
		if err != nil {
			return err
		}
		left = m.You
		if !left && !t.Lead() {
			return errNotLead
		}
		if err := stillLed(all, m); err != nil {
			return err
		}
		if err := s.dropInvitations(ctx, tx, t, m.account); err != nil {
			return err
		}
		if _, err := s.exec(ctx, tx, "remove member", `DELETE FROM developer_member WHERE public_id = ?`, memberID); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "member_remove", teamTarget(teamID), fmt.Sprintf("account=%d", m.account))
	})
	return left, err
}

// asRefusal is err as an answer for whoever asked, nil when it is not one.
func asRefusal(err error) *refusal {
	r, _ := errors.AsType[*refusal](err)
	return r
}
