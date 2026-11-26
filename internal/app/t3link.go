package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
	"github.com/tiimihq/tk/internal/t3probe"
	"github.com/tiimihq/tk/internal/t3signin"
)

// The link to a T3 Code server: observation only.
//
// Rules every function here upholds:
//   - Only a person connects, checks or disconnects. The sign-in is read from the credential store inside
//     this process (UseSecret) and sent to the server's own /mcp endpoint only; it is never recorded,
//     returned, put in history or kept in a receipt.
//   - The network is never touched while a database transaction is open: a slow or dead server must not
//     hold the single writer.
//   - "connected" is stored only when a check succeeded: the server answered as a T3 Code MCP server,
//     accepted the sign-in and reported its capabilities. A failed connect records nothing.
//   - A check calls tools/list and the read-only capabilities tool and nothing else. It starts, messages
//     and stops nothing: the link only observes and records a person's switches. Starting runs is dispatch.go, which
//     checks this link's switches before it does anything.
//   - A sign-in that has passed the end time the server stated is reported as ended without asking.
//   - There is no refresh: when the sign-in ends a person signs in again.

const t3CheckTimeout = 25 * time.Second

type t3Row struct {
	id, workspaceID, address, secretID, scope, status, detail, serverName, serverVersion, protocol, features string
	signedIn, created                                                                                        int64
	expires, checked                                                                                         sql.NullInt64
	providers, models, tools                                                                                 int
	offered, retryKey, operate, launch                                                                       bool
}

const t3Cols = "id,workspace_id,address,secret_id,granted_scope,signed_in_ms,expires_ms,status,detail,server_name,server_version,protocol,features,providers,models,tools,launch_offered,launch_retry_key,checked_ms,created_ms,operate_granted,launch_enabled"

func scanT3(row scanner) (t3Row, error) {
	var r t3Row
	var off, rk, op, ln int
	err := row.Scan(&r.id, &r.workspaceID, &r.address, &r.secretID, &r.scope, &r.signedIn, &r.expires, &r.status, &r.detail, &r.serverName, &r.serverVersion, &r.protocol, &r.features, &r.providers, &r.models, &r.tools, &off, &rk, &r.checked, &r.created, &op, &ln)
	r.offered, r.retryKey, r.operate, r.launch = off == 1, rk == 1, op == 1, ln == 1
	return r, err
}

