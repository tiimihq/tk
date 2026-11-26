package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
)

// Credentials for outside services (B024).
//
// Rules every function here upholds:
//   - The secret is kept in the OS credential store and nowhere else. The database holds an opaque
//     reference, a label, the service, and the scopes the person says it has. A backup or export has
//     no secret in it.
//   - No method returns a secret. The only way to use one is UseSecret, which hands it to a function
//     inside this process and lets it go; an agent can never reach it.
//   - The secret is excluded from the idempotency digest and receipt, from history and from every error.
//   - There is no plaintext fallback: with no usable store, adding fails and says why.
//   - Only a person adds, replaces or removes one. Removing deletes from the store first, so a failure
//     leaves the record in place to retry rather than a secret nobody can see.
//   - "stored" means the store has an item under the reference. It does not mean the service still
//     accepts the credential; nothing here checks that (no connector exists yet).

// SetSecretStore chooses where secrets are kept. The service host calls it once at startup.
func (s *Service) SetSecretStore(v secrets.Store) { s.vault = v }

func (s *Service) store() secrets.Store {
	if s.vault == nil {
		return secrets.Unsupported("no credential store is configured")
	}
	return s.vault
}

// storeError turns a store failure into a refusal that is safe to show: it never carries the secret.
func storeError(err error, secret ...string) error {
	if err == nil {
		return nil
	}
	msg := secrets.Scrub(err.Error(), secret...)
	return domain.Fail("secrets_unavailable", "Tiimi cannot use the credential store, so nothing was changed: "+msg, "")
}

func secretRef(workspaceID, id string) string { return "tiimi/" + workspaceID + "/" + id }

type secretRow struct {
	id, workspaceID, service, label, scopes, store, ref, createdBy string
	created                                                        int64
	replaced                                                       sql.NullInt64
}

const secretCols = "id,workspace_id,service,label,declared_scopes,store,ref,created_by,created_ms,replaced_ms"

func scanSecret(row scanner) (secretRow, error) {
	var r secretRow
	err := row.Scan(&r.id, &r.workspaceID, &r.service, &r.label, &r.scopes, &r.store, &r.ref, &r.createdBy, &r.created, &r.replaced)
	return r, err
}

