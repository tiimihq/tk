package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/tiimihq/tk/internal/domain"
)

// Search index freshness and saved views (B016).

// SearchStatus says whether the text index covers every issue as it is now. The index is kept by database triggers
// in the same transaction as every change, so it is current unless the database was edited around Tiimi or damaged;
// this check is how a person finds out, and SearchRebuild is how they fix it.
func (s *Service) SearchStatus(ctx context.Context, c domain.Context) (domain.IndexStatus, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.IndexStatus{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.IndexStatus{}, err
	}
	return s.indexStatus(ctx, tx, c)
}

func (s *Service) indexStatus(ctx context.Context, tx *sql.Tx, c domain.Context) (domain.IndexStatus, error) {
	st := domain.IndexStatus{CheckedAt: msStamp(s.nowMS())}
	// One pass over each table, comparing fingerprints of the indexed text. The index's id column is not indexed (an
	// FTS5 column cannot be), so a lookup per issue would scan the whole index for each one.
	fp := func(title, description string) [32]byte { return sha256.Sum256([]byte(title + "\x00" + description)) }
	want := map[string][32]byte{}
	rows, err := tx.QueryContext(ctx, "SELECT id,title,description FROM issue WHERE workspace_id=?", c.WorkspaceID)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id, title, description string
		if err = rows.Scan(&id, &title, &description); err != nil {
			rows.Close()
			return st, err
		}
		want[id] = fp(title, description)
	}
	if err = rows.Close(); err != nil {
		return st, err
	}
	st.Issues = len(want)
	seen := map[string]bool{}
	// One database holds one workspace, so an entry for no issue here is a leftover.
	rows, err = tx.QueryContext(ctx, "SELECT id,title,description FROM issue_fts")
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id, title, description sql.NullString
		if err = rows.Scan(&id, &title, &description); err != nil {
			rows.Close()
			return st, err
		}
		w, ok := want[id.String]
		switch {
		case !ok:
			st.Orphaned++
		case seen[id.String]:
			st.Outdated++ // a second entry for the same issue
		default:
			seen[id.String] = true
			st.Indexed++
			if fp(title.String, description.String) != w {
				st.Outdated++
			}
		}
	}
	if err = rows.Close(); err != nil {
		return st, err
	}
	st.Missing = st.Issues - len(seen)
	st.Current = st.Missing == 0 && st.Orphaned == 0 && st.Outdated == 0 && st.Indexed == st.Issues
	return st, nil
}

