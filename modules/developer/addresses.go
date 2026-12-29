package developer

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"uuid"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// What an app needs besides access where a player's own data is concerned:
// the addresses that players come back to from the account portal, which asks
// them. What makes one good is apiaccess.CheckRedirect's to say.

// addressesPerClient is how many a client can have.
const addressesPerClient = 10

// address is one that players come back to.
type address struct{ ID, URI string }

func (s *store) addressesOf(ctx context.Context, q querier, clientID string) ([]address, error) {
	rows, err := q.QueryContext(ctx, s.db.Rebind(`SELECT public_id, uri FROM developer_redirect WHERE client_id = ? ORDER BY id`), clientID)
	list, err := collect(rows, err, func(r *sql.Rows) (a address, err error) {
		err = r.Scan(&a.ID, &a.URI)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("developer: addresses: %w", err)
	}
	return list, nil
}

// addAddress adds an address to the app's in env. One that is there already is
// what was asked for.
func (s *store) addAddress(ctx context.Context, actor int64, appID string, env apiaccess.Environment, uri string) error {
	return s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		clientID, err := s.clientIn(ctx, tx, a, env)
		if err != nil {
			return err
		}
		has, err := s.addressesOf(ctx, tx, clientID)
		if err != nil || slices.ContainsFunc(has, func(a address) bool { return a.URI == uri }) {
			return err
		}
		if len(has) >= addressesPerClient {
			return errAddresses
		}
		if _, err := s.exec(ctx, tx, "add address", `INSERT INTO developer_redirect (public_id, client_id, uri, created_at) VALUES (?, ?, ?, ?)`,
			uuid.New().String(), clientID, uri, s.now().UTC()); err != nil {
			return err
		}
		return s.audit(ctx, tx, actor, "address_add", appTarget(appID), fmt.Sprintf("environment=%s uri=%s", env, uri))
	})
}

// deleteAddress takes an address from the app. One that is gone already is
// what was asked for.
func (s *store) deleteAddress(ctx context.Context, actor int64, appID, id string) error {
	return s.changeApp(ctx, actor, appID, roleMember, func(tx *sql.Tx, a app) error {
		n, err := s.exec(ctx, tx, "delete address", `DELETE FROM developer_redirect WHERE public_id = ?
			AND client_id IN (SELECT client_id FROM developer_client WHERE app_id = ?)`, id, a.row)
		if err != nil || n == 0 {
			return err
		}
		return s.audit(ctx, tx, actor, "address_delete", appTarget(appID), "address="+id)
	})
}

// asksPlayers is whether an API is offered here that takes a player's
// consent.
func (s *site) asksPlayers() bool {
	return slices.ContainsFunc(s.apis, func(a api) bool { return a.Personal })
}

func (s *site) handleAddAddress(w http.ResponseWriter, r *http.Request) {
	a, _, err := s.appAndTeam(r)
	if err != nil {
		s.problem(w, r, err)
		return
	}
	env, uri := apiaccess.Environment(r.PostForm.Get("environment")), strings.TrimSpace(r.PostForm.Get("address"))
	if problem := apiaccess.CheckRedirect(env, uri); problem != "" {
		s.log.Debug("address refused", slog.String("why", problem))
		s.appPage(w, r, http.StatusUnprocessableEntity, func(d *appData) {
			for i := range d.Clients {
				if d.Clients[i].Environment == env {
					d.Clients[i].Form = nameForm{uri, problem}
				}
			}
		})
		return
	}
	if err := s.store.addAddress(r.Context(), who(r).AccountID, a.ID, env, uri); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+a.ID, "address-added")
}

func (s *site) handleDeleteAddress(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("app")
	if err := s.store.deleteAddress(r.Context(), who(r).AccountID, id, r.PathValue("address")); err != nil {
		s.problem(w, r, err)
		return
	}
	s.done(w, r, "/apps/"+id, "address-deleted")
}