func loadSecret(ctx context.Context, tx *sql.Tx, workspaceID, id string) (secretRow, error) {
	r, err := scanSecret(tx.QueryRowContext(ctx, "SELECT "+secretCols+" FROM service_secret WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.Fail("not_found", "Credential not found", "id")
	}
	return r, err
}

// publicSecret describes a record and asks the store whether the secret is still there (without reading it).
func (s *Service) publicSecret(r secretRow) domain.ServiceSecret {
	out := domain.ServiceSecret{ID: r.id, Service: r.service, Label: r.label, Store: r.store, CreatedAt: msStamp(r.created), CreatedBy: r.createdBy}
	if json.Unmarshal([]byte(r.scopes), &out.DeclaredScopes) != nil || out.DeclaredScopes == nil {
		out.DeclaredScopes = []string{}
	}
	if r.replaced.Valid {
		v := msStamp(r.replaced.Int64)
		out.ReplacedAt = &v
	}
	ok, err := s.store().Exists(r.ref)
	switch {
	case err != nil:
		out.Status, out.Detail = "unavailable", "The credential store could not be asked: "+secrets.Scrub(err.Error())
	case !ok:
		out.Status, out.Detail = "missing", "Nothing is stored for this record any more (the secret was deleted, or this data came from another Mac). Reconnect to enter it again."
	default:
		out.Status, out.Detail = "stored", "Kept in "+r.store+". Tiimi has not checked that the service still accepts it."
	}
	return out
}

func addSecretEvent(ctx context.Context, tx *sql.Tx, c domain.Context, id, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO service_secret_event(workspace_id,secret_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?)", c.WorkspaceID, id, at, c.Actor.ID, kind, string(raw))
	return err
}

// SecretsList lists the records with whether the store still has each secret. It never returns a secret.
func (s *Service) SecretsList(ctx context.Context, c domain.Context) ([]domain.ServiceSecret, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+secretCols+" FROM service_secret WHERE workspace_id=? ORDER BY service,label", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var raw []secretRow
	for rows.Next() {
		r, err := scanSecret(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		raw = append(raw, r)
	}
	rows.Close()
	out := []domain.ServiceSecret{}
	for _, r := range raw {
		out = append(out, s.publicSecret(r))
	}
	return out, nil
}

// SecretEvents is the append-only history of one record (kept after it is removed).
func (s *Service) SecretEvents(ctx context.Context, c domain.Context, id string) ([]domain.SecretEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,secret_id,at_ms,actor_id,kind,detail FROM service_secret_event WHERE workspace_id=? AND secret_id=? ORDER BY id DESC LIMIT 100", c.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SecretEvent{}
	for rows.Next() {
		var e domain.SecretEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.SecretID, &at, &e.ActorID, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddSecret stores a new credential in the credential store and records a reference to it.
func (s *Service) AddSecret(ctx context.Context, c domain.Context, in domain.AddSecret) (domain.ServiceSecret, error) {
	// The digest covers everything except the secret, so the secret leaves no trace in the receipt.
	digest := struct {
		Service, Label string
		Scopes         []string
	}{in.Service, in.Label, in.DeclaredScopes}
	return run(s, ctx, c, in.OperationID, "secret_add", digest, func(tx *sql.Tx) (domain.ServiceSecret, *domain.Issue, error) {
		var zero domain.ServiceSecret
		label, scopes, err := domain.ValidateAddSecret(in)
		if err != nil {
			return zero, nil, err
		}
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM service_secret WHERE workspace_id=? AND service=? AND label=?", c.WorkspaceID, in.Service, label).Scan(&n); err != nil {
			return zero, nil, err
		}
		if n > 0 {
			return zero, nil, domain.Fail("already_exists", "A credential with that service and label exists; replace it or choose another label", "label")
		}
		id, now := newID(), s.nowMS()
		ref := secretRef(c.WorkspaceID, id)
		st := s.store()
		if err = st.Put(ref, in.Secret); err != nil {
			return zero, nil, storeError(err, in.Secret)
		}
		raw, _ := json.Marshal(scopes)
		if _, err = tx.ExecContext(ctx, "INSERT INTO service_secret(id,workspace_id,service,label,declared_scopes,store,ref,created_ms,created_by) VALUES(?,?,?,?,?,?,?,?,?)", id, c.WorkspaceID, in.Service, label, string(raw), st.Name(), ref, now, c.Actor.ID); err != nil {
			_ = st.Delete(ref) // do not leave a secret nobody can see
			return zero, nil, err
		}
		if err = addSecretEvent(ctx, tx, c, id, "added", map[string]any{"service": in.Service, "label": label, "store": st.Name()}, now); err != nil {
			_ = st.Delete(ref)
			return zero, nil, err
		}
		r, err := loadSecret(ctx, tx, c.WorkspaceID, id)
		if err != nil {
			_ = st.Delete(ref)
			return zero, nil, err
		}
		return s.publicSecret(r), nil, nil
	})
}

// ReplaceSecret swaps the value (a rotation, or reconnecting after the secret went missing). The record,
// its label and its history stay.
func (s *Service) ReplaceSecret(ctx context.Context, c domain.Context, in domain.ReplaceSecret) (domain.ServiceSecret, error) {
	digest := struct{ ID string }{in.ID}
	return run(s, ctx, c, in.OperationID, "secret_replace", digest, func(tx *sql.Tx) (domain.ServiceSecret, *domain.Issue, error) {
		var zero domain.ServiceSecret
		r, err := loadSecret(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if e := secrets.Validate(in.Secret); e != nil {
			return zero, nil, domain.Fail("validation_failed", e.Error(), "secret")
		}
		if err = s.store().Put(r.ref, in.Secret); err != nil {
			return zero, nil, storeError(err, in.Secret)
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "UPDATE service_secret SET replaced_ms=? WHERE id=?", now, r.id); err != nil {
			return zero, nil, err
		}
		if err = addSecretEvent(ctx, tx, c, r.id, "replaced", map[string]any{"service": r.service, "label": r.label}, now); err != nil {
			return zero, nil, err
		}
		if r, err = loadSecret(ctx, tx, c.WorkspaceID, in.ID); err != nil {
			return zero, nil, err
		}
		return s.publicSecret(r), nil, nil
	})
}

// RemoveSecret deletes the secret from the credential store and then the record. If the store cannot be
// reached the record stays, so the person can retry; it never forgets a secret it could not delete.
func (s *Service) RemoveSecret(ctx context.Context, c domain.Context, in domain.SecretRef) (domain.ServiceSecret, error) {
	return run(s, ctx, c, in.OperationID, "secret_remove", in, func(tx *sql.Tx) (domain.ServiceSecret, *domain.Issue, error) {
		var zero domain.ServiceSecret
		r, err := loadSecret(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		var linked int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM t3_link WHERE secret_id=?", r.id).Scan(&linked); err != nil {
			return zero, nil, err
		}
		if linked > 0 {
			return zero, nil, domain.Fail("in_use", "This credential is the sign-in for the T3 Code link. Disconnect T3 instead; that removes it too", "id")
		}
		if err = s.store().Delete(r.ref); err != nil {
			return zero, nil, storeError(err)
		}
		out := s.publicSecret(r)
		out.Status, out.Detail = "removed", "Deleted from "+r.store+"."
		if _, err = tx.ExecContext(ctx, "DELETE FROM service_secret WHERE id=?", r.id); err != nil {
			return zero, nil, err
		}
		if err = addSecretEvent(ctx, tx, c, r.id, "removed", map[string]any{"service": r.service, "label": r.label}, s.nowMS()); err != nil {
			return zero, nil, err
		}
		return out, nil, nil
	})
}

// UseSecret hands a secret to fn, inside this process, and no further. It is for connectors Tiimi itself
// runs, never for a client: it is not reachable through the service's method set, and an agent identity
// is refused.
func (s *Service) UseSecret(ctx context.Context, c domain.Context, id string, fn func(secret string) error) error {
	if c.Actor.Kind == "agent" {
		return domain.Fail("forbidden", "An agent cannot use a stored credential", "")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return err
	}
	r, err := loadSecret(ctx, tx, c.WorkspaceID, id)
	tx.Rollback()
	if err != nil {
		return err
	}
	v, err := s.store().Get(r.ref)
	if errors.Is(err, secrets.ErrNotFound) {
		return domain.Fail("secret_missing", "The secret for this credential is no longer stored; reconnect it", "id")
	}
	if err != nil {
		return storeError(err)
	}
	return fn(v)
}