// SearchRebuild rebuilds the text index from the issues themselves, in one transaction. Only a person does this.
func (s *Service) SearchRebuild(ctx context.Context, c domain.Context) (domain.IndexStatus, error) {
	if err := requireHuman(c); err != nil {
		return domain.IndexStatus{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.IndexStatus{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.IndexStatus{}, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM issue_fts"); err != nil {
		return domain.IndexStatus{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO issue_fts(id,title,description) SELECT id,title,description FROM issue"); err != nil {
		return domain.IndexStatus{}, err
	}
	st, err := s.indexStatus(ctx, tx, c)
	if err != nil {
		return st, err
	}
	return st, tx.Commit()
}

const viewCols = "id,name,query,created_by,created_ms,updated_ms,revision"

func scanView(row scanner) (domain.SavedView, error) {
	var v domain.SavedView
	var raw string
	var created, updated int64
	if err := row.Scan(&v.ID, &v.Name, &raw, &v.CreatedBy, &created, &updated, &v.Revision); err != nil {
		return v, err
	}
	v.CreatedAt, v.UpdatedAt = msStamp(created), msStamp(updated)
	return v, json.Unmarshal([]byte(raw), &v.Query)
}

// Views lists the workspace's saved views by name. Anyone who can search can use them.
func (s *Service) Views(ctx context.Context, c domain.Context) ([]domain.SavedView, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+viewCols+" FROM saved_view WHERE workspace_id=? ORDER BY lower(name),id", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SavedView{}
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func checkView(name string, q domain.Query) (string, domain.Query, error) {
	n, err := domain.ValidViewName(name)
	if err != nil {
		return "", q, err
	}
	q = domain.ViewQuery(q)
	return n, q, domain.ValidateQuery(q)
}

func viewNameTaken(ctx context.Context, tx *sql.Tx, workspaceID, name, except string) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM saved_view WHERE workspace_id=? AND lower(name)=lower(?) AND id<>?", workspaceID, name, except).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return domain.Fail("name_taken", "A view called "+name+" already exists", "name")
	}
	return nil
}

func (s *Service) CreateView(ctx context.Context, c domain.Context, in domain.CreateView) (domain.SavedView, error) {
	if err := requireHuman(c); err != nil {
		return domain.SavedView{}, err
	}
	name, q, err := checkView(in.Name, in.Query)
	if err != nil {
		return domain.SavedView{}, err
	}
	return run(s, ctx, c, in.OperationID, "view_create", in, func(tx *sql.Tx) (domain.SavedView, *domain.Issue, error) {
		var zero domain.SavedView
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM saved_view WHERE workspace_id=?", c.WorkspaceID).Scan(&count); err != nil {
			return zero, nil, err
		}
		if count >= domain.MaxViews {
			return zero, nil, domain.Fail("too_many_views", "A workspace keeps at most 100 saved views; delete one you no longer use", "name")
		}
		if err := viewNameTaken(ctx, tx, c.WorkspaceID, name, ""); err != nil {
			return zero, nil, err
		}
		raw, _ := json.Marshal(q)
		id, now := newID(), s.nowMS()
		if _, err := tx.ExecContext(ctx, "INSERT INTO saved_view("+viewCols+",workspace_id) VALUES(?,?,?,?,?,?,1,?)", id, name, string(raw), c.Actor.ID, now, now, c.WorkspaceID); err != nil {
			return zero, nil, err
		}
		v, err := scanView(tx.QueryRowContext(ctx, "SELECT "+viewCols+" FROM saved_view WHERE id=?", id))
		return v, nil, err
	})
}

func loadView(ctx context.Context, tx *sql.Tx, workspaceID, id string, expected int64) (domain.SavedView, error) {
	v, err := scanView(tx.QueryRowContext(ctx, "SELECT "+viewCols+" FROM saved_view WHERE workspace_id=? AND id=?", workspaceID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return v, domain.Fail("not_found", "View not found", "id")
	}
	if err == nil && v.Revision != expected {
		return v, domain.FailWith("revision_conflict", "Someone changed this view; reload it", "expectedRevision", map[string]any{"currentRevision": v.Revision})
	}
	return v, err
}

func (s *Service) UpdateView(ctx context.Context, c domain.Context, in domain.UpdateView) (domain.SavedView, error) {
	if err := requireHuman(c); err != nil {
		return domain.SavedView{}, err
	}
	return run(s, ctx, c, in.OperationID, "view_update", in, func(tx *sql.Tx) (domain.SavedView, *domain.Issue, error) {
		var zero domain.SavedView
		v, err := loadView(ctx, tx, c.WorkspaceID, in.ID, in.ExpectedRevision)
		if err != nil {
			return zero, nil, err
		}
		name, q := v.Name, v.Query
		if in.Name != nil {
			name = *in.Name
		}
		if in.Query != nil {
			q = *in.Query
		}
		if name, q, err = checkView(name, q); err != nil {
			return zero, nil, err
		}
		if err = viewNameTaken(ctx, tx, c.WorkspaceID, name, v.ID); err != nil {
			return zero, nil, err
		}
		raw, _ := json.Marshal(q)
		if _, err = tx.ExecContext(ctx, "UPDATE saved_view SET name=?,query=?,updated_ms=?,revision=revision+1 WHERE id=?", name, string(raw), s.nowMS(), v.ID); err != nil {
			return zero, nil, err
		}
		v, err = scanView(tx.QueryRowContext(ctx, "SELECT "+viewCols+" FROM saved_view WHERE id=?", v.ID))
		return v, nil, err
	})
}

// DeleteView removes a saved view. A view holds a search, not work, so nothing is lost: the issues are untouched.
func (s *Service) DeleteView(ctx context.Context, c domain.Context, in domain.ViewRef) (domain.SavedView, error) {
	if err := requireHuman(c); err != nil {
		return domain.SavedView{}, err
	}
	return run(s, ctx, c, in.OperationID, "view_delete", in, func(tx *sql.Tx) (domain.SavedView, *domain.Issue, error) {
		v, err := loadView(ctx, tx, c.WorkspaceID, in.ID, in.ExpectedRevision)
		if err != nil {
			return domain.SavedView{}, nil, err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM saved_view WHERE id=?", v.ID)
		return v, nil, err
	})
}
