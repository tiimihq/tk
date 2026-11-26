package app

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// Export writes a portable, human-readable copy of the workspace: one JSON document plus a
// CSV of issues. It is built from an explicit allowlist of tables: a table is exported only
// because someone decided it should be, and a test fails if the schema gains a table that has
// not been classified, so a future credentials or token table can never leak by default.

const (
	exportFormat  = "tiimi-export"
	exportVersion = 1
)

type tableRule struct {
	// Include is the JSON key the table is exported under; empty means excluded.
	Include string
	// Why is shown to people reading the export notes.
	Why string
	// Omit lists columns that are left out (machine-specific paths).
	Omit []string
	// JSON lists columns that hold JSON text and are embedded as JSON, not as a string.
	JSON []string
	// File names a column whose bytes are written as a file beside the export (in <export>.files/) instead of into the
	// JSON; the row records the file's relative path. The file is named <id>-<name> from the row's id and name columns.
	File string
}

// exportTables classifies every table. Order is the order of sections in the document.
var exportTables = []struct {
	Table string
	Rule  tableRule
}{
	{"workspace", tableRule{Include: "workspaces", Why: "identity and display counter"}},
	{"actor", tableRule{Include: "actors", Why: "people, agents and the system actor (names and kinds only; no credentials are stored)"}},
	{"issue", tableRule{Include: "issues", Why: "all issue fields", JSON: []string{"custom_fields"}}},
	{"custom_field", tableRule{Include: "customFields", Why: "typed custom field definitions (labels, types, options, rules); values travel with each issue", JSON: []string{"options", "issue_types", "required_when", "default_value"}}},
	{"sprint", tableRule{Include: "sprints", Why: "sprints of every state with their goal, window, capacity and outcome"}},
	{"sprint_member", tableRule{Include: "sprintMembers", Why: "every time an issue was in a sprint and how it left; history, never deleted"}},
	{"sprint_event", tableRule{Include: "sprintEvents", Why: "append-only history of sprints and their scope", JSON: []string{"detail"}}},
	{"sprint_snapshot", tableRule{Include: "sprintSnapshots", Why: "the commitment frozen at start and the closing summary frozen at close", JSON: []string{"data"}}},
	{"project", tableRule{Include: "projects", Why: "projects, including archived ones, with their health and cover", JSON: []string{"repositories"}}},
	{"milestone", tableRule{Include: "milestones", Why: "milestones of every project, with their outcome"}},
	{"project_event", tableRule{Include: "projectEvents", Why: "append-only history of projects and milestones", JSON: []string{"detail"}}},
	{"inbox_item", tableRule{Include: "inbox", Why: "durable notices and whether each was read or handled", JSON: []string{"detail"}}},
	{"inbox_preference", tableRule{Include: "inboxPreferences", Why: "a person's choice of which notices they want"}},
	{"custom_field_event", tableRule{Include: "customFieldEvents", Why: "append-only history of definition changes", JSON: []string{"detail"}}},
	{"attachment", tableRule{Include: "attachments", Why: "files on issues, detached ones included; each file is written beside the export and the row says where", File: "data"}},
	{"issue_draft", tableRule{Why: "excluded: a person's unsaved edits, kept only to recover them; they are not work"}},
	{"saved_view", tableRule{Include: "savedViews", Why: "the searches people saved for the workspace", JSON: []string{"query"}}},
	{"issue_template", tableRule{Include: "templates", Why: "task templates, including archived ones, with every field they prefill", JSON: []string{"acceptance", "custom_fields"}}},
	{"issue_template_event", tableRule{Include: "templateEvents", Why: "append-only history of template changes", JSON: []string{"detail"}}},
	{"external_import_run", tableRule{Include: "externalImportRuns", Why: "each import from an external tracker: which source, the mapping used, what it created, changed, left alone and skipped, and why", JSON: []string{"mapping", "warnings", "skipped"}}},
	{"external_record", tableRule{Include: "externalRecords", Why: "where each imported issue came from, with the source's whole record kept verbatim, so nothing the import could not map is lost", JSON: []string{"raw", "unmapped", "labels", "assignees"}}},
	{"external_record_event", tableRule{Include: "externalRecordEvents", Why: "append-only history of what imports did to each record", JSON: []string{"detail"}}},
	{"readiness_rule", tableRule{Include: "readinessRules", Why: "the workspace's readiness rules, archived ones included, and which built-in rule template each came from", JSON: []string{"when_json", "requires"}}},
	{"readiness_rule_event", tableRule{Include: "readinessRuleEvents", Why: "append-only history of rule changes", JSON: []string{"detail"}}},
	{"issue_template_use", tableRule{Include: "templateUses", Why: "which template and revision each issue was started from"}},
	{"comment", tableRule{Include: "comments", Why: "comments with their authors"}},
	{"comment_mention", tableRule{Include: "commentMentions", Why: "which teammates each comment mentioned"}},
	{"issue_source", tableRule{Include: "issueSources", Why: "where each filed issue came from: who filed it, the run it was found in, and the filer's dedupe key"}},
	{"issue_merge", tableRule{Include: "issueMerges", Why: "which issues were folded into which as duplicates, by whom and why"}},
	{"triage_decision", tableRule{Include: "triageDecisions", Why: "incoming work declined with a reason, or deferred to a date, by whom and when"}},
	{"issue_link", tableRule{Include: "links", Why: "blocks / relates / duplicates"}},
	{"issue_alias", tableRule{Include: "aliases", Why: "former identifiers such as LOC-12"}},
	{"execution_profile", tableRule{Include: "executionProfiles", Why: "every revision of each agent's declared configuration"}},
	{"actor_event", tableRule{Include: "teammateEvents", Why: "audit trail of teammate changes", JSON: []string{"detail"}}},
	{"attempt", tableRule{Include: "attempts", Why: "each execution with the brief and profile it was frozen with", JSON: []string{"brief", "profile"}}},
	{"attempt_session", tableRule{Include: "attemptSessions", Why: "external sessions and child executions bound to attempts"}},
	{"attempt_event", tableRule{Include: "attemptEvents", Why: "append-only record of what happened during each attempt", JSON: []string{"payload"}}},
	{"submission", tableRule{Include: "submissions", Why: "work submitted for review, with the brief it was judged against and its decision", JSON: []string{"brief", "attempt_brief_changed"}}},
	{"evidence", tableRule{Include: "evidence", Why: "the evidence exactly as submitted", JSON: []string{"detail"}}},
	{"handoff", tableRule{Include: "handoffs", Why: "handoff sheets: done, next, failed approaches, open questions", JSON: []string{"failed_approaches", "questions"}}},
	{"review_event", tableRule{Include: "reviewEvents", Why: "append-only history of every review step, including reopening", JSON: []string{"payload"}}},
	{"usage_event", tableRule{Include: "usageEvents", Why: "canonical token usage (unknown categories stay null) and where each event is charged"}},
	{"usage_observation", tableRule{Include: "usageObservations", Why: "every source's report of that usage, exactly as received", JSON: []string{"raw"}}},
	{"usage_adjustment", tableRule{Include: "usageAdjustments", Why: "append-only corrections to where usage is charged, with reasons"}},
	{"budget_policy", tableRule{Include: "budgetPolicies", Why: "budgets: what each governs, its window, limit and threshold, and what it replaced (never edited, only retired)"}},
	{"budget_alert", tableRule{Include: "budgetAlerts", Why: "warnings raised when a budget reached a level (append-only)"}},
	{"budget_alert_ack", tableRule{Include: "budgetAlertAcks", Why: "who acknowledged each warning"}},
	{"forecast", tableRule{Include: "forecasts", Why: "every revision of every forecast and agent proposal, with what it was written against (append-only)", JSON: []string{"assumptions"}}},
	{"forecast_decision", tableRule{Include: "forecastDecisions", Why: "what a person decided about each agent proposal"}},
	{"rate_override", tableRule{Include: "rateOverrides", Why: "rates a person entered for pricing estimates, with who entered them and why (append-only)", JSON: []string{"rate"}}},
	{"connection", tableRule{Include: "connections", Why: "which tools usage is collected from and whether each is enabled (the local folder path is omitted)", Omit: []string{"root"}, JSON: []string{"last_scan"}}},
	{"connection_event", tableRule{Include: "connectionEvents", Why: "append-only history of connecting, checking, enabling and removing", JSON: []string{"detail"}}},
	{"claim", tableRule{Include: "claims", Why: "who held which work, and how each claim ended"}},
	{"history", tableRule{Include: "history", Why: "every committed revision, as it was", JSON: []string{"snapshot"}}},
	{"raw_usage_event", tableRule{Include: "legacyUsageEvents", Why: "raw usage observations imported from tk, exactly as recorded", JSON: []string{"payload"}}},
	{"import_run", tableRule{Include: "legacyImports", Why: "what was imported from tk and when (local file paths omitted)", Omit: []string{"source_path", "backup_dir"}, JSON: []string{"summary"}}},
	{"import_map", tableRule{Include: "legacyRecords", Why: "the original tk records, preserved verbatim", JSON: []string{"payload"}}},

	{"theme_package", tableRule{Include: "themePackages", Why: "which appearance packages were installed, with digest and licence (the package files themselves are omitted: they are re-importable and large)", Omit: []string{"archive"}}},
	{"theme_choice", tableRule{Include: "themeChoices", Why: "which theme each person chose, and the one before it"}},
	{"theme_event", tableRule{Include: "themeEvents", Why: "append-only history of installing, choosing and removing themes", JSON: []string{"detail"}}},
	{"t3_run", tableRule{Include: "t3Runs", Why: "runs started in T3 Code: what was sent, how each ended and when (T3's own thread, run, project and session ids are omitted: they mean nothing on another machine)", Omit: []string{"thread_id", "t3_run_id", "t3_project_id", "client_request_id", "log_session_id"}}},
	{"t3_run_event", tableRule{Include: "t3RunEvents", Why: "append-only history of each T3 run", JSON: []string{"detail"}}},
	{"t3_link", tableRule{Why: "excluded: the link to a T3 Code server on this Mac (address, sign-in reference, last check); it means nothing on another machine and a share must not describe a person's setup"}},
	{"t3_link_event", tableRule{Why: "excluded: history of linking and checking T3, which names the person's local setup"}},
	{"service_secret", tableRule{Why: "excluded: references to credentials kept in the OS credential store; they mean nothing on another machine and a share must not describe a person's accounts"}},
	{"service_secret_event", tableRule{Why: "excluded: history of adding and removing credentials, which names the person's accounts"}},
	{"collector_file", tableRule{Why: "excluded: read positions in local log files are bookkeeping and contain local paths; a re-read is idempotent"}},
	{"agent_credential", tableRule{Why: "excluded: credential hashes are secrets; issue new credentials after moving data"}},
	{"receipt", tableRule{Why: "excluded: operation receipts are idempotency bookkeeping, not user content"}},
	{"meta", tableRule{Why: "excluded: database generation id and restore marker; a restored database must mint its own"}},
	{"schema_migration", tableRule{Why: "excluded: schema bookkeeping"}},
	{"issue_fts", tableRule{Why: "excluded: derived search index, rebuilt from issues"}},
	{"sqlite_sequence", tableRule{Why: "excluded: engine bookkeeping"}},
}

