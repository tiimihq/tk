package localapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/backup"
)

// RestoreOffline previews (apply=false) or performs (apply=true) a restore into the workspace
// directory dir. Applying requires the service to be stopped: it takes the same exclusive lock
// the service holds, so a running service refuses it and the single-writer rule is never broken.
func RestoreOffline(ctx context.Context, dir, src string, apply bool) (any, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("the workspace directory must be an absolute path")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a workspace directory", dir)
	}
	if !apply {
		return backup.PreviewRestore(dir, src)
	}
	unlock, err := lock(filepath.Join(dir, "service.lock"))
	if err != nil {
		return nil, fmt.Errorf("the Tiimi service is running for this workspace; stop it first (tk tiimi stop %s), then restore: %w", dir, err)
	}
	defer unlock()
	if _, err = backup.RecoverInterrupted(dir); err != nil {
		return nil, err
	}
	return backup.Restore(ctx, dir, src, Version, app.FinalizeRestore)
}
