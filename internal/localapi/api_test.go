package localapi

import (
	"context"
	"encoding/json"
	"github.com/tiimihq/tk/internal/domain"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceLifecycle(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("Unix socket service")
	}
	dir, e := os.MkdirTemp("", "tiimi-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	start := func() (context.CancelFunc, chan error) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- Serve(ctx, dir) }()
		return cancel, done
	}
	client := NewClient(dir)
	hello := func() Hello {
		t.Helper()
		for n := 0; n < 1000; n++ {
			raw, e := client.Call(context.Background(), Request{Protocol: 1, Method: "hello"})
			if e == nil {
				var h Hello
				if e = json.Unmarshal(raw, &h); e != nil {
					t.Fatal(e)
				}
				return h
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("service did not start")
		return Hello{}
	}
	cancel, done := start()
	defer cancel()
	h := hello()
	if e = Serve(context.Background(), dir); e == nil {
		t.Fatal("second writer allowed")
	}
	info, e := os.Stat(filepath.Join(dir, "service.sock"))
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, e)
	}
	call := func(method, input string) (json.RawMessage, error) {
		return client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: method, Input: json.RawMessage(input)})
	}
	_, e = call("issues.create", `{"operationId":"create-001","title":"Durable socket issue","creatorId":"spoof"}`)
	if e == nil {
		t.Fatal("unknown attribution accepted")
	}
	raw, e := call("issues.create", `{"operationId":"create-001","title":"Durable socket issue","description":""}`)
	if e != nil {
		t.Fatal(e)
	}
	var issue domain.Issue
	if e = json.Unmarshal(raw, &issue); e != nil {
		t.Fatal(e)
	}
	cancel()
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	cancel2, done2 := start()
	defer func() {
		cancel2()
		if e := <-done2; e != nil {
			t.Error(e)
		}
	}()
	h2 := hello()
	if h2.WorkspaceID != h.WorkspaceID || h2.Actor != h.Actor || h2.Epoch != h.Epoch {
		t.Fatal("durable identity changed across restart", h, h2)
	}
	if h2.InstanceID == h.InstanceID || h.InstanceID == "" {
		t.Fatalf("a restarted service must announce a new instance: %q %q", h.InstanceID, h2.InstanceID)
	}
	raw, e = call("issues.get", `{"id":"`+issue.ID+`"}`)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &issue); e != nil || issue.Title != "Durable socket issue" {
		t.Fatal(issue, e)
	}
	_, e = client.Call(context.Background(), Request{Protocol: 99, Method: "hello"})
	if e == nil {
		t.Fatal("protocol mismatch accepted")
	}
}
