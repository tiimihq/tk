package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tiimihq/tk/internal/domain"
)

// Attachments and drafts (B019). See internal/domain/attachments.go for the rules.

const attachmentCols = "id,issue_id,name,mime,size,sha256,added_by,added_ms,detached_ms,detached_by,detach_reason"

func scanAttachment(row scanner) (domain.Attachment, error) {
	var a domain.Attachment
	var added int64
	var detached sql.NullInt64
	var by sql.NullString
	if err := row.Scan(&a.ID, &a.IssueID, &a.Name, &a.Mime, &a.Size, &a.SHA256, &a.AddedBy, &added, &detached, &by, &a.DetachReason); err != nil {
		return a, err
	}
	a.AddedAt = msStamp(added)
	if detached.Valid {
		at := msStamp(detached.Int64)
		a.DetachedAt = &at
	}
	if by.Valid {
		a.DetachedBy = &by.String
	}
	return a, nil
}

// AddAttachment puts a file on an issue. Anyone who may update issues may attach; the file is checked by its content.
func (s *Service) AddAttachment(ctx context.Context, c domain.Context, in domain.AddAttachment) (domain.Attachment, error) {
	var zero domain.Attachment
	if base64.StdEncoding.DecodedLen(len(in.Data)) > domain.MaxAttachmentBytes+3 {
		return zero, domain.Fail("too_large", fmt.Sprintf("A file can be at most %d MiB", domain.MaxAttachmentBytes>>20), "data")
	}
	data, err := base64.StdEncoding.DecodeString(in.Data)
	if err != nil {
		return zero, domain.Fail("validation_failed", "data must be the file encoded as base64", "data")
	}
	if len(data) > domain.MaxAttachmentBytes {
		return zero, domain.Fail("too_large", fmt.Sprintf("A file can be at most %d MiB", domain.MaxAttachmentBytes>>20), "data")
	}
	name := domain.CleanFileName(in.Name)
	mime, err := domain.AttachmentType(name, data)
	if err != nil {
		return zero, err
	}
	sum := sha256.Sum256(data)
	// The receipt is keyed on the content's checksum, not the bytes, so a retry is cheap to recognise.
	key := struct {
		IssueID, Name, SHA string
	}{in.IssueID, name, hex.EncodeToString(sum[:])}
	return run(s, ctx, c, in.OperationID, "attachment_add", key, func(tx *sql.Tx) (domain.Attachment, *domain.Issue, error) {
		issue, err := get(ctx, tx, c, in.IssueID)
		if err != nil {
			return zero, nil, err
		}
		var count int
		var total sql.NullInt64
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM attachment WHERE issue_id=? AND detached_ms IS NULL", issue.ID).Scan(&count); err != nil {
			return zero, nil, err
		}
		if count >= domain.MaxAttachmentsPerIssue {
			return zero, nil, domain.Fail("too_many_attachments", fmt.Sprintf("An issue carries at most %d files; detach one first", domain.MaxAttachmentsPerIssue), "issueId")
		}
		if err = tx.QueryRowContext(ctx, "SELECT sum(size) FROM attachment WHERE workspace_id=?", c.WorkspaceID).Scan(&total); err != nil {
			return zero, nil, err
		}
		quota := int64(domain.MaxWorkspaceAttachments)
		if s.attachmentQuota > 0 {
			quota = s.attachmentQuota
		}
		if total.Int64+int64(len(data)) > quota {
			return zero, nil, domain.Fail("workspace_full", "This workspace holds 1 GiB of attachments, the most it keeps; nothing can be added", "data")
		}
		id := newID()
		if _, err = tx.ExecContext(ctx, "INSERT INTO attachment(id,workspace_id,issue_id,name,mime,size,sha256,data,added_by,added_ms) VALUES(?,?,?,?,?,?,?,?,?,?)",
			id, c.WorkspaceID, issue.ID, name, mime, len(data), hex.EncodeToString(sum[:]), data, c.Actor.ID, s.nowMS()); err != nil {
			return zero, nil, err
		}
		a, err := scanAttachment(tx.QueryRowContext(ctx, "SELECT "+attachmentCols+" FROM attachment WHERE id=?", id))
		return a, nil, err
	})
}

