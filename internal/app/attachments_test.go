package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

var tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func (e *claimEnv) attach(who domain.Context, issueID, name string, data []byte) (domain.Attachment, error) {
	return e.s.AddAttachment(bg, who, domain.AddAttachment{OperationID: op(), IssueID: issueID, Name: name, Data: base64.StdEncoding.EncodeToString(data)})
}

func TestAFileIsCheckedByContentKeptWithItsChecksumAndReadBack(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Crash on save")
	a, err := e.attach(e.person, i.Identifier, "../../screenshot.png", tinyPNG)
	sum := sha256.Sum256(tinyPNG)
	if err != nil || a.Name != "screenshot.png" || a.Mime != "image/png" || a.Size != int64(len(tinyPNG)) || a.SHA256 != hex.EncodeToString(sum[:]) || a.IssueID != i.ID || a.AddedBy != e.person.Actor.ID {
		t.Fatalf("%+v %v", a, err)
	}
	got, err := e.s.Attachment(bg, e.a1, a.ID)
	if err != nil || got.Data != base64.StdEncoding.EncodeToString(tinyPNG) || got.Name != "screenshot.png" {
		t.Fatalf("an agent reads it back byte for byte: %v", err)
	}
	// An agent that may update issues may attach; the type is decided by the content, whatever the name says.
	if _, err = e.attach(e.a1, i.ID, "log.png", []byte("not an image")); codeOf(t, err) != "mismatched_attachment" {
		t.Fatalf("%v", err)
	}
	if _, err = e.attach(e.a1, i.ID, "page.html", []byte("<html><script>x</script></html>")); codeOf(t, err) != "unsupported_attachment" {
		t.Fatalf("%v", err)
	}
	if _, err = e.attach(e.a1, i.ID, "run.log", []byte("tests passed\n")); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.AddAttachment(bg, e.person, domain.AddAttachment{OperationID: op(), IssueID: i.ID, Name: "x.txt", Data: "not base64!"}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.attach(e.person, "TI-999", "x.txt", []byte("x")); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	big := make([]byte, domain.MaxAttachmentBytes+1)
	if _, err = e.attach(e.person, i.ID, "big.txt", big); codeOf(t, err) != "too_large" {
		t.Fatalf("%v", err)
	}
	list, err := e.s.Attachments(bg, e.a1, domain.AttachmentQuery{IssueID: i.Identifier})
	if err != nil || len(list) != 2 || list[0].Name != "screenshot.png" || list[1].Name != "run.log" {
		t.Fatalf("%+v %v", list, err)
	}
	// The same operation sent again is the same file, once.
	opID := op()
	in := domain.AddAttachment{OperationID: opID, IssueID: i.ID, Name: "same.txt", Data: base64.StdEncoding.EncodeToString([]byte("once"))}
	a1, _ := e.s.AddAttachment(bg, e.person, in)
	a2, err := e.s.AddAttachment(bg, e.person, in)
	if err != nil || a1.ID != a2.ID {
		t.Fatalf("%v %v %v", a1.ID, a2.ID, err)
	}
	// Bytes that no longer match their checksum are refused, never served as the file.
	if _, err = e.db.Exec("DROP TRIGGER attachment_immutable"); err != nil {
		t.Fatal(err)
	}
	damaged := append([]byte(nil), tinyPNG...)
	damaged[len(damaged)-1] ^= 0xff
	if _, err = e.db.Exec("UPDATE attachment SET data=? WHERE id=?", damaged, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = e.s.Attachment(bg, e.person, a.ID); codeOf(t, err) != "attachment_damaged" {
		t.Fatalf("%v", err)
	}
}

func TestDetachingKeepsTheFileAndTheDatabaseKeepsItUnchanged(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Has files")
	a, _ := e.attach(e.person, i.ID, "notes.md", []byte("# Notes\n"))
	if _, err := e.s.DetachAttachment(bg, e.a1, domain.DetachAttachment{OperationID: op(), ID: a.ID}); codeOf(t, err) != "permission_denied" {
		t.Fatalf("only a person detaches: %v", err)
	}
	d, err := e.s.DetachAttachment(bg, e.person, domain.DetachAttachment{OperationID: op(), ID: a.ID, Reason: "  wrong file  "})
	if err != nil || d.DetachedAt == nil || *d.DetachedBy != e.person.Actor.ID || d.DetachReason != "wrong file" {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err = e.s.DetachAttachment(bg, e.person, domain.DetachAttachment{OperationID: op(), ID: a.ID}); codeOf(t, err) != "already_detached" {
		t.Fatalf("%v", err)
	}
	if l, _ := e.s.Attachments(bg, e.person, domain.AttachmentQuery{IssueID: i.ID}); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	if l, _ := e.s.Attachments(bg, e.person, domain.AttachmentQuery{IssueID: i.ID, IncludeDetached: true}); len(l) != 1 {
		t.Fatalf("%+v", l)
	}
	// Still readable: a frozen brief may refer to it.
	if got, err := e.s.Attachment(bg, e.person, a.ID); err != nil || got.DetachedAt == nil {
		t.Fatalf("%v", err)
	}
	// The database itself refuses changing or deleting a file, or detaching it twice.
	for _, q := range []string{"DELETE FROM attachment", "UPDATE attachment SET name='other.md'", "UPDATE attachment SET data=x'00'", "UPDATE attachment SET detach_reason='rewritten'"} {
		if _, err := e.db.Exec(q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
}

func TestAnIssueAndAWorkspaceHoldBoundedFiles(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Many files")
	for n := 0; n < domain.MaxAttachmentsPerIssue; n++ {
		if _, err := e.attach(e.person, i.ID, "f.txt", []byte{byte('a' + n%26)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.attach(e.person, i.ID, "one-more.txt", []byte("x")); codeOf(t, err) != "too_many_attachments" {
		t.Fatalf("%v", err)
	}
	// Detaching makes room on the issue.
	l, _ := e.s.Attachments(bg, e.person, domain.AttachmentQuery{IssueID: i.ID})
	e.s.DetachAttachment(bg, e.person, domain.DetachAttachment{OperationID: op(), ID: l[0].ID})
	if _, err := e.attach(e.person, i.ID, "one-more.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	// The workspace's total is bounded too; detached files count, since they are kept.
	var total int64
	e.db.QueryRow("SELECT sum(size) FROM attachment").Scan(&total)
	e.s.attachmentQuota = total + 1
	other := newIssue(t, e.s, e.person, "Another")
	if _, err := e.attach(e.person, other.ID, "x.txt", []byte("x")); err != nil {
		t.Fatalf("one byte fits: %v", err)
	}
	if _, err := e.attach(e.person, other.ID, "x.txt", []byte("x")); codeOf(t, err) != "workspace_full" {
		t.Fatalf("%v", err)
	}
}

func TestTheExportWritesEachFileBesideItAndNeverOutsideItsFolder(t *testing.T) {
	e := newClaimEnv(t)
	e.s.SetDataDir(t.TempDir())
	i := newIssue(t, e.s, e.person, "Exported")
	a, _ := e.attach(e.person, i.ID, "shot.png", tinyPNG)
	b, _ := e.attach(e.person, i.ID, "notes.txt", []byte("hello"))
	e.s.DetachAttachment(bg, e.person, domain.DetachAttachment{OperationID: op(), ID: b.ID})
	e.s.PutDraft(bg, e.person, domain.PutDraft{Key: i.ID, BaseRevision: 1, Data: map[string]any{"secret": "unsaved"}})
	res, err := e.s.Export(bg, e.person)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Attachments []map[string]any `json:"attachments"`
	}
	raw, _ := os.ReadFile(res.Path)
	json.Unmarshal(raw, &doc)
	if len(doc.Attachments) != 2 || res.Counts["attachments"] != 2 {
		t.Fatalf("detached files are exported too: %+v", doc.Attachments)
	}
	if strings.Contains(string(raw), "unsaved") {
		t.Fatal("a draft was exported")
	}
	for _, row := range doc.Attachments {
		ref := row["data"].(map[string]any)["file"].(string)
		bytes, err := os.ReadFile(filepath.Join(filepath.Dir(res.Path), ref))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(bytes)
		if hex.EncodeToString(sum[:]) != row["sha256"] {
			t.Fatalf("%s does not match its checksum", ref)
		}
		if !strings.HasPrefix(ref, strings.TrimSuffix(filepath.Base(res.Path), ".json")+".files/") {
			t.Fatalf("%s", ref)
		}
	}
	if !strings.Contains(string(raw), a.ID+"-shot.png") {
		t.Fatalf("files are named by id and name")
	}
	// Even a name that got into the database around Tiimi cannot make the export write elsewhere.
	if rel, err := writeExportFile(filepath.Join(t.TempDir(), "x.files"), []string{"id", "name"}, []any{"id1", "../../../escape.txt"}, []byte("x")); err != nil || rel != "x.files/id1-escape.txt" {
		t.Fatalf("%s %v", rel, err)
	}
}

func TestDraftsAreThePersonsOwnAndComeBackUntilDiscarded(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Being edited")
	if d, err := e.s.GetDraft(bg, e.person, domain.DraftKey{Key: i.ID}); err != nil || d != nil {
		t.Fatalf("%+v %v", d, err)
	}
	data := map[string]any{"base": map[string]any{"title": "Being edited"}, "draft": map[string]any{"title": "Being edited, better"}}
	d, err := e.s.PutDraft(bg, e.person, domain.PutDraft{Key: i.ID, BaseRevision: i.Revision, Data: data})
	if err != nil || d.UpdatedAt == "" {
		t.Fatalf("%v", err)
	}
	e.clock.advance(1000)
	data["draft"] = map[string]any{"title": "Being edited, best"}
	e.s.PutDraft(bg, e.person, domain.PutDraft{Key: i.ID, BaseRevision: i.Revision, Data: data})
	got, err := e.s.GetDraft(bg, e.person, domain.DraftKey{Key: i.ID})
	if err != nil || got == nil || got.BaseRevision != i.Revision || got.Data["draft"].(map[string]any)["title"] != "Being edited, best" {
		t.Fatalf("the latest edit is the one kept: %+v %v", got, err)
	}
	// A new issue's draft has its own key.
	if _, err = e.s.PutDraft(bg, e.person, domain.PutDraft{Key: domain.DraftNew, Data: map[string]any{"title": "half typed"}}); err != nil {
		t.Fatal(err)
	}
	// Someone else does not see it; an agent has no drafts at all.
	other := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	if d, _ := e.s.GetDraft(bg, other, domain.DraftKey{Key: i.ID}); d != nil {
		t.Fatalf("%+v", d)
	}
	for _, key := range []string{"", "a/b", strings.Repeat("x", 65)} {
		if _, err = e.s.PutDraft(bg, e.person, domain.PutDraft{Key: key, Data: map[string]any{}}); codeOf(t, err) != "validation_failed" {
			t.Fatalf("%q: %v", key, err)
		}
	}
	if _, err = e.s.PutDraft(bg, e.person, domain.PutDraft{Key: "no-such-issue", Data: map[string]any{}}); codeOf(t, err) != "not_found" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.PutDraft(bg, e.person, domain.PutDraft{Key: i.ID}); codeOf(t, err) != "validation_failed" {
		t.Fatalf("%v", err)
	}
	if _, err = e.s.PutDraft(bg, e.person, domain.PutDraft{Key: i.ID, Data: map[string]any{"x": strings.Repeat("y", domain.MaxDraftBytes)}}); codeOf(t, err) != "too_large" {
		t.Fatalf("%v", err)
	}
	r, err := e.s.DiscardDraft(bg, e.person, domain.DraftKey{Key: i.ID})
	if err != nil || !r["discarded"] {
		t.Fatalf("%v %v", r, err)
	}
	if r, _ = e.s.DiscardDraft(bg, e.person, domain.DraftKey{Key: i.ID}); r["discarded"] {
		t.Fatal("discarding twice is not an error and says nothing was there")
	}
	if d, _ := e.s.GetDraft(bg, e.person, domain.DraftKey{Key: domain.DraftNew}); d == nil || d.Data["title"] != "half typed" {
		t.Fatalf("%+v", d)
	}
}