func exportRule(table string) (tableRule, bool) {
	for _, t := range exportTables {
		if t.Table == table {
			return t.Rule, true
		}
	}
	// FTS5 creates shadow tables named <index>_data, _idx, _content, _docsize and _config.
	if strings.HasPrefix(table, "issue_fts_") {
		return tableRule{Why: "excluded: search index internals"}, true
	}
	return tableRule{}, false
}

// ClassifyTables lists every table in the schema that has no export decision. It exists so a
// test (and a future schema change) can fail loudly instead of exporting or hiding data by accident.
func ClassifyTables(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var unclassified []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if _, ok := exportRule(name); !ok {
			unclassified = append(unclassified, name)
		}
	}
	return unclassified, rows.Err()
}

type ExportResult struct {
	Path       string         `json:"path"`
	CSVPath    string         `json:"csvPath"`
	Bytes      int64          `json:"bytes"`
	ExportedAt string         `json:"exportedAt"`
	Counts     map[string]int `json:"counts"`
	Excluded   []string       `json:"excluded"`
}

// Export writes tiimi-export-<time>.json and .issues.csv under <data dir>/exports (owner-only).
func (s *Service) Export(ctx context.Context, c domain.Context) (ExportResult, error) {
	var res ExportResult
	if err := requireHuman(c); err != nil {
		return res, err
	}
	if err := s.needData(); err != nil {
		return res, err
	}
	// One read transaction, so every section is the same moment in time.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return res, err
	}
	unclassified, err := classifyTx(ctx, tx)
	if err != nil {
		return res, err
	}
	if len(unclassified) > 0 { // refuse rather than guess
		return res, fmt.Errorf("export refused: tables without an export decision: %s", strings.Join(unclassified, ", "))
	}
	dir := filepath.Join(s.dataDir, "exports")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return res, err
	}
	stampStr := time.Now().UTC().Format("20060102T150405.000000000Z")
	res = ExportResult{Path: filepath.Join(dir, "tiimi-export-"+stampStr+".json"), CSVPath: filepath.Join(dir, "tiimi-export-"+stampStr+".issues.csv"),
		ExportedAt: now(), Counts: map[string]int{}}
	var schema int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return res, err
	}

	tmp := res.Path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return res, err
	}
	cleanup := func(e error) (ExportResult, error) {
		f.Close()
		os.Remove(tmp)
		os.Remove(res.CSVPath + ".tmp")
		os.RemoveAll(strings.TrimSuffix(res.Path, ".json") + ".files")
		return res, e
	}
	w := bufio.NewWriterSize(f, 1<<20)
	header, _ := json.Marshal(map[string]any{"format": exportFormat, "version": exportVersion, "exportedAt": res.ExportedAt, "schemaVersion": schema})
	w.WriteString(strings.TrimSuffix(string(header), "}"))
	for _, t := range exportTables {
		if t.Rule.Include == "" {
			res.Excluded = append(res.Excluded, t.Table+" — "+t.Rule.Why)
			continue
		}
		n, err := dumpTable(ctx, tx, w, t.Table, t.Rule, strings.TrimSuffix(res.Path, ".json")+".files")
		if err != nil {
			return cleanup(err)
		}
		res.Counts[t.Rule.Include] = n
	}
	w.WriteString("}\n")
	if err = w.Flush(); err != nil {
		return cleanup(err)
	}
	if err = f.Sync(); err != nil {
		return cleanup(err)
	}
	info, _ := f.Stat()
	res.Bytes = info.Size()
	if err = f.Close(); err != nil {
		return cleanup(err)
	}
	if err = writeIssuesCSV(ctx, tx, res.CSVPath+".tmp"); err != nil {
		return cleanup(err)
	}
	if err = os.Rename(res.CSVPath+".tmp", res.CSVPath); err != nil {
		return cleanup(err)
	}
	if err = os.Rename(tmp, res.Path); err != nil {
		return cleanup(err)
	}
	return res, nil
}

