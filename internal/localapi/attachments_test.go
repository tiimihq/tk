package localapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
)

func TestAFileTravelsOverTheWireAndSurvivesABackupAndARestore(t *testing.T) {
	dir := shortDir(t)
	ctx := context.Background()
	stop := startService(t, dir)
	client := NewClient(dir)
	var h Hello
	rawCall(t, client, "", "hello", "", &h)
	call := func(method, input string, out any) error {
		return rawCall(t, client, h.WorkspaceID, method, input, out)
	}
	var issue domain.Issue
	if err := call("issues.create", `{"operationId":"att-create-0001","title":"Has a large file"}`, &issue); err != nil {
		t.Fatal(err)
	}
	// A 6 MiB file is far over the ordinary request limit; attaching it is allowed because it is a file.
	data := bytes.Repeat([]byte("a line of a long log\n"), 6<<20/21)
	var a domain.Attachment
	if err := call("attachments.add", `{"operationId":"att-add-00001","issueId":"`+issue.ID+`","name":"build.log","data":"`+base64.StdEncoding.EncodeToString(data)+`"}`, &a); err != nil || a.Mime != "text/plain" || a.Size != int64(len(data)) {
		t.Fatalf("%+v %v", a, err)
	}
	// A request bigger than an attachment can be is refused before it is read in full.
	huge := strings.Repeat("A", domain.MaxAttachmentRequestSize+10)
	if err := call("attachments.add", `{"operationId":"att-add-00002","issueId":"`+issue.ID+`","name":"x.txt","data":"`+huge+`"}`, nil); err == nil {
		t.Fatal("an oversized request was accepted")
	}
	// Other methods keep the small limit.
	if err := call("issues.update", `{"operationId":"att-upd-00001","id":"`+issue.ID+`","expectedRevision":"1","description":"`+strings.Repeat("x", 200<<10)+`"}`, nil); err == nil || !strings.Contains(err.Error(), "request") {
		t.Fatalf("%v", err)
	}
	var entry backup.Entry
	if err := call("backup.create", `{}`, &entry); err != nil || !entry.Verified {
		t.Fatalf("%+v %v", entry, err)
	}
	// Detached after the backup; the restore brings back the file as it was then.
	if err := call("attachments.detach", `{"operationId":"att-det-00001","id":"`+a.ID+`"}`, nil); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := RestoreOffline(ctx, dir, entry.ID, true); err != nil {
		t.Fatal(err)
	}
	defer startService(t, dir)()
	var h2 Hello
	rawCall(t, NewClient(dir), "", "hello", "", &h2)
	var got domain.AttachmentContent
	if err := rawCall(t, NewClient(dir), h2.WorkspaceID, "attachments.get", `{"id":"`+a.ID+`"}`, &got); err != nil {
		t.Fatal(err)
	}
	back, _ := base64.StdEncoding.DecodeString(got.Data)
	if !bytes.Equal(back, data) || got.SHA256 != a.SHA256 || got.DetachedAt != nil {
		t.Fatalf("the restored file is not the one backed up: %d bytes, detached %v", len(back), got.DetachedAt)
	}
}

func TestAgentsReadFilesAttachWithUpdateAndHaveNoDrafts(t *testing.T) {
	h := newHarness(t)
	reader := h.credential(h.newAgent("Reader"), `,"scopes":["issues:read"]`).Secret
	writer := h.credential(h.newAgent("Writer"), "").Secret
	var issue domain.Issue
	if err := h.asPerson("issues.create", `{"operationId":"att-create-0002","title":"Files"}`, &issue); err != nil {
		t.Fatal(err)
	}
	file := `{"operationId":"att-add-00003","issueId":"` + issue.ID + `","name":"notes.txt","data":"` + base64.StdEncoding.EncodeToString([]byte("hello")) + `"}`
	if err := h.asAgent(reader, "attachments.add", file, nil); errCode(err) != "scope_denied" {
		t.Fatalf("%v", err)
	}
	var a domain.Attachment
	if err := h.asAgent(writer, "attachments.add", file, &a); err != nil || a.Name != "notes.txt" {
		t.Fatalf("%+v %v", a, err)
	}
	var list []domain.Attachment
	if err := h.asAgent(reader, "attachments.list", `{"issueId":"`+issue.ID+`"}`, &list); err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if err := h.asAgent(writer, "attachments.detach", `{"operationId":"att-det-00002","id":"`+a.ID+`"}`, nil); err == nil {
		t.Fatal("an agent detached a file")
	}
	for _, m := range []string{"drafts.get", "drafts.put", "drafts.discard"} {
		if err := h.asAgent(writer, m, `{"key":"new","data":{}}`, nil); err == nil {
			t.Fatalf("%s: an agent has drafts", m)
		}
	}
	// A person's draft is larger than an ordinary request may be, and is accepted.
	if err := h.asPerson("drafts.put", `{"key":"new","baseRevision":"0","data":{"description":"`+strings.Repeat("d", 300<<10)+`"}}`, nil); err != nil {
		t.Fatal(err)
	}
}
