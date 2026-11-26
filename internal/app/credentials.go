package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Agent credentials (the authentication half of B029).
//
//   - A token looks like tmi_<credential id>_<secret>. The secret is 256 random bits, shown
//     once when issued. Only its SHA-256 is stored, and it is compared in constant time.
//   - A credential belongs to one agent, carries explicit scopes and an expiry, and can be
//     revoked at once. Deactivating the agent, or restoring a backup, revokes every credential.
//   - Authentication either yields the agent as the acting identity or fails. There is no
//     fallback to a person's access, ever.
//   - What this is and is not: it attributes actions to the right agent and limits what a
//     cooperative agent can do. It is not a sandbox. An agent runs as the same OS user as the
//     person, so a process with shell access can still read the database file or call the
//     socket without a credential. See ADR 0001.

const (
	secretBytes      = 32
	lastUsedThrottle = time.Minute
)

type credentialRow struct {
	id, workspaceID, agentID, label, prefix, hash, scopesJSON, createdAt, createdBy, revokeReason string
	expires                                                                                       int64
	revoked, lastUsed                                                                             sql.NullInt64
}

const credentialCols = "id,workspace_id,agent_id,label,prefix,secret_hash,scopes,created_at,created_by,expires_ms,revoked_ms,coalesce(revoke_reason,''),last_used_ms"

func scanCredential(row scanner) (credentialRow, error) {
	var c credentialRow
	err := row.Scan(&c.id, &c.workspaceID, &c.agentID, &c.label, &c.prefix, &c.hash, &c.scopesJSON, &c.createdAt, &c.createdBy, &c.expires, &c.revoked, &c.revokeReason, &c.lastUsed)
	return c, err
}

