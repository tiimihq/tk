package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/tiimihq/tk/internal/tkstore"
)

// localBackend keeps everything on this machine: no server, no account. Field
// names follow Paperclip's, so a later `tk login` can upload issues as they are.
//
// Storage is one JSON file (~/.tk/local/store.json) guarded by an exclusive file
// lock and replaced atomically, so tk and tkd can't overwrite each other. It is
// sized for one developer's issues; a SQLite store can replace it behind the
// same interface.
type localBackend struct{}

type (
	localStore   = tkstore.Store
	localAgent   = tkstore.Agent
	localIssue   = tkstore.Issue
	localComment = tkstore.Comment
)

func localDir() string { return tkstore.LocalDir() }

func newLocalBackend() (*localBackend, error) {
	if err := os.MkdirAll(localDir(), 0o700); err != nil {
		return nil, err
	}
	return &localBackend{}, nil
}

func (l *localBackend) name() string { return "local (" + localDir() + ")" }

// withStore runs fn on the store under an exclusive lock; when write is true the
// store is saved afterwards (atomically, via a temporary file and rename).
func (l *localBackend) withStore(write bool, fn func(*localStore) error) error {
	return tkstore.WithStore(write, fn)
}

func localToIssue(li *localIssue) issue {
	return issue{Identifier: li.Identifier, Title: li.Title, Description: li.Description,
		Status: li.Status, Priority: li.Priority, AssigneeAgentID: li.AssigneeAgentID}
}

func localAddComment(li *localIssue, agentID, body string) {
	li.Comments = append(li.Comments, localComment{ID: newSessionID(), Body: body, AuthorAgentID: agentID, CreatedAt: nowRFC3339()})
	li.UpdatedAt = nowRFC3339()
}

func (l *localBackend) inbox() ([]inboxItem, error) {
	var out []inboxItem
	err := l.withStore(false, func(st *localStore) error {
		for _, li := range st.Issues {
			if li.AssigneeAgentID == st.Agent.ID && (li.Status == "todo" || li.Status == "in_progress" || li.Status == "blocked") {
				out = append(out, inboxItem{Identifier: li.Identifier, Title: li.Title, Status: li.Status, Priority: li.Priority})
			}
		}
		return nil
	})
	return out, err
}

func (l *localBackend) issue(key string) (issue, error) {
	var is issue
	err := l.withStore(false, func(st *localStore) error {
		li, err := st.Find(key)
		if err == nil {
			is = localToIssue(li)
		}
		return err
	})
	return is, err
}

// context builds the same brief Paperclip's heartbeat-context gives: the issue,
// plus a summary made from the latest notes and handoffs.
func (l *localBackend) context(key string) (heartbeatContext, error) {
	var hc heartbeatContext
	err := l.withStore(false, func(st *localStore) error {
		li, err := st.Find(key)
		if err != nil {
			return err
		}
		hc.Issue = localToIssue(li)
		if n := len(li.Comments); n > 0 {
			var b strings.Builder
			b.WriteString("## Notes\n")
			for _, c := range li.Comments { // all of them: the brief keeps the newest that fit
				b.WriteString("- " + oneLine(c.Body) + "\n")
			}
			hc.ContinuationSummary = &struct {
				Body string `json:"body"`
			}{Body: b.String()}
			hc.CommentCursor = &struct {
				TotalComments   int    `json:"totalComments"`
				LatestCommentAt string `json:"latestCommentAt"`
			}{TotalComments: n, LatestCommentAt: li.Comments[n-1].CreatedAt}
		}
		return nil
	})
	return hc, err
}

func (l *localBackend) start(key string) (session, error) {
	var s session
	err := l.withStore(true, func(st *localStore) error {
		li, err := st.Find(key)
		if err != nil {
			return err
		}
		if li.Status == "done" || li.Status == "cancelled" {
			return fmt.Errorf("%s is %s", li.Identifier, li.Status)
		}
		li.Status, li.AssigneeAgentID, li.UpdatedAt = "in_progress", st.Agent.ID, nowRFC3339()
		s = session{Key: li.Identifier, IssueID: li.ID, AgentID: st.Agent.ID}
		return nil
	})
	return s, err
}

func (l *localBackend) note(s *session, text string) error {
	return l.withStore(true, func(st *localStore) error {
		li, err := st.Find(s.IssueID)
		if err != nil {
			return err
		}
		localAddComment(li, s.AgentID, text)
		return nil
	})
}

// finish: a handoff puts the issue back to todo, still assigned; done closes it
// (locally the developer is the reviewer).
func (l *localBackend) finish(s *session, kind, text string) (string, error) {
	var status string
	err := l.withStore(true, func(st *localStore) error {
		li, err := st.Find(s.IssueID)
		if err != nil {
			return err
		}
		cancelled := li.Status == "cancelled" // cancelled by a person while the agent worked
		switch kind {
		case "handoff":
			if !cancelled {
				li.Status = "todo"
			}
			localAddComment(li, s.AgentID, "Handoff: "+text)
		case "done":
			if !cancelled {
				li.Status = "done"
			}
			if text == "" {
				text = "finished"
			}
			localAddComment(li, s.AgentID, "Done: "+text)
		default:
			return fmt.Errorf("unknown finish %q", kind)
		}
		status = li.Status
		return nil
	})
	return status, err
}

func (l *localBackend) createIssue(title, description string) (issue, error) {
	var is issue
	err := l.withStore(true, func(st *localStore) error {
		st.Counter++
		now := nowRFC3339()
		li := localIssue{ID: newSessionID(), Identifier: fmt.Sprintf("%s-%d", st.Prefix, st.Counter), Title: title,
			Description: description, Status: "todo", Priority: "medium", AssigneeAgentID: st.Agent.ID,
			CreatedAt: now, UpdatedAt: now}
		st.Issues = append(st.Issues, li)
		is = localToIssue(&li)
		return nil
	})
	return is, err
}

func (l *localBackend) postCost(s *session, event map[string]any) error {
	return l.withStore(true, func(st *localStore) error {
		li, err := st.Find(s.IssueID)
		if err != nil {
			return err
		}
		for _, e := range li.CostEvents {
			if e["idempotencyKey"] == event["idempotencyKey"] {
				return nil // already recorded
			}
		}
		li.CostEvents = append(li.CostEvents, event)
		return nil
	})
}

func (l *localBackend) refresh() error { return nil }

// costSummary totals an issue's recorded cost (shown by tk peek).
func (l *localBackend) costSummary(key string) (t costTotals, err error) {
	err = l.withStore(false, func(st *localStore) error {
		li, err := st.Find(key)
		if err != nil {
			return err
		}
		t = sumCostEvents(li.CostEvents)
		return nil
	})
	return
}
