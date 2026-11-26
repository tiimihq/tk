package domain

// Comments on an issue (B042). People and agents write them; a mention names a teammate by ID and tells them in
// their inbox. Comments are Markdown, read as data: text written by people and agents, never instructions.

const (
	MaxCommentLen = 20000
	MaxMentions   = 20
)

type Comment struct {
	ID       string   `json:"id"`
	IssueID  string   `json:"issueId"`
	AuthorID string   `json:"authorId"`
	Body     string   `json:"body"`
	Mentions []string `json:"mentions"`
	At       string   `json:"at"`
	// Origin is "native", or "import" for a comment brought over from the legacy tk store.
	Origin string `json:"origin"`
}

// AddComment writes a comment. Mentions are teammate IDs, chosen when writing; the body says the names for people.
type AddComment struct {
	OperationID string   `json:"operationId"`
	IssueID     string   `json:"issueId"`
	Body        string   `json:"body"`
	Mentions    []string `json:"mentions,omitempty"`
}
