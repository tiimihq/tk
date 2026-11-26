package localapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

// SafeAppearance starts the service in recovery mode (see app.SetSafeAppearance). The command line sets it.
var SafeAppearance bool

// ResetAppearance puts the workspace's appearance back on the built-in Notebook. With the service stopped it
// writes the database directly and loads no theme at all; with the service running it asks it to reset,
// because the service owns the database then. It reports which of the two it did.
func ResetAppearance(ctx context.Context, dir string) (people int, viaService bool, err error) {
	if !filepath.IsAbs(dir) {
		return 0, false, errors.New("the workspace directory must be an absolute path")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return 0, false, fmt.Errorf("%s is not a workspace directory", dir)
	}
	db := filepath.Join(dir, "workspace.db")
	if _, err = os.Stat(db); err != nil {
		return 0, false, fmt.Errorf("there is no workspace database in %s", dir)
	}
	unlock, lerr := lock(filepath.Join(dir, "service.lock"))
	if lerr != nil {
		n, err := resetViaService(ctx, dir)
		return n, true, err
	}
	defer unlock()
	if _, err = os.Stat(db); err != nil {
		return 0, false, err
	}
	conn, err := sqlite.Open(db)
	if err != nil {
		return 0, false, err
	}
	defer conn.Close()
	n, err := app.ResetAppearance(ctx, conn, time.Now().UnixMilli())
	return n, false, err
}

func resetViaService(ctx context.Context, dir string) (int, error) {
	client := NewClient(dir)
	hello, err := client.Call(ctx, Request{Protocol: domain.Protocol, Method: "hello"})
	if err != nil {
		return 0, fmt.Errorf("the service is running for this workspace but did not answer: %w", err)
	}
	var id Hello
	if err = json.Unmarshal(hello, &id); err != nil {
		return 0, err
	}
	var b [8]byte
	if _, err = rand.Read(b[:]); err != nil {
		return 0, err
	}
	raw, _ := json.Marshal(map[string]string{"operationId": "cli-reset-" + hex.EncodeToString(b[:])})
	if _, err = client.Call(ctx, Request{Protocol: domain.Protocol, WorkspaceID: id.WorkspaceID, Method: "themes.reset", Input: raw}); err != nil {
		return 0, err
	}
	return 1, nil
}
