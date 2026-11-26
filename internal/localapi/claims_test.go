package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

func startService(t *testing.T, dir string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, dir) }()
	for i := 0; i < 300; i++ {
		if _, err := NewClient(dir).Call(ctx, Request{Protocol: 1, Method: "hello"}); err == nil {
			return func() { cancel(); <-done }
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	t.Fatal("service did not start")
	return nil
}

// A person starting their own work uses the same claim path as an agent. This checks the wire
// shapes (generations and revisions are strings) and the full cycle through the real socket.
func TestClaimCycleOverTheSocket(t *testing.T) {
	dir := shortDir(t)
	defer startService(t, dir)()
	client := NewClient(dir)
	var h Hello
	rawCall(t, client, "", "hello", "", &h)
	call := func(method, input string, out any) error {
		return rawCall(t, client, h.WorkspaceID, method, input, out)
	}
	me := h.Actor.ID

	var issue domain.Issue
	if err := call("issues.create", `{"operationId":"sock-create-1","title":"Start my own work","type":"task","priority":"high"}`, &issue); err != nil {
		t.Fatal(err)
	}
	if err := call("issues.update", `{"operationId":"sock-update-1","id":"`+issue.ID+`","expectedRevision":"1","description":"Do it","ownerId":"`+me+`","executorId":"`+me+`","acceptance":["Done"],"storyPoints":3}`, &issue); err != nil {
		t.Fatal(err)
	}
	if err := call("issues.transition", `{"operationId":"sock-ready-01","id":"`+issue.ID+`","expectedRevision":"`+itoa(issue.Revision)+`","to":"ready"}`, &issue); err != nil {
		t.Fatal(err)
	}
	var claimed domain.ClaimResult
	if err := call("issues.claim", `{"operationId":"sock-claim-01","id":"`+issue.Identifier+`","leaseSeconds":60}`, &claimed); err != nil {
		t.Fatal(err)
	}
	if claimed.Claim.Generation != 1 || claimed.Issue.Status != "in_progress" || claimed.Claim.LeaseSeconds != 60 {
		t.Fatalf("%+v", claimed)
	}
	// The wire carries the fencing token as a string, like revisions and cursors.
	var raw map[string]map[string]any
	rc, _ := client.Call(context.Background(), Request{Protocol: 1, WorkspaceID: h.WorkspaceID, Method: "issues.claims", Input: json.RawMessage(`{"id":"` + issue.ID + `"}`)})
	var list []map[string]any
	json.Unmarshal(rc, &list)
	if len(list) != 1 || list[0]["generation"] != "1" || list[0]["state"] != "active" {
		t.Fatalf("%v %v", list, raw)
	}
	token := `"id":"` + issue.ID + `","claimId":"` + claimed.Claim.ID + `","generation":"1"`
	var beat domain.Claim
	if err := call("issues.heartbeat", `{`+token+`}`, &beat); err != nil || beat.ID != claimed.Claim.ID {
		t.Fatalf("%+v %v", beat, err)
	}
	if err := call("issues.heartbeat", `{"id":"`+issue.ID+`","claimId":"`+claimed.Claim.ID+`","generation":"9"}`, nil); err == nil {
		t.Fatal("a wrong generation was accepted")
	} else if de := new(domain.Error); !errors.As(err, &de) || de.Code != "stale_claim" {
		t.Fatalf("%v", err)
	}
	var released domain.Issue
	if err := call("issues.release", `{"operationId":"sock-release-1",`+token+`,"reason":"pausing"}`, &released); err != nil || released.Status != "ready" {
		t.Fatalf("%+v %v", released, err)
	}
	var next domain.ClaimResult
	if err := call("issues.claim_next", `{"operationId":"sock-next-001"}`, &next); err != nil || next.Claim.Generation != 2 {
		t.Fatalf("%+v %v", next, err)
	}
	// Unknown fields still fail closed on the new methods.
	if err := call("issues.claim", `{"operationId":"sock-claim-02","id":"x","holderId":"someone-else"}`, nil); err == nil {
		t.Fatal("an unknown field was accepted: the holder must come from the connection, never the body")
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

// A lease that lapsed while the service was down is recovered when a new service starts.
func TestStartupRecoversClaimsThatLapsedWhileDown(t *testing.T) {
	dir := shortDir(t)
	ctx := context.Background()

	db, err := sqlite.Open(filepath.Join(dir, "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := app.New(db)
	person, err := s.Bootstrap()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO actor(id,workspace_id,kind) VALUES('agent-1',?,'agent')", person.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	agent := domain.Context{WorkspaceID: person.WorkspaceID, Actor: domain.Actor{ID: "agent-1", Kind: "agent"}}
	i, err := s.Create(ctx, person, domain.Create{OperationID: "recover-create-1", Title: "Interrupted work", Priority: "high"})
	if err != nil {
		t.Fatal(err)
	}
	str := func(v string) *string { return &v }
	i, err = s.Update(ctx, person, domain.Update{OperationID: "recover-edit-001", ID: i.ID, ExpectedRevision: i.Revision, Description: str("Outcome"),
		OwnerID: str(person.Actor.ID), ExecutorID: str("agent-1"), Acceptance: &[]string{"Done"}, Context: str("ctx"), ValidationPlan: str("plan"), ExecutionPolicy: str("review-gated")})
	if err != nil {
		t.Fatal(err)
	}
	if i, err = s.Transition(ctx, person, domain.Transition{OperationID: "recover-ready-01", ID: i.ID, ExpectedRevision: i.Revision, To: "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Claim(ctx, agent, domain.ClaimRequest{OperationID: "recover-claim-01", ID: i.ID}); err != nil {
		t.Fatal(err)
	}
	// The service "goes down" and the lease lapses while it is away.
	if _, err = db.Exec("UPDATE claim SET expires_ms=1"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	defer startService(t, dir)()
	client := NewClient(dir)
	var got domain.Issue
	for n := 0; n < 300; n++ {
		rawCall(t, client, person.WorkspaceID, "issues.get", `{"id":"`+i.ID+`"}`, &got)
		if got.Status == "ready" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got.Status != "ready" {
		t.Fatalf("the lapsed claim was not recovered at startup: status %q", got.Status)
	}
	var claims []domain.Claim
	rawCall(t, client, person.WorkspaceID, "issues.claims", `{"id":"`+i.ID+`"}`, &claims)
	if len(claims) != 1 || claims[0].State != "expired" {
		t.Fatalf("%+v", claims)
	}
	if _, err := os.Stat(filepath.Join(dir, "service.sock")); err != nil {
		t.Fatal(err)
	}
}
