package developer

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"
)

// environment is where an app's credentials are good: against made-up data,
// or against the game's.
type environment string

const (
	envTest       environment = "test"
	envProduction environment = "production"
)

var environments = []environment{envTest, envProduction}

// Title is the environment as a heading.
func (e environment) Title() string {
	if e == envProduction {
		return "Production"
	}
	return "Test"
}

// app is a piece of software that a team has registered.
type app struct {
	ID          string
	Name        string
	Description string
	Homepage    string
	CreatedBy   string // "" when whoever it was has no name, or is gone
	CreatedAt   time.Time
	TeamID      string
	Secrets     int

	row int64
}

// client is an app in one environment.
type client struct {
	ID          string // what the app will call itself to the APIs there
	Environment environment
	Secrets     []secret
}

// Full is whether the client has as many secrets as it can.
func (c client) Full() bool { return len(c.Secrets) >= secretsPerClient }

// secret is a credential as it can be shown after it was made: not itself.
type secret struct {
	ID        string
	Hint      string // its last characters
	CreatedBy string
	CreatedAt time.Time
}

const (
	// secretsPerClient is as many as it takes to change a secret without
	// stopping the software that uses it. The database holds to it too
	// (developer_secret.slot).
	secretsPerClient = 2
	hintLength       = 4
)

// newSecret makes a secret. What it starts with says what it is to a person
// who finds it, and to programs that look for secrets where none should be.
func newSecret(env environment) string { return "goscape_" + string(env) + "_" + rand.Text() }

func newClientID(env environment) string {
	return "goscape-" + string(env) + "-" + strings.ToLower(rand.Text())
}

