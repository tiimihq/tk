package localapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
)

func TestOfflineRestoreNeedsAStoppedServiceAndRotatesTheEpoch(t *testing.T) {
	dir := shortDir(t)
	ctx := context.Background()
	stop := startService(t, dir)
	client := NewClient(dir)
	var h1 Hello
	rawCall(t, client, "", "hello", "", &h1)
	call := func(method, input string, out any) error {
		return rawCall(t, client, h1.WorkspaceID, method, input, out)
	}

	if err := call("issues.create", `{"operationId":"rs-create-001","title":"kept"}`, nil); err != nil {
		t.Fatal(err)
	}
	var entry backup.Entry
	if err := call("backup.create", `{}`, &entry); err != nil || !entry.Verified || !entry.ChecksumVerified || entry.Counts["issue"] != 1 {
		t.Fatalf("%+v %v", entry, err)
	}
	if err := call("issues.create", `{"operationId":"rs-create-002","title":"created after the backup"}`, nil); err != nil {
		t.Fatal(err)
	}
	var listed []backup.Entry
	if err := call("backup.list", `{}`, &listed); err != nil || len(listed) != 1 || listed[0].ID != entry.ID {
		t.Fatalf("%+v %v", listed, err)
	}
	var verified backup.Entry
	if err := call("backup.verify", `{"id":"`+entry.ID+`"}`, &verified); err != nil || !verified.Verified {
		t.Fatalf("%+v %v", verified, err)
	}
	var export struct{ Path string }
	if err := call("export.create", `{}`, &export); err != nil || export.Path == "" {
		t.Fatalf("%+v %v", export, err)
	}

	// Previewing is safe while the service runs and reports what would be lost...
	pv, err := RestoreOffline(ctx, dir, entry.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := pv.(backup.Preview); !ok || !p.Restorable || p.IssuesOnlyInCurrent != 1 {
		t.Fatalf("%+v", pv)
	}
	// ...but applying is refused: the service owns the database.
	if _, err = RestoreOffline(ctx, dir, entry.ID, true); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("restore while the service runs: %v", err)
	}
	var count domain.Results
	call("issues.search", `{"text":"","limit":10,"offset":0}`, &count)
	if len(count.Issues) != 2 {
		t.Fatal("a refused restore changed the data")
	}

	stop() // the service lock is released
	if _, err = RestoreOffline(ctx, dir, entry.ID, true); err != nil {
		t.Fatal(err)
	}

	defer startService(t, dir)()
	var h2 Hello
	rawCall(t, NewClient(dir), "", "hello", "", &h2)
	if h2.WorkspaceID != h1.WorkspaceID || h2.Epoch == h1.Epoch {
		t.Fatalf("the restart after a restore must announce a new epoch: %s -> %s", h1.Epoch, h2.Epoch)
	}
	call2 := func(method, input string, out any) error {
		return rawCall(t, NewClient(dir), h2.WorkspaceID, method, input, out)
	}
	count = domain.Results{}
	if err = call2("issues.search", `{"text":"","limit":10,"offset":0}`, &count); err != nil || len(count.Issues) != 1 || count.Issues[0].Title != "kept" {
		t.Fatalf("%+v %v", count, err)
	}
	// A client still holding the old epoch is told to reload, not silently fed wrong changes.
	err = call2("changes.wait", `{"after":"1","epoch":"`+h1.Epoch+`","timeoutMs":0}`, nil)
	if de := new(domain.Error); !errors.As(err, &de) || de.Code != "cursor_reset" {
		t.Fatalf("%v", err)
	}
	var after []backup.Entry
	call2("backup.list", `{}`, &after)
	kinds := map[string]int{}
	for _, e := range after {
		kinds[e.Kind]++
	}
	if kinds[backup.KindPreRestore] != 1 || kinds[backup.KindManual] != 1 {
		t.Fatalf("the replaced data must be kept as a pre-restore backup: %v", kinds)
	}
}

// A crash between moving the old database aside and putting the new one in place must not
// leave the user looking at a brand-new empty workspace.
func TestServeCompletesAnInterruptedRestoreAtStartup(t *testing.T) {
	src := shortDir(t)
	stop := startService(t, src)
	client := NewClient(src)
	var h Hello
	rawCall(t, client, "", "hello", "", &h)
	if err := rawCall(t, client, h.WorkspaceID, "issues.create", `{"operationId":"cr-create-001","title":"precious"}`, nil); err != nil {
		t.Fatal(err)
	}
	var entry backup.Entry
	if err := rawCall(t, client, h.WorkspaceID, "backup.create", `{}`, &entry); err != nil {
		t.Fatal(err)
	}
	stop()

	// The state after the crash: the finished replacement is waiting, there is no live database.
	dir := shortDir(t)
	candidate, _ := os.ReadFile(entry.Path)
	if err := os.WriteFile(filepath.Join(dir, "workspace.db.restoring"), candidate, 0o600); err != nil {
		t.Fatal(err)
	}
	defer startService(t, dir)()
	var got Hello
	rawCall(t, NewClient(dir), "", "hello", "", &got)
	if got.WorkspaceID != h.WorkspaceID {
		t.Fatalf("the service started a new empty workspace (%s) instead of finishing the restore (%s)", got.WorkspaceID, h.WorkspaceID)
	}
	var res domain.Results
	rawCall(t, NewClient(dir), got.WorkspaceID, "issues.search", `{"text":"precious","limit":5,"offset":0}`, &res)
	if len(res.Issues) != 1 {
		t.Fatalf("%+v", res)
	}
}
