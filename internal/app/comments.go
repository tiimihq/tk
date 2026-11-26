package app

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/tiimihq/tk/internal/domain"
)

// AddComment writes a comment on an issue and tells each mentioned teammate in their inbox (B042).
func (s *Service) AddComment(ctx context.Context, c domain.Context, in domain.AddComment) (domain.Comment, error) {
	return run(s, ctx, c, in.OperationID, "comment", in, func(tx *sql.Tx) (domain.Comment, *domain.Issue, error) {
		var zero domain.Comment
		body := strings.TrimSpace(in.Body)
		if body == "" || utf8.RuneCountInString(body) > domain.MaxCommentLen || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
			return zero, nil, domain.Fail("validation_failed", "A comment is 1–20,000 characters", "body")
		}
		if len(in.Mentions) > domain.MaxMentions {
			return zero, nil, domain.Fail("validation_failed", "Mention at most 20 teammates in one comment", "mentions")
		}
		issue, err := get(ctx, tx, c, in.IssueID)
		if err != nil {
			return zero, nil, err
		}
		mentions, seen := []string{}, map[string]bool{}
		for _, id := range in.Mentions {
			if seen[id] {
				continue
			}
			seen[id] = true
			var active int
			if tx.QueryRowContext(ctx, "SELECT active FROM actor WHERE id=? AND workspace_id=? AND kind IN ('human','agent')", id, c.WorkspaceID).Scan(&active) != nil {
				return zero, nil, domain.Fail("validation_failed", "A mention names a teammate in this workspace", "mentions")
			}
			if active == 1 && id != c.Actor.ID {
				mentions = append(mentions, id)
			}
		}
		out := domain.Comment{ID: newID(), IssueID: issue.ID, AuthorID: c.Actor.ID, Body: body, Mentions: mentions, At: now(), Origin: "native"}
		if _, err = tx.ExecContext(ctx, "INSERT INTO comment(id,workspace_id,issue_id,author_id,body,created_at,origin) VALUES(?,?,?,?,?,?,'native')", out.ID, c.WorkspaceID, out.IssueID, out.AuthorID, out.Body, out.At); err != nil {
			return zero, nil, err
		}
		for _, id := range mentions {
			if _, err = tx.ExecContext(ctx, "INSERT INTO comment_mention(comment_id,actor_id) VALUES(?,?)", out.ID, id); err != nil {
				return zero, nil, err
			}
		}
		if len(mentions) > 0 {
			excerpt := body
			if r := []rune(excerpt); len(r) > 200 {
				excerpt = string(r[:200]) + "…"
			}
			if _, err = s.raise(ctx, tx, c.WorkspaceID, notice{kind: domain.InboxMentioned, recipients: mentions, issue: &issue, subjectKind: "issue", subjectID: issue.ID,
				dedupe: out.ID, by: c.Actor.ID, summary: s.actorName(ctx, tx, c.Actor.ID) + " mentioned you on " + issue.Identifier, detail: map[string]any{"excerpt": excerpt, "commentId": out.ID}}); err != nil {
				return zero, nil, err
			}
		}
		return out, nil, nil
	})
}

// Comments lists an issue's comments, oldest first, with whom each mentioned.
func (s *Service) Comments(ctx context.Context, c domain.Context, issueID string) ([]domain.Comment, error) {
	out := []domain.Comment{}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	issue, err := get(ctx, tx, c, issueID)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,author_id,body,created_at,origin FROM comment WHERE issue_id=? ORDER BY created_at,rowid", issue.ID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		cm := domain.Comment{IssueID: issue.ID, Mentions: []string{}}
		if err = rows.Scan(&cm.ID, &cm.AuthorID, &cm.Body, &cm.At, &cm.Origin); err != nil {
			rows.Close()
			return out, err
		}
		out = append(out, cm)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	for n := range out {
		mr, err := tx.QueryContext(ctx, "SELECT actor_id FROM comment_mention WHERE comment_id=? ORDER BY rowid", out[n].ID)
		if err != nil {
			return out, err
		}
		for mr.Next() {
			var id string
			if err = mr.Scan(&id); err != nil {
				mr.Close()
				return out, err
			}
			out[n].Mentions = append(out[n].Mentions, id)
		}
		mr.Close()
	}
	return out, nil
}