func loadT3(ctx context.Context, tx *sql.Tx, workspaceID string) (t3Row, bool, error) {
	r, err := scanT3(tx.QueryRowContext(ctx, "SELECT "+t3Cols+" FROM t3_link WHERE workspace_id=?", workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// publicT3 presents a stored link as it is now: expiry is judged against the clock, and the credential
// store is asked whether the sign-in is still there (without reading it).
func (s *Service) publicT3(r t3Row) domain.T3Link {
	out := domain.T3Link{ID: r.id, Address: r.address, SecretID: r.secretID, GrantedScope: r.scope, Status: r.status, Detail: r.detail, SignedIn: msStamp(r.signedIn),
		ServerName: r.serverName, ServerVersion: r.serverVersion, Protocol: r.protocol, Providers: r.providers, Models: r.models, Tools: r.tools,
		Launch: domain.T3LaunchFacts{Offered: r.offered, RetryKey: r.retryKey}, CreatedAt: msStamp(r.created), Refreshable: false, GrantsOperate: r.operate, LaunchEnabled: r.launch}
	if json.Unmarshal([]byte(r.features), &out.Features) != nil || out.Features == nil {
		out.Features = map[string]bool{}
	}
	if r.checked.Valid {
		v := msStamp(r.checked.Int64)
		out.CheckedAt = &v
	}
	now := s.nowMS()
	if r.expires.Valid {
		v := msStamp(r.expires.Int64)
		out.ExpiresAt = &v
		switch {
		case now >= r.expires.Int64:
			// Judged without asking the server: the end time is the server's own statement.
			out.Status = domain.T3SignInEnded
			out.Detail = "The sign-in ended on " + v + ". T3 does not renew it: sign in again (tk tiimi t3-connect)."
		case r.expires.Int64-now <= domain.T3ExpiryWarningMS:
			out.ExpiresSoon = true
		}
	}
	if out.Status != domain.T3SignInEnded || !r.expired(now) {
		// Is the sign-in still in the credential store? A store that cannot be asked changes nothing.
		if ok, err := s.t3SecretPresent(r); err == nil && !ok {
			out.Status = domain.T3CredentialMissing
			out.Detail = "The sign-in is no longer in the credential store (it was deleted, or this data came from another Mac). Sign in again (tk tiimi t3-connect)."
		}
	}
	return out
}

func (s *Service) t3SecretPresent(r t3Row) (bool, error) {
	return s.store().Exists(secretRef(r.workspaceID, r.secretID))
}

func addT3Event(ctx context.Context, tx *sql.Tx, c domain.Context, linkID, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO t3_link_event(workspace_id,link_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?)", c.WorkspaceID, linkID, at, c.Actor.ID, kind, string(raw))
	return err
}

// T3Status says whether T3 is linked and what the last check found. It does not touch the network.
func (s *Service) T3Status(ctx context.Context, c domain.Context) (domain.T3Status, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.T3Status{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.T3Status{}, err
	}
	r, ok, err := loadT3(ctx, tx, c.WorkspaceID)
	if err != nil || !ok {
		return domain.T3Status{}, err
	}
	l := s.publicT3(r)
	return domain.T3Status{Linked: true, Link: &l}, nil
}

// T3Events is the append-only history of the link, kept after a disconnect.
func (s *Service) T3Events(ctx context.Context, c domain.Context) ([]domain.T3Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,link_id,at_ms,actor_id,kind,detail FROM t3_link_event WHERE workspace_id=? ORDER BY id DESC LIMIT 100", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.T3Event{}
	for rows.Next() {
		var e domain.T3Event
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.LinkID, &at, &e.Actor, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// t3Verdict is one check's result, ready to store.
type t3Verdict struct {
	status, detail string
	check          t3signin.LinkCheck
}

func (v t3Verdict) ok() bool { return v.status == domain.T3Connected }

// verifyT3 asks the server, with no transaction open. A store that cannot be asked is an error (nothing
// is concluded about the server); every other outcome is a verdict.
func (s *Service) verifyT3(ctx context.Context, c domain.Context, address, secretID string) (t3Verdict, error) {
	base, err := t3probe.ValidateBase(address)
	if err != nil {
		return t3Verdict{}, domain.Fail("validation_failed", err.Error(), "address")
	}
	var v t3Verdict
	err = s.UseSecret(ctx, c, secretID, func(token string) error {
		cctx, cancel := context.WithTimeout(ctx, t3CheckTimeout)
		defer cancel()
		check, cerr := t3signin.CheckToken(cctx, base, token, nil)
		switch {
		case cerr == nil:
			v = t3Verdict{status: domain.T3Connected, detail: "The server accepted the sign-in and reported its capabilities.", check: check}
		case errors.Is(cerr, t3signin.ErrSignInEnded):
			v = t3Verdict{status: domain.T3SignInEnded, detail: "The server no longer accepts this sign-in (it expired or was revoked in T3). Sign in again (tk tiimi t3-connect)."}
		case errors.Is(cerr, t3signin.ErrNotT3):
			v = t3Verdict{status: domain.T3NotT3, detail: "The address answered, but not as a T3 Code server with the capabilities Tiimi expects."}
		default:
			msg := secrets.Scrub(strings.ReplaceAll(cerr.Error(), "\n", " "), token)
			if len(msg) > 200 {
				msg = msg[:200]
			}
			v = t3Verdict{status: domain.T3Unreachable, detail: "T3 could not be reached: " + msg}
		}
		return nil
	})
	var de *domain.Error
	if errors.As(err, &de) && de.Code == "secret_missing" {
		return t3Verdict{status: domain.T3CredentialMissing, detail: "The sign-in is no longer in the credential store. Sign in again (tk tiimi t3-connect)."}, nil
	}
	return v, err
}

func (s *Service) storeVerdict(ctx context.Context, tx *sql.Tx, id string, v t3Verdict, now int64) error {
	features, _ := json.Marshal(nonNilFeatures(v.check.Features))
	// A failed check keeps what was last learned about the server; only a successful one replaces it.
	if v.ok() {
		_, err := tx.ExecContext(ctx, "UPDATE t3_link SET status=?,detail=?,server_name=?,server_version=?,protocol=?,features=?,providers=?,models=?,tools=?,launch_offered=?,launch_retry_key=?,checked_ms=? WHERE id=?",
			v.status, v.detail, v.check.ServerName, v.check.ServerVersion, v.check.ProtocolVersion, string(features), v.check.Providers, v.check.Models, v.check.Tools, b2i(v.check.Launch.Offered), b2i(v.check.Launch.RetryKey), now, id)
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE t3_link SET status=?,detail=?,checked_ms=? WHERE id=?", v.status, v.detail, now, id)
	return err
}

func nonNilFeatures(m map[string]bool) map[string]bool {
	if m == nil {
		return map[string]bool{}
	}
	return m
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ConnectT3 links T3 using a sign-in already stored under the T3 Code service. It asks the server first
// and records the link only if the server accepts it. Calling it again with the same address and the
// same credential record (after the sign-in was replaced) reconnects.
func (s *Service) ConnectT3(ctx context.Context, c domain.Context, in domain.ConnectT3) (domain.T3Status, error) {
	var zero domain.T3Status
	if err := domain.ValidateConnectT3(in); err != nil {
		return zero, err
	}
	base, err := t3probe.ValidateBase(in.Address)
	if err != nil {
		return zero, domain.Fail("validation_failed", err.Error(), "address")
	}
	address := base.String()
	read, operate, _ := domain.T3Grant(in.GrantedScope)
	storedScope := ""
	if read {
		storedScope = domain.T3ScopeRead
	}
	// The credential must be a T3 Code one, and the link must be new or the same one being renewed.
	pre, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	if err = authorize(ctx, pre, c); err != nil {
		pre.Rollback()
		return zero, err
	}
	sec, err := loadSecret(ctx, pre, c.WorkspaceID, in.SecretID)
	if err == nil {
		err = t3Compatible(pre, ctx, c.WorkspaceID, sec, address)
	}
	pre.Rollback()
	if err != nil {
		return zero, err
	}
	verdict, err := s.verifyT3(ctx, c, address, in.SecretID)
	if err != nil {
		return zero, err
	}
	if !verdict.ok() {
		return zero, domain.FailWith("not_verified", "Tiimi did not connect: "+verdict.detail, "address", map[string]any{"status": verdict.status})
	}
	digest := struct {
		Address, Secret, Scope string
		Expires                *int
	}{address, in.SecretID, in.GrantedScope, in.ExpiresInSeconds}
	return run(s, ctx, c, in.OperationID, "t3_connect", digest, func(tx *sql.Tx) (domain.T3Status, *domain.Issue, error) {
		sec, err := loadSecret(ctx, tx, c.WorkspaceID, in.SecretID)
		if err != nil {
			return zero, nil, err
		}
		if err = t3Compatible(tx, ctx, c.WorkspaceID, sec, address); err != nil {
			return zero, nil, err
		}
		now := s.nowMS()
		var expires any
		if in.ExpiresInSeconds != nil {
			expires = now + int64(*in.ExpiresInSeconds)*1000
		}
		existing, found, err := loadT3(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		kind, id := "connected", newID()
		if found {
			kind, id = "reconnected", existing.id
			// A renewed sign-in that no longer grants operate turns launching off; one that still does keeps
			// the person's choice.
			if _, err = tx.ExecContext(ctx, "UPDATE t3_link SET granted_scope=?,signed_in_ms=?,expires_ms=?,operate_granted=?,launch_enabled=CASE WHEN ?=1 THEN launch_enabled ELSE 0 END WHERE id=?", storedScope, now, expires, b2i(operate), b2i(operate), id); err != nil {
				return zero, nil, err
			}
		} else if _, err = tx.ExecContext(ctx, "INSERT INTO t3_link(id,workspace_id,address,secret_id,granted_scope,signed_in_ms,expires_ms,status,created_ms,created_by,operate_granted) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			id, c.WorkspaceID, address, in.SecretID, storedScope, now, expires, domain.T3Connected, now, c.Actor.ID, b2i(operate)); err != nil {
			return zero, nil, err
		}
		if err = s.storeVerdict(ctx, tx, id, verdict, now); err != nil {
			return zero, nil, err
		}
		if err = addT3Event(ctx, tx, c, id, kind, map[string]any{"address": address, "serverVersion": verdict.check.ServerVersion, "scope": in.GrantedScope, "operate": operate}, now); err != nil {
			return zero, nil, err
		}
		r, _, err := loadT3(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		l := s.publicT3(r)
		return domain.T3Status{Linked: true, Link: &l}, nil, nil
	})
}

// t3Compatible checks the credential is a T3 Code one and, if a link exists, that this is the same link.
func t3Compatible(q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, ctx context.Context, workspaceID string, sec secretRow, address string) error {
	if sec.service != "t3-code" {
		return domain.Fail("validation_failed", "That credential is filed under "+domain.SecretServices[sec.service]+", not T3 Code", "secretId")
	}
	var secretID, linked string
	err := q.QueryRowContext(ctx, "SELECT secret_id,address FROM t3_link WHERE workspace_id=?", workspaceID).Scan(&secretID, &linked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if secretID != sec.id || linked != address {
		return domain.Fail("already_exists", "T3 is already linked to "+linked+"; disconnect it before linking another server or sign-in", "address")
	}
	return nil
}

// CheckT3 asks the server again and records what it said. A failed check is a result, not an error: the
// link stays, marked with what is wrong.
func (s *Service) CheckT3(ctx context.Context, c domain.Context, in domain.T3Ref) (domain.T3Status, error) {
	var zero domain.T3Status
	pre, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	if err = authorize(ctx, pre, c); err != nil {
		pre.Rollback()
		return zero, err
	}
	cur, found, err := loadT3(ctx, pre, c.WorkspaceID)
	pre.Rollback()
	if err != nil {
		return zero, err
	}
	if !found {
		return zero, domain.Fail("not_found", "T3 is not connected", "")
	}
	verdict, err := s.verifyT3(ctx, c, cur.address, cur.secretID)
	if err != nil {
		return zero, err
	}
	return run(s, ctx, c, in.OperationID, "t3_check", struct{ Link string }{cur.id}, func(tx *sql.Tx) (domain.T3Status, *domain.Issue, error) {
		r, found, err := loadT3(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		if !found || r.id != cur.id {
			return zero, nil, domain.Fail("conflict", "The link changed while it was being checked; check again", "")
		}
		now := s.nowMS()
		if err = s.storeVerdict(ctx, tx, r.id, verdict, now); err != nil {
			return zero, nil, err
		}
		if err = addT3Event(ctx, tx, c, r.id, "checked", map[string]any{"status": verdict.status, "serverVersion": verdict.check.ServerVersion}, now); err != nil {
			return zero, nil, err
		}
		if r, _, err = loadT3(ctx, tx, c.WorkspaceID); err != nil {
			return zero, nil, err
		}
		l := s.publicT3(r)
		return domain.T3Status{Linked: true, Link: &l}, nil, nil
	})
}

// DisconnectT3 removes the link and then the sign-in from the credential store, so no usable token is left
// behind. The history of the link stays. Nothing is revoked in T3: the person does that in T3's own
// Settings, and the result says so.
func (s *Service) DisconnectT3(ctx context.Context, c domain.Context, in domain.T3Ref) (domain.T3Status, error) {
	var zero domain.T3Status
	pre, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	if err = authorize(ctx, pre, c); err != nil {
		pre.Rollback()
		return zero, err
	}
	cur, found, err := loadT3(ctx, pre, c.WorkspaceID)
	pre.Rollback()
	if err != nil {
		return zero, err
	}
	if !found {
		return domain.T3Status{}, nil // already disconnected: the same end state
	}
	return run(s, ctx, c, in.OperationID, "t3_disconnect", struct{ Link string }{cur.id}, func(tx *sql.Tx) (domain.T3Status, *domain.Issue, error) {
		r, found, err := loadT3(ctx, tx, c.WorkspaceID)
		if err != nil || !found {
			return zero, nil, err
		}
		sec, err := loadSecret(ctx, tx, c.WorkspaceID, r.secretID)
		if err != nil {
			return zero, nil, err
		}
		// Delete the secret first, as secrets.remove does: if the store cannot be reached, nothing changes
		// and the person can retry, rather than a link gone with a token nobody can see.
		if err = s.store().Delete(sec.ref); err != nil {
			return zero, nil, storeError(err)
		}
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "DELETE FROM t3_link WHERE id=?", r.id); err != nil {
			return zero, nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM service_secret WHERE id=?", sec.id); err != nil {
			return zero, nil, err
		}
		if err = addSecretEvent(ctx, tx, c, sec.id, "removed", map[string]any{"service": sec.service, "label": sec.label, "by": "t3.disconnect"}, now); err != nil {
			return zero, nil, err
		}
		if err = addT3Event(ctx, tx, c, r.id, "disconnected", map[string]any{"address": r.address, "revokedInT3": false}, now); err != nil {
			return zero, nil, err
		}
		return domain.T3Status{}, nil, nil
	})
}

func (r t3Row) expired(now int64) bool { return r.expires.Valid && now >= r.expires.Int64 }

// SetLaunch turns launching on or off. It is a separate decision from signing in: a sign-in that could
// start work does not by itself let Tiimi start any. Turning it on needs a connected link whose sign-in
// grants operate and whose server offers launch, wait and cancel with retry keys; turning it off needs
// nothing and never touches a run that is already going.
func (s *Service) SetLaunch(ctx context.Context, c domain.Context, in domain.SetLaunch) (domain.T3Status, error) {
	var zero domain.T3Status
	return run(s, ctx, c, in.OperationID, "t3_set_launch", in, func(tx *sql.Tx) (domain.T3Status, *domain.Issue, error) {
		r, found, err := loadT3(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		if !found {
			return zero, nil, domain.Fail("not_found", "T3 is not connected", "")
		}
		if in.Enabled {
			cur := s.publicT3(r)
			switch {
			case cur.Status != domain.T3Connected:
				return zero, nil, domain.Fail("not_ready", "T3 is not connected right now ("+cur.Status+"): "+cur.Detail, "")
			case !r.operate:
				return zero, nil, domain.Fail("not_ready", "This sign-in does not grant "+domain.T3ScopeOperate+", so Tiimi cannot start runs with it. Sign in again with: tk tiimi t3-connect --allow-launch", "")
			case !r.offered || !r.retryKey:
				return zero, nil, domain.Fail("not_ready", "This server does not offer launch, wait and cancel with retry keys, so a run could not be started or stopped safely", "")
			}
		}
		if r.launch != in.Enabled {
			now := s.nowMS()
			if _, err = tx.ExecContext(ctx, "UPDATE t3_link SET launch_enabled=? WHERE id=?", b2i(in.Enabled), r.id); err != nil {
				return zero, nil, err
			}
			kind := "launch_disabled"
			if in.Enabled {
				kind = "launch_enabled"
			}
			if err = addT3Event(ctx, tx, c, r.id, kind, map[string]any{}, now); err != nil {
				return zero, nil, err
			}
		}
		r, _, err = loadT3(ctx, tx, c.WorkspaceID)
		if err != nil {
			return zero, nil, err
		}
		l := s.publicT3(r)
		return domain.T3Status{Linked: true, Link: &l}, nil, nil
	})
}