// Attachments lists an issue's files, newest last; detached ones only when asked.
func (s *Service) Attachments(ctx context.Context, c domain.Context, q domain.AttachmentQuery) ([]domain.Attachment, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	issue, err := get(ctx, tx, c, q.IssueID)
	if err != nil {
		return nil, err
	}
	where := ""
	if !q.IncludeDetached {
		where = " AND detached_ms IS NULL"
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+attachmentCols+" FROM attachment WHERE issue_id=?"+where+" ORDER BY added_ms,rowid", issue.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Attachment{}
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Attachment returns one file with its bytes, detached or not (a frozen brief may still refer to it).
func (s *Service) Attachment(ctx context.Context, c domain.Context, id string) (domain.AttachmentContent, error) {
	var out domain.AttachmentContent
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	var data []byte
	row := tx.QueryRowContext(ctx, "SELECT "+attachmentCols+",data FROM attachment WHERE id=? AND workspace_id=?", id, c.WorkspaceID)
	a, err := scanAttachment(extraRow{row, []any{&data}})
	if errors.Is(err, sql.ErrNoRows) {
		return out, domain.Fail("not_found", "Attachment not found", "id")
	}
	if err != nil {
		return out, err
	}
	// The bytes are checked against the checksum recorded when the file was added.
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != a.SHA256 {
		return out, domain.Fail("attachment_damaged", "This file no longer matches its checksum; restore a backup to recover it", "id")
	}
	out.Attachment, out.Data = a, base64.StdEncoding.EncodeToString(data)
	return out, nil
}

type extraRow struct {
	row  *sql.Row
	more []any
}

func (x extraRow) Scan(dest ...any) error { return x.row.Scan(append(dest, x.more...)...) }

// DetachAttachment takes a file off its issue. The file is kept. Only a person detaches.
func (s *Service) DetachAttachment(ctx context.Context, c domain.Context, in domain.DetachAttachment) (domain.Attachment, error) {
	var zero domain.Attachment
	if err := requireHuman(c); err != nil {
		return zero, err
	}
	reason := strings.TrimSpace(in.Reason)
	if len(reason) > domain.MaxDetachReason {
		return zero, domain.Fail("validation_failed", "A reason is at most 500 characters", "reason")
	}
	return run(s, ctx, c, in.OperationID, "attachment_detach", in, func(tx *sql.Tx) (domain.Attachment, *domain.Issue, error) {
		a, err := scanAttachment(tx.QueryRowContext(ctx, "SELECT "+attachmentCols+" FROM attachment WHERE id=? AND workspace_id=?", in.ID, c.WorkspaceID))
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil, domain.Fail("not_found", "Attachment not found", "id")
		}
		if err != nil {
			return zero, nil, err
		}
		if a.DetachedAt != nil {
			return zero, nil, domain.Fail("already_detached", "This file was already detached", "id")
		}
		if _, err = tx.ExecContext(ctx, "UPDATE attachment SET detached_ms=?,detached_by=?,detach_reason=? WHERE id=?", s.nowMS(), c.Actor.ID, reason, a.ID); err != nil {
			return zero, nil, err
		}
		a, err = scanAttachment(tx.QueryRowContext(ctx, "SELECT "+attachmentCols+" FROM attachment WHERE id=?", a.ID))
		return a, nil, err
	})
}

func validDraftKey(key string) error {
	if key == domain.DraftNew || (len(key) > 0 && len(key) <= 64 && !strings.ContainsAny(key, " /\\")) {
		return nil
	}
	return domain.Fail("validation_failed", "key is an issue id or \"new\"", "key")
}

// PutDraft keeps the caller's unsaved edit. It is overwritten by the next one and removed when the edit is saved.
func (s *Service) PutDraft(ctx context.Context, c domain.Context, in domain.PutDraft) (domain.Draft, error) {
	var out domain.Draft
	if err := validDraftKey(in.Key); err != nil {
		return out, err
	}
	raw, err := json.Marshal(in.Data)
	if err != nil || in.Data == nil {
		return out, domain.Fail("validation_failed", "data is an object", "data")
	}
	if len(raw) > domain.MaxDraftBytes {
		return out, domain.Fail("too_large", "A draft is at most 400 KiB", "data")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	if in.Key != domain.DraftNew {
		if _, err = get(ctx, tx, c, in.Key); err != nil {
			return out, err
		}
	}
	now := s.nowMS()
	if _, err = tx.ExecContext(ctx, `INSERT INTO issue_draft(workspace_id,actor_id,key,base_revision,data,updated_ms) VALUES(?,?,?,?,?,?)
 ON CONFLICT(actor_id,key) DO UPDATE SET base_revision=excluded.base_revision,data=excluded.data,updated_ms=excluded.updated_ms`, c.WorkspaceID, c.Actor.ID, in.Key, in.BaseRevision, string(raw), now); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return domain.Draft{Key: in.Key, BaseRevision: in.BaseRevision, Data: in.Data, UpdatedAt: msStamp(now)}, nil
}

// GetDraft returns the caller's kept edit for a key, or nil when there is none. Nobody reads another person's draft.
func (s *Service) GetDraft(ctx context.Context, c domain.Context, in domain.DraftKey) (*domain.Draft, error) {
	if err := validDraftKey(in.Key); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	var d domain.Draft
	var raw string
	var at int64
	err = tx.QueryRowContext(ctx, "SELECT key,base_revision,data,updated_ms FROM issue_draft WHERE workspace_id=? AND actor_id=? AND key=?", c.WorkspaceID, c.Actor.ID, in.Key).Scan(&d.Key, &d.BaseRevision, &raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.UpdatedAt = msStamp(at)
	return &d, json.Unmarshal([]byte(raw), &d.Data)
}

// DiscardDraft removes the caller's kept edit. Removing one that is not there is not an error.
func (s *Service) DiscardDraft(ctx context.Context, c domain.Context, in domain.DraftKey) (map[string]bool, error) {
	if err := validDraftKey(in.Key); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM issue_draft WHERE workspace_id=? AND actor_id=? AND key=?", c.WorkspaceID, c.Actor.ID, in.Key)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	return map[string]bool{"discarded": n > 0}, tx.Commit()
}