func classifyTx(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if _, ok := exportRule(name); !ok {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// dumpTable writes `,"key":[{row},…]` using the table's own column names, so a column added by
// a later migration is exported without code changes.
func dumpTable(ctx context.Context, tx *sql.Tx, w *bufio.Writer, table string, rule tableRule, filesDir string) (int, error) {
	rows, err := tx.QueryContext(ctx, "SELECT * FROM "+table+" ORDER BY rowid")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	w.WriteString(",")
	key, _ := json.Marshal(rule.Include)
	w.Write(key)
	w.WriteString(":[")
	n := 0
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err = rows.Scan(ptrs...); err != nil {
			return n, err
		}
		row := make(map[string]json.RawMessage, len(cols))
		for i, col := range cols {
			if contains(rule.Omit, col) {
				continue
			}
			if rule.File != "" && col == rule.File {
				rel, err := writeExportFile(filesDir, cols, vals, vals[i])
				if err != nil {
					return n, err
				}
				row[col], _ = json.Marshal(map[string]string{"file": rel})
				continue
			}
			var raw []byte
			switch v := vals[i].(type) {
			case nil:
				raw = []byte("null")
			case []byte:
				raw, _ = json.Marshal(string(v))
			case string:
				if contains(rule.JSON, col) && json.Valid([]byte(v)) {
					raw = []byte(v)
				} else {
					raw, _ = json.Marshal(v)
				}
			default:
				raw, _ = json.Marshal(v)
			}
			row[col] = raw
		}
		encoded, err := json.Marshal(row) // map keys are sorted: stable output
		if err != nil {
			return n, err
		}
		if n > 0 {
			w.WriteString(",")
		}
		w.Write(encoded)
		n++
	}
	w.WriteString("]")
	return n, rows.Err()
}

func writeIssuesCSV(ctx context.Context, tx *sql.Tx, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	header := []string{"identifier", "title", "status", "type", "priority", "rank", "story_points", "creator_id", "owner_id", "executor_id", "reviewer_id", "parent_id", "created_at", "updated_at", "description", "acceptance"}
	w.Write(header)
	rows, err := tx.QueryContext(ctx, "SELECT identifier,title,status,type,priority,rank,story_points,creator_id,owner_id,executor_id,reviewer_id,parent_id,created_at,updated_at,description,acceptance FROM issue ORDER BY rank,id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var identifier, title, status, typ, prio, creator, created, updated, desc, acceptance string
		var rank int64
		var points sql.NullInt64
		var owner, executor, reviewer, parent sql.NullString
		if err = rows.Scan(&identifier, &title, &status, &typ, &prio, &rank, &points, &creator, &owner, &executor, &reviewer, &parent, &created, &updated, &desc, &acceptance); err != nil {
			return err
		}
		pts := ""
		if points.Valid {
			pts = strconv.FormatInt(points.Int64, 10)
		}
		w.Write([]string{csvSafe(identifier), csvSafe(title), status, typ, prio, strconv.FormatInt(rank, 10), pts, creator, owner.String, executor.String, reviewer.String, parent.String, created, updated, csvSafe(desc), acceptance})
	}
	if err = rows.Err(); err != nil {
		return err
	}
	w.Flush()
	if err = w.Error(); err != nil {
		return err
	}
	return f.Sync()
}

// csvSafe neutralises spreadsheet formula injection: a cell that starts with =, +, - or @
// would be executed by Excel and similar tools, and titles come from other people and agents.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// writeExportFile writes one exported file into dir as <id>-<clean name> and returns its path relative to the exports
// folder. The name is cleaned again here, so an export can never write outside its own folder.
func writeExportFile(dir string, cols []string, vals []any, data any) (string, error) {
	field := func(name string) string {
		for i, c := range cols {
			if c == name {
				switch v := vals[i].(type) {
				case string:
					return v
				case []byte:
					return string(v)
				}
			}
		}
		return ""
	}
	raw, ok := data.([]byte)
	if !ok {
		return "", fmt.Errorf("export: %s is not a file", field("id"))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := field("id") + "-" + domain.CleanFileName(field("name"))
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		return "", err
	}
	return filepath.Base(dir) + "/" + name, nil
}
