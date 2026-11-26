package app

import (
	"context"
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func (e *claimEnv) comment(who domain.Context, issueID, body string, mentions ...string) (domain.Comment, error) {
	return e.s.AddComment(context.Background(), who, domain.AddComment{OperationID: op(), IssueID: issueID, Body: body, Mentions: mentions})
}

func (e *claimEnv) mentionsFor(who domain.Context) []domain.InboxItem {
	e.t.Helper()
	p, err := e.s.InboxList(context.Background(), who, domain.InboxQuery{Kind: domain.InboxMentioned})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.Items
}

func TestACommentTellsTheTeammatesItMentions(t *testing.T) {
	e := newClaimEnv(t)
	ana := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	i := newIssue(t, e.s, e.person, "Drafts vanish on restart")
	in := domain.AddComment{OperationID: op(), IssueID: i.ID, Body: "  @Ana and @Atlas: I can reproduce it after a crash.  ", Mentions: []string{ana.Actor.ID, e.a1.Actor.ID, ana.Actor.ID, e.person.Actor.ID}}
	c, err := e.s.AddComment(context.Background(), e.person, in)
	if err != nil {
		t.Fatal(err)
	}
	// Trimmed; mentions are unique, and the author's own name is never a mention.
	if c.Body != "@Ana and @Atlas: I can reproduce it after a crash." || len(c.Mentions) != 2 || c.Mentions[0] != ana.Actor.ID || c.Mentions[1] != e.a1.Actor.ID || c.Origin != "native" || c.AuthorID != e.person.Actor.ID {
		t.Fatalf("%+v", c)
	}
	// The person and the agent mentioned each get a notice; the author does not.
	for _, who := range []domain.Context{ana, e.a1} {
		got := e.mentionsFor(who)
		if len(got) != 1 || !strings.HasSuffix(got[0].Summary, "mentioned you on "+i.Identifier) || got[0].ByID != e.person.Actor.ID {
			t.Fatalf("%s: %+v", who.Actor.ID, got)
		}
	}
	if got := e.mentionsFor(e.person); len(got) != 0 {
		t.Fatalf("the author was notified: %+v", got)
	}
	// A retry is the same comment: no second row, no second notice.
	again, err := e.s.AddComment(context.Background(), e.person, in)
	if err != nil || again.ID != c.ID || e.count("SELECT count(*) FROM comment") != 1 || len(e.mentionsFor(ana)) != 1 {
		t.Fatalf("retry: %+v %v", again, err)
	}
	// An agent may comment too, and the list is oldest first with the mentions.
	if _, err = e.comment(e.a1, i.Identifier, "Fixed on my branch; see the attempt.", e.person.Actor.ID); err != nil {
		t.Fatal(err)
	}
	list, err := e.s.Comments(context.Background(), e.person, i.Identifier)
	if err != nil || len(list) != 2 || list[0].ID != c.ID || list[1].AuthorID != e.a1.Actor.ID || len(list[1].Mentions) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	if got := e.mentionsFor(e.person); len(got) != 1 {
		t.Fatalf("the agent's mention did not reach the person: %+v", got)
	}
	// A second comment that mentions someone on the same issue is a second notice, not folded into the first.
	if _, err = e.comment(e.person, i.ID, "@Ana one more thing", ana.Actor.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.mentionsFor(ana); len(got) != 2 {
		t.Fatalf("second mention lost: %d notices", len(got))
	}
}

func TestACommentIsRefusedWholeWhenSomethingIsWrong(t *testing.T) {
	e := newClaimEnv(t)
	i := newIssue(t, e.s, e.person, "Typo")
	many := make([]string, domain.MaxMentions+1)
	for n := range many {
		many[n] = e.a1.Actor.ID
	}
	for name, try := range map[string]func() error{
		"empty": func() error { _, err := e.comment(e.person, i.ID, "  \n "); return err },
		"too long": func() error {
			_, err := e.comment(e.person, i.ID, strings.Repeat("a", domain.MaxCommentLen+1))
			return err
		},
		"too many":         func() error { _, err := e.comment(e.person, i.ID, "hi", many...); return err },
		"unknown teammate": func() error { _, err := e.comment(e.person, i.ID, "hi", "nobody"); return err },
		"no such issue":    func() error { _, err := e.comment(e.person, "TI-999", "hi"); return err },
	} {
		if err := try(); failCode(err) != "validation_failed" && failCode(err) != "not_found" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := e.count("SELECT count(*) FROM comment"); n != 0 {
		t.Fatalf("%d comments written by refused requests", n)
	}
	if n := e.count("SELECT count(*) FROM comment_mention"); n != 0 {
		t.Fatalf("%d mentions written by refused requests", n)
	}
}

func TestAMentionRespectsPreferencesAndDeactivation(t *testing.T) {
	e := newClaimEnv(t)
	ana := addActor(t, e.db, e.person.WorkspaceID, "person-2", "human")
	i := newIssue(t, e.s, e.person, "Slow search")
	if _, err := e.s.SetInboxPreference(context.Background(), ana, domain.SetInboxPreference{Kind: domain.InboxMentioned, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec("UPDATE actor SET active=0 WHERE id=?", e.a2.Actor.ID); err != nil {
		t.Fatal(err)
	}
	c, err := e.comment(e.person, i.ID, "@Ana @Agent-2 thoughts?", ana.Actor.ID, e.a2.Actor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.mentionsFor(ana)) != 0 {
		t.Fatal("a person who turned mentions off was told")
	}
	// A deactivated teammate is not mentioned at all: it cannot act on it.
	if len(c.Mentions) != 1 || c.Mentions[0] != ana.Actor.ID {
		t.Fatalf("%+v", c.Mentions)
	}
}