// appsWhere lists the apps, of the teams account is in, for which where holds.
func (s *store) appsWhere(ctx context.Context, q querier, account int64, where string, args ...any) ([]app, error) {
	rows, err := q.QueryContext(ctx, s.db.Rebind(
		`SELECT a.id, a.public_id, a.name, a.description, a.homepage, a.created_at, t.public_id, n.username,
			(SELECT COUNT(*) FROM developer_secret s JOIN developer_client c ON c.client_id = s.client_id WHERE c.app_id = a.id)
		 FROM developer_app a JOIN developer_team t ON t.id = a.team_id
		 JOIN developer_member m ON m.team_id = t.id AND m.account_id = ?`+nameJoins("a.created_by")+`
		 WHERE `+where+` ORDER BY LOWER(a.name), a.id`), append([]any{account}, args...)...)
	apps, err := collect(rows, err, func(r *sql.Rows) (a app, err error) {
		var name sql.NullString
		err = r.Scan(&a.row, &a.ID, &a.Name, &a.Description, &a.Homepage, &a.CreatedAt, &a.TeamID, &name, &a.Secrets)
		a.CreatedBy = shownName(name)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: apps: %w", err)
	}
	return apps, nil
}

// apps lists the apps of all of account's teams.
func (s *store) apps(ctx context.Context, account int64) ([]app, error) {
	return s.appsWhere(ctx, s.db, account, `1 = 1`)
}

func (s *store) app(ctx context.Context, account int64, id string) (app, error) {
	return s.oneApp(ctx, s.db, account, id)
}

func (s *store) oneApp(ctx context.Context, q querier, account int64, id string) (app, error) {
	apps, err := s.appsWhere(ctx, q, account, `a.public_id = ?`, id)
	if err != nil {
		return app{}, err
	}
	if len(apps) == 0 {
		return app{}, errNotFound
	}
	return apps[0], nil
}

// clients returns the app's clients, one for each environment in the order of
// environments, with their secrets.
func (s *store) clients(ctx context.Context, a app) ([]client, error) {
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(
		`SELECT client_id, environment FROM developer_client WHERE app_id = ?`), a.row)
	clients, err := collect(rows, err, func(r *sql.Rows) (c client, err error) {
		err = r.Scan(&c.ID, &c.Environment)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: clients: %w", err)
	}
	slices.SortFunc(clients, func(a, b client) int {
		return slices.Index(environments, a.Environment) - slices.Index(environments, b.Environment)
	})
	for i := range clients {
		rows, err := s.db.QueryContext(ctx, s.db.Rebind(
			`SELECT s.public_id, s.hint, s.created_at, n.username FROM developer_secret s`+nameJoins("s.created_by")+`
			 WHERE s.client_id = ? ORDER BY s.id`), clients[i].ID)
		clients[i].Secrets, err = collect(rows, err, func(r *sql.Rows) (x secret, err error) {
			var name sql.NullString
			err = r.Scan(&x.ID, &x.Hint, &x.CreatedAt, &name)
			x.CreatedBy = shownName(name)
			return x, err
		})
		if err != nil {
			return nil, fmt.Errorf("developer: secrets: %w", err)
		}
	}
	return clients, nil
}

// createApp registers an app for a team and returns its id. It has its
// clients from the start, and no secret.
func (s *store) createApp(ctx context.Context, actor int64, teamID string, about appForm) (string, error) {
	id := uuid.New().String()
	err := s.change(ctx, actor, teamID, roleMember, func(tx *sql.Tx, t team) error {
		if t.Apps >= s.limits.AppsPerTeam {
			return errApps(t.Apps)
		}
		if _, err := s.exec(ctx, tx, "create app", `INSERT INTO developer_app (public_id, team_id, name, description, homepage, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, t.row, about.Name, about.Description, about.Homepage, actor, s.now().UTC()); err != nil {
			return err
		}
		for _, env := range environments {
			if _, err := s.exec(ctx, tx, "create client", `INSERT INTO developer_client (client_id, app_id, environment)
				VALUES (?, (SELECT id FROM developer_app WHERE public_id = ?), ?)`, newClientID(env), id, string(env)); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, actor, "app_create", appTarget(id), "team="+teamID)
	})
	return id, err
}

// changeApp is change for the team that the app belongs to.
func (s *store) changeApp(ctx context.Context, actor int64, id string, need role, do func(tx *sql.Tx, a app) error) error {
	a, err := s.app(ctx, actor, id)
	if err != nil {
		return err
	}
	return s.change(ctx, actor, a.TeamID, need, func(tx *sql.Tx, _ team) error {
		// Again, now that nobody else can change it.
		a, err := s.oneApp(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		return do(tx, a)
	})
}

func (s *store) updateApp(ctx context.Context, actor int64, id string, about appForm) error {
	return s.changeApp(ctx, actor, id, roleMember, func(tx *sql.Tx, a app) error {
		if _, err := s.exec(ctx, tx, "update app", `UPDATE developer_app SET name = ?, description = ?, homepage = ? WHERE id = ?`,
			about.Name, about.Description, about.Homepage, a.row); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "app_update", appTarget(id), "")
	})
}

// deleteApp deletes an app and its credentials.
func (s *store) deleteApp(ctx context.Context, actor int64, id string) error {
	return s.changeApp(ctx, actor, id, roleLead, func(tx *sql.Tx, a app) error {
		if _, err := s.exec(ctx, tx, "delete app", `DELETE FROM developer_app WHERE id = ?`, a.row); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "app_delete", appTarget(id), "team="+a.TeamID)
	})
}

// createSecret makes a secret for the app in env. What it returns is the only
// time the secret is seen: the database has its hash.
func (s *store) createSecret(ctx context.Context, actor int64, appID string, env environment) (clientID, raw string, err error) {
	raw = newSecret(env)
	err = s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		err := tx.QueryRowContext(ctx, s.db.Rebind(
			`SELECT client_id FROM developer_client WHERE app_id = ? AND environment = ?`), a.row, string(env)).Scan(&clientID)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return fmt.Errorf("developer: client: %w", err)
		}
		rows, err := tx.QueryContext(ctx, s.db.Rebind(`SELECT slot FROM developer_secret WHERE client_id = ?`), clientID)
		taken, err := collect(rows, err, func(r *sql.Rows) (n int, err error) { err = r.Scan(&n); return n, err })
		if err != nil {
			return fmt.Errorf("developer: slots: %w", err)
		}
		slot := 1
		for slices.Contains(taken, slot) {
			slot++
		}
		if slot > secretsPerClient {
			return errSecrets
		}
		id := uuid.New().String()
		if _, err := s.exec(ctx, tx, "create secret", `INSERT INTO developer_secret (public_id, client_id, slot, secret_hash, hint, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, clientID, slot, hash(raw), raw[len(raw)-hintLength:], actor, s.now().UTC()); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "secret_create", appTarget(appID), fmt.Sprintf("environment=%s secret=%s", env, id))
	})
	if err != nil {
		return "", "", err
	}
	return clientID, raw, nil
}

// deleteSecret takes a secret from the app. One that is gone already is what
// was asked for.
func (s *store) deleteSecret(ctx context.Context, actor int64, appID, id string) error {
	return s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		n, err := s.exec(ctx, tx, "delete secret", `DELETE FROM developer_secret WHERE public_id = ?
			AND client_id IN (SELECT client_id FROM developer_client WHERE app_id = ?)`, id, a.row)
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, tx, actor, "secret_delete", appTarget(appID), "secret="+id)
	})
}