func (s *Service) credentialPublic(c credentialRow) domain.Credential {
	var scopes []string
	if json.Unmarshal([]byte(c.scopesJSON), &scopes) != nil || scopes == nil {
		scopes = []string{}
	}
	out := domain.Credential{ID: c.id, AgentID: c.agentID, Label: c.label, Prefix: c.prefix, Scopes: scopes, CreatedAt: c.createdAt, CreatedBy: c.createdBy,
		ExpiresAt: msStamp(c.expires), RevokeReason: c.revokeReason, Status: "active"}
	if c.lastUsed.Valid {
		v := msStamp(c.lastUsed.Int64)
		out.LastUsedAt = &v
	}
	switch {
	case c.revoked.Valid:
		v := msStamp(c.revoked.Int64)
		out.RevokedAt = &v
		out.Status = "revoked"
	case c.expires <= s.nowMS():
		out.Status = "expired"
	}
	return out
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// parseToken splits tmi_<id>_<secret>. Hex ids and secrets contain no underscore, so the
// split is unambiguous. ok is false for anything else.
func parseToken(token string) (id, secret string, ok bool) {
	if !strings.HasPrefix(token, domain.CredentialPrefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(token, domain.CredentialPrefix), "_")
	if len(parts) != 2 || len(parts[0]) != 16 || len(parts[1]) != 2*secretBytes {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// IssueCredential creates a credential for an agent and returns its secret exactly once.
//
// It deliberately has no operation receipt: receipts store a command's result so a retry can
// replay it, which would keep the secret in the database in plain text. A lost response
// therefore means issuing another credential and revoking the one that was never seen.
func (s *Service) IssueCredential(ctx context.Context, c domain.Context, in domain.IssueCredential) (domain.IssuedCredential, error) {
	var zero domain.IssuedCredential
	if err := requireHuman(c); err != nil {
		return zero, err
	}
	label, err := domain.ValidateLabel(in.Label)
	if err != nil {
		return zero, err
	}
	scopes, err := domain.ValidateScopes(in.Scopes)
	if err != nil {
		return zero, err
	}
	days := in.ExpiresInDays
	if days == 0 {
		days = domain.DefaultCredentialDays
	}
	if days < 1 || days > domain.MaxCredentialDays {
		return zero, domain.Fail("validation_failed", "expiresInDays must be 1–365", "expiresInDays")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return zero, err
	}
	t, err := loadTeammate(ctx, tx, c.WorkspaceID, in.ID)
	if err != nil {
		return zero, err
	}
	if t.Kind != "agent" {
		return zero, domain.Fail("validation_failed", "Only an agent has credentials; a person acts through the app", "id")
	}
	if !t.Active {
		return zero, domain.Fail("invalid_state", "This agent is deactivated; reactivate it before issuing a credential", "id")
	}
	var live int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM agent_credential WHERE agent_id=? AND revoked_ms IS NULL AND expires_ms>?", t.ID, s.nowMS()).Scan(&live); err != nil {
		return zero, err
	}
	if live >= domain.MaxCredentialsPerAgent {
		return zero, domain.Fail("limit_reached", "This agent already has the maximum number of live credentials; revoke one first", "id")
	}
	id, err := randomHex(8)
	if err != nil {
		return zero, err
	}
	secret, err := randomHex(secretBytes)
	if err != nil {
		return zero, err
	}
	token := domain.CredentialPrefix + id + "_" + secret
	scopesJSON, _ := json.Marshal(scopes)
	row := credentialRow{id: id, workspaceID: c.WorkspaceID, agentID: t.ID, label: label, prefix: token[:len(domain.CredentialPrefix)+8], hash: hashSecret(secret),
		scopesJSON: string(scopesJSON), createdAt: now(), createdBy: c.Actor.ID, expires: s.nowMS() + int64(days)*24*int64(time.Hour/time.Millisecond)}
	if _, err = tx.ExecContext(ctx, "INSERT INTO agent_credential(id,workspace_id,agent_id,label,prefix,secret_hash,scopes,created_at,created_by,expires_ms) VALUES(?,?,?,?,?,?,?,?,?,?)",
		row.id, row.workspaceID, row.agentID, row.label, row.prefix, row.hash, row.scopesJSON, row.createdAt, row.createdBy, row.expires); err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	return domain.IssuedCredential{Credential: s.credentialPublic(row), Secret: token}, nil
}

// ListCredentials describes an agent's credentials, newest first. Secrets are never included.
func (s *Service) ListCredentials(ctx context.Context, c domain.Context, agentID string) ([]domain.Credential, error) {
	if err := requireHuman(c); err != nil {
		return nil, err
	}
	tx, err := s.readTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := loadTeammate(ctx, tx, c.WorkspaceID, agentID)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+credentialCols+" FROM agent_credential WHERE agent_id=? ORDER BY created_at DESC, id", t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Credential{}
	for rows.Next() {
		cr, err := scanCredential(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s.credentialPublic(cr))
	}
	return out, rows.Err()
}

// RevokeCredential ends a credential immediately; the next request using it fails.
func (s *Service) RevokeCredential(ctx context.Context, c domain.Context, in domain.RevokeCredential) (domain.Credential, error) {
	if err := requireHuman(c); err != nil {
		return domain.Credential{}, err
	}
	return run(s, ctx, c, in.OperationID, "revoke_credential", in, func(tx *sql.Tx) (domain.Credential, *domain.Issue, error) {
		var zero domain.Credential
		cr, err := scanCredential(tx.QueryRowContext(ctx, "SELECT "+credentialCols+" FROM agent_credential WHERE id=? AND workspace_id=?", in.CredentialID, c.WorkspaceID))
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil, domain.Fail("not_found", "No such credential", "credentialId")
		}
		if err != nil {
			return zero, nil, err
		}
		if cr.revoked.Valid {
			return zero, nil, domain.Fail("no_change", "Already revoked", "credentialId")
		}
		reason := clampReason(in.Reason, "revoked by a person")
		if _, err = tx.ExecContext(ctx, "UPDATE agent_credential SET revoked_ms=?,revoked_by=?,revoke_reason=? WHERE id=?", s.nowMS(), c.Actor.ID, reason, cr.id); err != nil {
			return zero, nil, err
		}
		cr.revoked, cr.revokeReason = sql.NullInt64{Int64: s.nowMS(), Valid: true}, reason
		return s.credentialPublic(cr), nil, nil
	})
}

// revokeAllFor revokes every live credential of an agent (deactivation).
func (s *Service) revokeAllFor(ctx context.Context, tx *sql.Tx, agentID, byID, reason string) (int, error) {
	res, err := tx.ExecContext(ctx, "UPDATE agent_credential SET revoked_ms=?,revoked_by=?,revoke_reason=? WHERE agent_id=? AND revoked_ms IS NULL", s.nowMS(), byID, reason, agentID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func unauthenticated() error {
	// One message for every way a token can fail to match, so a caller cannot tell a wrong
	// secret from an unknown credential.
	return domain.Fail("unauthenticated", "The credential was not accepted", "credential")
}

var dummyHash = hashSecret("no such credential")

// Authenticate turns a presented token into the agent acting, with the credential's scopes.
// It never grants more than the credential carries and never returns a person's identity.
//
// Order matters. Until the secret matches, every failure is the same generic error. Once it
// matches, the caller has proven it holds a real token, so it is told precisely why the token
// is no longer usable (revoked, expired, agent deactivated).
func (s *Service) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	id, secret, ok := parseToken(token)
	if !ok {
		subtle.ConstantTimeCompare([]byte(hashSecret(token)), []byte(dummyHash)) // keep timing alike
		return domain.Principal{}, unauthenticated()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Principal{}, err
	}
	defer tx.Rollback()
	cr, err := scanCredential(tx.QueryRowContext(ctx, "SELECT "+credentialCols+" FROM agent_credential WHERE id=?", id))
	stored := dummyHash
	if err == nil {
		stored = cr.hash
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.Principal{}, err
	}
	match := subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(stored)) == 1
	if err != nil || !match {
		return domain.Principal{}, unauthenticated()
	}
	switch {
	case cr.revoked.Valid:
		return domain.Principal{}, domain.Fail("credential_revoked", "This credential was revoked: "+cr.revokeReason, "credential")
	case cr.expires <= s.nowMS():
		return domain.Principal{}, domain.Fail("credential_expired", "This credential expired; ask a person to issue a new one", "credential")
	}
	var kind string
	var active int
	if err = tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", cr.agentID, cr.workspaceID).Scan(&kind, &active); err != nil || kind != "agent" {
		return domain.Principal{}, unauthenticated()
	}
	if active != 1 {
		return domain.Principal{}, domain.Fail("actor_inactive", "This agent has been deactivated", "credential")
	}
	var scopes []string
	if json.Unmarshal([]byte(cr.scopesJSON), &scopes) != nil {
		return domain.Principal{}, unauthenticated() // unreadable scopes grant nothing
	}
	touch := !cr.lastUsed.Valid || s.nowMS()-cr.lastUsed.Int64 > int64(lastUsedThrottle/time.Millisecond)
	if err = tx.Commit(); err != nil {
		return domain.Principal{}, err
	}
	if touch { // best effort and throttled: authentication must not become a write per request
		s.db.ExecContext(ctx, "UPDATE agent_credential SET last_used_ms=? WHERE id=?", s.nowMS(), cr.id)
	}
	return domain.Principal{Context: domain.Context{WorkspaceID: cr.workspaceID, Actor: domain.Actor{ID: cr.agentID, Kind: "agent"}}, Scopes: scopes, CredentialID: cr.id}, nil
}
