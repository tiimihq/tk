package app

import (
	"context"
	"database/sql"

	"github.com/tiimihq/tk/internal/domain"
)

// Workspace says which workspace this service holds and what it is called.
func (s *Service) Workspace(ctx context.Context, c domain.Context) (domain.WorkspaceInfo, error) {
	var out domain.WorkspaceInfo
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id,name FROM workspace WHERE id=?", c.WorkspaceID).Scan(&out.ID, &out.Name)
	return out, err
}

// RenameWorkspace sets the workspace's name. Only a person names a workspace.
func (s *Service) RenameWorkspace(ctx context.Context, c domain.Context, in domain.RenameWorkspace) (domain.WorkspaceInfo, error) {
	if err := requireHuman(c); err != nil {
		return domain.WorkspaceInfo{}, err
	}
	name, err := domain.ValidWorkspaceName(in.Name)
	if err != nil {
		return domain.WorkspaceInfo{}, err
	}
	return run(s, ctx, c, in.OperationID, "workspace_rename", in, func(tx *sql.Tx) (domain.WorkspaceInfo, *domain.Issue, error) {
		if _, err := tx.ExecContext(ctx, "UPDATE workspace SET name=? WHERE id=?", name, c.WorkspaceID); err != nil {
			return domain.WorkspaceInfo{}, nil, err
		}
		return domain.WorkspaceInfo{ID: c.WorkspaceID, Name: name}, nil, nil
	})
}
