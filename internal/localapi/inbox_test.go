package localapi

import (
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestInboxOverTheWire(t *testing.T) {
	h := newHarness(t)
	agent := h.newAgent("Filer")
	tok := h.credential(agent, "").Secret

	// An agent's filing lands in the person's inbox.
	var filed domain.Filed
	if err := h.asAgent(tok, "issues.file", `{"operationId":"wire-inb-file1","title":"A finding worth a look"}`, &filed); err != nil {
		t.Fatal(err)
	}
	var page domain.InboxPage
	if err := h.asPerson("inbox.list", `{}`, &page); err != nil || len(page.Items) != 1 || page.Items[0].Kind != "triage_filed" || page.Items[0].IssueID != filed.Issue.ID || page.Unread != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	if page.Items[0].Cursor == 0 {
		t.Fatal("no cursor")
	}
	var counts domain.InboxCounts
	if err := h.asPerson("inbox.count", `{}`, &counts); err != nil || counts.Unread != 1 || counts.Open != 1 {
		t.Fatalf("%+v %v", counts, err)
	}
	var res domain.InboxMarkResult
	if err := h.asPerson("inbox.mark_read", `{"ids":["`+page.Items[0].ID+`"]}`, &res); err != nil || res.Changed != 1 || res.Unread != 0 || res.Open != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := h.asPerson("inbox.mark_done", `{"all":true}`, &res); err != nil || res.Changed != 1 || res.Open != 0 {
		t.Fatalf("%+v %v", res, err)
	}

	// The agent reaches only its own (empty) inbox, with the scope everything it reads needs, and cannot
	// reach the person's preferences.
	var mine domain.InboxPage
	if err := h.asAgent(tok, "inbox.list", `{"state":"all"}`, &mine); err != nil || len(mine.Items) != 0 {
		t.Fatalf("%+v %v", mine, err)
	}
	for _, m := range []string{"inbox.preferences", "inbox.set_preference"} {
		if err := h.asAgent(tok, m, `{"kind":"assigned","enabled":false}`, nil); err == nil {
			t.Fatalf("an agent called %s", m)
		}
	}
	// The person's preferences work, and an unknown field or kind is refused.
	var prefs []domain.InboxPreference
	if err := h.asPerson("inbox.set_preference", `{"kind":"triage_filed","enabled":false}`, &prefs); err != nil {
		t.Fatal(err)
	}
	off := 0
	for _, p := range prefs {
		if !p.Enabled {
			off++
			if p.Kind != "triage_filed" {
				t.Fatalf("%+v", p)
			}
		}
	}
	if off != 1 {
		t.Fatalf("%+v", prefs)
	}
	if err := h.asPerson("inbox.set_preference", `{"kind":"triage_filed","enabled":true,"extra":1}`, nil); err == nil {
		t.Fatal("an unknown field was accepted")
	}
	// A mark must name notices or say all.
	if err := h.asAgent(tok, "inbox.mark_done", `{}`, nil); err == nil {
		t.Fatal("a mark with nothing named was accepted")
	}
}
