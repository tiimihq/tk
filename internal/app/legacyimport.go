package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/tkstore"
)

// Legacy import (B008): copies an existing tk home (~/.tk) into the Tiimi workspace.
//
//   - The source is only read. Its files are copied byte-for-byte, with a checksum manifest,
//     into the workspace's imports/ directory before anything is written to the database.
//   - The database write is one transaction: an interrupted or failed import changes nothing.
//   - Re-running is safe. Source identities map to Tiimi entities, so nothing is duplicated,
//     later source additions (comments, usage events) are picked up, and edits made in Tiimi
//     are never overwritten. A source-side change to an already-imported issue is reported,
//     not applied.
//   - Fields Tiimi does not model are preserved verbatim in import_map.payload (legacy
//     priority is also mapped onto Tiimi's priority). Usage events are stored raw; normalization is B031.
//   - Nothing here validates readiness. Legacy todo/backlog/blocked work lands in Triage.

const (
	legacyKind         = "tk-local-store"
	maxLegacyFileBytes = 256 << 20
	maxTitleBytes      = 500
	maxDescBytes       = 100000
)

// SetDataDir tells the service where its own state lives (backups of imported files are
// written beneath it). Imports are unavailable until it is set.
func (s *Service) SetDataDir(dir string) { s.dataDir = dir }

type legacyFile struct {
	rel   string // path relative to the tk home
	bytes []byte
}

type legacySnapshot struct {
	home      string
	store     tkstore.Store
	rawIssues []json.RawMessage
	files     []legacyFile // store.json and costs/*.json exactly as read
	costFiles map[string][]json.RawMessage
	preflight domain.LegacyPreflight
}

func readLimited(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxLegacyFileBytes {
		return nil, domain.Fail("validation_failed", fmt.Sprintf("%s is larger than the %d MiB import limit", filepath.Base(path), maxLegacyFileBytes>>20), "sourceHome")
	}
	return os.ReadFile(path)
}

// Each legacy file is replaced atomically by its writers (temp file + rename), so a plain
// read is a consistent per-file snapshot.
func (s *Service) readLegacy(home string) (*legacySnapshot, error) {
	if !filepath.IsAbs(home) {
		return nil, domain.Fail("validation_failed", "sourceHome must be an absolute path", "sourceHome")
	}
	home = filepath.Clean(home)
	if info, err := os.Stat(home); err != nil || !info.IsDir() {
		return nil, domain.Fail("not_found", "sourceHome is not a directory", "sourceHome")
	}
	if s.dataDir != "" {
		if rel, err := filepath.Rel(s.dataDir, home); err == nil && !strings.HasPrefix(rel, "..") {
			return nil, domain.Fail("validation_failed", "sourceHome must not be this workspace's own data directory", "sourceHome")
		}
	}
	snap := &legacySnapshot{home: home, costFiles: map[string][]json.RawMessage{}}
	storeRaw, err := readLimited(filepath.Join(home, "local", "store.json"))
	switch {
	case err == nil:
		var wrapper struct {
			Issues []json.RawMessage `json:"issues"`
		}
		if json.Unmarshal(storeRaw, &snap.store) != nil || json.Unmarshal(storeRaw, &wrapper) != nil || len(wrapper.Issues) != len(snap.store.Issues) {
			return nil, domain.Fail("validation_failed", "local/store.json is not a valid tk store; nothing was imported", "sourceHome")
		}
		snap.rawIssues = wrapper.Issues
		snap.files = append(snap.files, legacyFile{filepath.Join("local", "store.json"), storeRaw})
	case errors.Is(err, os.ErrNotExist):
	default:
		return nil, err
	}
	if snap.store.Agent.ID == "" {
		snap.store.Agent = tkstore.Agent{ID: "local-agent", Name: "local agent"}
	}
	costPaths, _ := filepath.Glob(filepath.Join(home, "costs", "*.json"))
	sort.Strings(costPaths)
	for _, p := range costPaths {
		raw, err := readLimited(p)
		if err != nil {
			return nil, err
		}
		var events []json.RawMessage
		if json.Unmarshal(raw, &events) != nil {
			return nil, domain.Fail("validation_failed", "costs/"+filepath.Base(p)+" is not a valid cost file; nothing was imported", "sourceHome")
		}
		key := strings.TrimSuffix(filepath.Base(p), ".json")
		snap.costFiles[key] = events
		snap.files = append(snap.files, legacyFile{filepath.Join("costs", filepath.Base(p)), raw})
	}
	if len(snap.files) == 0 {
		return nil, domain.Fail("not_found", "sourceHome contains no local/store.json or costs/*.json to import", "sourceHome")
	}
	snap.preflight = legacyPreflight(home)
	return snap, nil
}

func countGlob(pattern string) int { m, _ := filepath.Glob(pattern); return len(m) }

func legacyPreflight(home string) domain.LegacyPreflight {
	p := domain.LegacyPreflight{
		OpenSessions:  countGlob(filepath.Join(home, "sessions", "*.json")) + countGlob(filepath.Join(home, "session.json")),
		PendingOutbox: countGlob(filepath.Join(home, "outbox", "*.json")),
		FailedOutbox:  countGlob(filepath.Join(home, "outbox", "failed", "*")),
	}
	ledgers, _ := filepath.Glob(filepath.Join(home, "ledger", "*.json"))
	for _, l := range ledgers {
		raw, err := os.ReadFile(l)
		if err != nil {
			continue
		}
		var v struct {
			Pending map[string]json.RawMessage `json:"pending"`
		}
		if json.Unmarshal(raw, &v) == nil {
			p.PendingLedgerBatches += len(v.Pending)
		}
	}
	return p
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type manifestEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

type manifest struct {
	SourceHome string          `json:"sourceHome"`
	TakenAt    string          `json:"takenAt"`
	Files      []manifestEntry `json:"files"`
}

func (s *Service) backupLegacy(runID string, snap *legacySnapshot) (string, error) {
	dir := filepath.Join(s.dataDir, "imports", runID)
	m := manifest{SourceHome: snap.home, TakenAt: time.Now().UTC().Format(time.RFC3339Nano)}
	for _, f := range snap.files {
		dst := filepath.Join(dir, "original", f.rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(dst, f.bytes, 0o600); err != nil {
			return "", err
		}
		m.Files = append(m.Files, manifestEntry{f.rel, sha(f.bytes), len(f.bytes)})
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	return dir, os.WriteFile(filepath.Join(dir, "MANIFEST.json"), raw, 0o600)
}

func mapStatus(legacy string) (status string, mapped bool) {
	switch legacy {
	case "in_progress":
		return "in_progress", true
	case "done":
		return "done", true
	case "cancelled", "canceled":
		return "canceled", true
	case "todo", "backlog", "blocked":
		return "triage", true // unvalidated work is never imported as Ready
	}
	return "triage", false
}

// mapPriority maps tk's local priorities. "none" (and anything unknown) means not assessed.
func mapPriority(legacy string) string {
	switch legacy {
	case "urgent", "high", "medium", "low":
		return legacy
	}
	return domain.PriorityUnprioritized
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func requireHuman(c domain.Context) error {
	if c.Actor.Kind != "human" {
		return domain.Fail("permission_denied", "Only a person can import legacy data", "actor")
	}
	return nil
}

// PreviewLegacy runs the whole import in a transaction that is always rolled back, so the
// counts are exactly what ImportLegacy would do. It writes nothing, not even a backup.
func (s *Service) PreviewLegacy(ctx context.Context, c domain.Context, in domain.LegacyImportRequest) (domain.LegacyImportReport, error) {
	return s.importLegacy(ctx, c, in, true)
}

func (s *Service) ImportLegacy(ctx context.Context, c domain.Context, in domain.LegacyImportRequest) (domain.LegacyImportReport, error) {
	return s.importLegacy(ctx, c, in, false)
}

func (s *Service) importLegacy(ctx context.Context, c domain.Context, in domain.LegacyImportRequest, dry bool) (rep domain.LegacyImportReport, err error) {
	rep.DryRun = dry
	if err = requireHuman(c); err != nil {
		return
	}
	if s.dataDir == "" {
		return rep, domain.Fail("capability_unavailable", "This service has no data directory configured for import backups", "")
	}
	snap, err := s.readLegacy(in.SourceHome)
	if err != nil {
		return
	}
	rep.SourceHome = snap.home
	rep.Preflight = snap.preflight
	runID := newID()
	if !dry {
		rep.RunID = runID
		if rep.BackupDir, err = s.backupLegacy(runID, snap); err != nil {
			return rep, fmt.Errorf("could not back up the source files, nothing imported: %w", err)
		}
		defer func() {
			if err != nil { // nothing was imported, so the copy would only mislead
				os.RemoveAll(rep.BackupDir)
				rep.BackupDir, rep.RunID = "", ""
			}
		}()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return
	}
	imp := &importer{ctx: ctx, tx: tx, c: c, snap: snap, runID: runID, rep: &rep, agents: map[string]string{}}
	if err = imp.run(); err != nil {
		return
	}
	if dry {
		return rep, nil // deferred rollback
	}
	summary, _ := json.Marshal(rep)
	if _, err = tx.ExecContext(ctx, "UPDATE import_run SET finished_at=?, summary=?, backup_dir=? WHERE id=?",
		time.Now().UTC().Format(time.RFC3339Nano), string(summary), rep.BackupDir, runID); err != nil {
		return
	}
	if err = tx.Commit(); err == nil {
		s.feed.notify()
	}
	return
}

type importer struct {
	ctx    context.Context
	tx     *sql.Tx
	c      domain.Context
	snap   *legacySnapshot
	runID  string
	rep    *domain.LegacyImportReport
	agents map[string]string // legacy agent id -> actor id
	now    string
	issues []string // legacy source ids of every issue read, in order
}

func (m *importer) exec(q string, args ...any) (sql.Result, error) {
	return m.tx.ExecContext(m.ctx, q, args...)
}

func (m *importer) warn(format string, a ...any) {
	if len(m.rep.Warnings) < 50 {
		m.rep.Warnings = append(m.rep.Warnings, fmt.Sprintf(format, a...))
	}
}

func (m *importer) lookup(kind, source string) (entityID, sourceSHA string, found bool, err error) {
	err = m.tx.QueryRowContext(m.ctx, "SELECT entity_id,source_sha256 FROM import_map WHERE workspace_id=? AND source_kind=? AND source_id=? AND entity_kind=?",
		m.c.WorkspaceID, legacyKind, source, kind).Scan(&entityID, &sourceSHA)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return entityID, sourceSHA, err == nil, err
}

func (m *importer) mapEntity(kind, source, entityID, sum string, payload []byte) error {
	_, err := m.exec(`INSERT INTO import_map(workspace_id,source_kind,source_id,entity_kind,entity_id,run_id,source_sha256,payload)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(workspace_id,source_kind,source_id,entity_kind)
 DO UPDATE SET run_id=excluded.run_id, source_sha256=excluded.source_sha256, payload=excluded.payload`,
		m.c.WorkspaceID, legacyKind, source, kind, entityID, m.runID, sum, string(payload))
	return err
}

// agentActor returns the Tiimi agent actor standing in for a legacy agent id.
func (m *importer) agentActor(legacyID, name string) (string, error) {
	if id, ok := m.agents[legacyID]; ok {
		return id, nil
	}
	id, _, found, err := m.lookup("actor", legacyID)
	if err != nil {
		return "", err
	}
	if !found {
		id = newID()
		if name == "" {
			name = legacyID
		}
		if _, err = m.exec("INSERT INTO actor(id,workspace_id,kind,display_name,origin) VALUES(?,?,'agent',?,'import')", id, m.c.WorkspaceID, name); err != nil {
			return "", err
		}
		if err = m.mapEntity("actor", legacyID, id, sha([]byte(legacyID)), []byte(fmt.Sprintf("%q", legacyID))); err != nil {
			return "", err
		}
	}
	m.agents[legacyID] = id
	return id, nil
}

func (m *importer) run() error {
	m.now = time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := m.exec("INSERT INTO import_run(id,workspace_id,actor_id,source_kind,source_path,started_at,finished_at,summary,backup_dir) VALUES(?,?,?,?,?,?,?,?,?)",
		m.runID, m.c.WorkspaceID, m.c.Actor.ID, legacyKind, m.snap.home, m.now, m.now, "{}", ""); err != nil {
		return err
	}
	var eventsBefore int
	if err := m.tx.QueryRowContext(m.ctx, "SELECT count(*) FROM raw_usage_event WHERE workspace_id=?", m.c.WorkspaceID).Scan(&eventsBefore); err != nil {
		return err
	}
	var commentsSeen, eventsSeen int
	var storeAgent string
	if len(m.snap.store.Issues) > 0 {
		var err error
		if storeAgent, err = m.agentActor(m.snap.store.Agent.ID, m.snap.store.Agent.Name); err != nil {
			return err
		}
	}
	seenIssue := map[string]bool{}
	for i, li := range m.snap.store.Issues {
		rawIssue := m.snap.rawIssues[i]
		source := li.ID
		if source == "" {
			source = li.Identifier
		}
		if source == "" {
			return domain.Fail("validation_failed", fmt.Sprintf("legacy issue #%d has neither id nor identifier; nothing was imported", i+1), "sourceHome")
		}
		if seenIssue[source] {
			return domain.Fail("validation_failed", "legacy store contains duplicate issue id "+source+"; nothing was imported", "sourceHome")
		}
		seenIssue[source] = true
		m.issues = append(m.issues, source)
		issueID, err := m.importIssue(source, li, rawIssue, storeAgent)
		if err != nil {
			return err
		}
		for _, lc := range li.Comments {
			commentsSeen++
			if err := m.importComment(source, issueID, lc, storeAgent); err != nil {
				return err
			}
		}
		var events struct {
			CostEvents []json.RawMessage `json:"costEvents"`
		}
		_ = json.Unmarshal(rawIssue, &events)
		for _, ev := range events.CostEvents {
			eventsSeen++
			if err := m.importEvent(strings.ToUpper(li.Identifier), issueID, "local-store", ev); err != nil {
				return err
			}
		}
	}
	keys := make([]string, 0, len(m.snap.costFiles))
	for k := range m.snap.costFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		var issueID any
		var id string
		err := m.tx.QueryRowContext(m.ctx, "SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?", m.c.WorkspaceID, strings.ToUpper(key)).Scan(&id)
		if err == nil {
			issueID = id
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for _, ev := range m.snap.costFiles[key] {
			eventsSeen++
			if err := m.importEvent(strings.ToUpper(key), issueID, "cost-file", ev); err != nil {
				return err
			}
		}
	}
	return m.reconcile(commentsSeen, eventsSeen, eventsBefore)
}

func (m *importer) importIssue(source string, li tkstore.Issue, raw json.RawMessage, storeAgent string) (string, error) {
	sum := sha(raw)
	id, prev, found, err := m.lookup("issue", source)
	if err != nil {
		return "", err
	}
	if found {
		if prev == sum {
			m.rep.IssuesUnchanged++
			return id, nil
		}
		// Tiimi owns the issue now. Record the newer source version, report the difference.
		m.rep.IssuesChangedAtSource++
		m.warn("%s changed in the legacy store after it was imported; Tiimi's copy was left as is", li.Identifier)
		return id, m.mapEntity("issue", source, id, sum, raw)
	}
	status, mapped := mapStatus(li.Status)
	if !mapped {
		if m.rep.UnmappedStatuses == nil {
			m.rep.UnmappedStatuses = map[string]int{}
		}
		m.rep.UnmappedStatuses[li.Status]++
	}
	title := strings.TrimSpace(li.Title)
	if title == "" {
		title = "(untitled legacy issue)"
		m.warn("%s had no title", li.Identifier)
	}
	if len(title) > maxTitleBytes {
		m.warn("%s title was shortened to %d bytes; the original is preserved in the import record", li.Identifier, maxTitleBytes)
		title = truncateUTF8(title, maxTitleBytes)
	}
	desc := li.Description
	if len(desc) > maxDescBytes {
		m.warn("%s description was shortened to %d bytes; the original is preserved in the import record", li.Identifier, maxDescBytes)
		desc = truncateUTF8(desc, maxDescBytes)
	}
	alias := strings.ToUpper(strings.TrimSpace(li.Identifier))
	if alias != "" {
		var other string
		err := m.tx.QueryRowContext(m.ctx, "SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?", m.c.WorkspaceID, alias).Scan(&other)
		if err == nil {
			return "", domain.Fail("alias_conflict", fmt.Sprintf("identifier %s already belongs to a different Tiimi issue; nothing was imported", alias), "sourceHome")
		} else if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	var n int64
	if err := m.tx.QueryRowContext(m.ctx, "UPDATE workspace SET counter=counter+1 WHERE id=? RETURNING counter", m.c.WorkspaceID).Scan(&n); err != nil {
		return "", err
	}
	created, updated := li.CreatedAt, li.UpdatedAt
	if created == "" {
		created = m.now
	}
	if updated == "" {
		updated = created
	}
	// The legacy store records no creator. The importing person is recorded as creator by
	// convention; origin='import' marks that it is not a fact about who created the work.
	priority := mapPriority(li.Priority)
	rank, err := nextRank(m.ctx, m.tx, m.c.WorkspaceID, priority, "")
	if err != nil {
		return "", err
	}
	issue := domain.Issue{ID: newID(), Identifier: fmt.Sprintf("TI-%d", n), WorkspaceID: m.c.WorkspaceID, Title: title, Description: desc,
		Status: status, CreatorID: m.c.Actor.ID, Revision: 1, CreatedAt: created, UpdatedAt: updated,
		Type: domain.TypeTask, Priority: priority, Rank: rank, Acceptance: []string{}, WorkKind: domain.WorkOther}
	var executor any
	if li.AssigneeAgentID != "" {
		ex := storeAgent
		if li.AssigneeAgentID != m.snap.store.Agent.ID {
			if ex, err = m.agentActor(li.AssigneeAgentID, ""); err != nil {
				return "", err
			}
		}
		issue.ExecutorID, executor = &ex, ex
	}
	if _, err := m.exec("INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,executor_id,revision,created_at,updated_at,origin,type,priority,rank) VALUES(?,?,?,?,?,?,?,?,?,?,?,'import',?,?,?)",
		issue.ID, issue.Identifier, issue.WorkspaceID, issue.Title, issue.Description, issue.Status, issue.CreatorID, executor, issue.Revision, issue.CreatedAt, issue.UpdatedAt, issue.Type, issue.Priority, issue.Rank); err != nil {
		return "", err
	}
	snapshot, _ := json.Marshal(issue)
	if _, err := m.exec("INSERT INTO history(issue_id,revision,actor_id,snapshot) VALUES(?,?,?,?)", issue.ID, issue.Revision, m.c.Actor.ID, string(snapshot)); err != nil {
		return "", err
	}
	if alias != "" {
		if _, err := m.exec("INSERT INTO issue_alias(workspace_id,alias,issue_id,source) VALUES(?,?,?,?)", m.c.WorkspaceID, alias, issue.ID, legacyKind); err != nil {
			return "", err
		}
	}
	m.rep.IssuesCreated++
	return issue.ID, m.mapEntity("issue", source, issue.ID, sum, raw)
}

func (m *importer) importComment(issueSource, issueID string, lc tkstore.Comment, storeAgent string) error {
	raw, _ := json.Marshal(lc)
	source := issueSource + "/" + lc.ID
	if lc.ID == "" {
		source = issueSource + "/sha:" + sha(raw)
	}
	if _, _, found, err := m.lookup("comment", source); err != nil {
		return err
	} else if found {
		m.rep.CommentsExisting++
		return nil
	}
	author := storeAgent
	switch {
	case lc.Author == "you":
		author = m.c.Actor.ID
	case lc.AuthorAgentID != "":
		var err error
		if author, err = m.agentActor(lc.AuthorAgentID, ""); err != nil {
			return err
		}
	}
	created := lc.CreatedAt
	if created == "" {
		created = m.now
	}
	id := newID()
	if _, err := m.exec("INSERT INTO comment(id,workspace_id,issue_id,author_id,body,created_at,origin) VALUES(?,?,?,?,?,?,'import')",
		id, m.c.WorkspaceID, issueID, author, lc.Body, created); err != nil {
		return err
	}
	m.rep.CommentsCreated++
	return m.mapEntity("comment", source, id, sha(raw), raw)
}

// importEvent keeps a raw usage observation exactly as recorded. A repeated idempotencyKey
// (or identical keyless content) for the same issue key is counted once.
func (m *importer) importEvent(issueKey string, issueID any, source string, raw json.RawMessage) error {
	var probe struct {
		Key any `json:"idempotencyKey"`
	}
	_ = json.Unmarshal(raw, &probe)
	dedupe := "sha:" + sha(raw)
	if k, ok := probe.Key.(string); ok && k != "" {
		dedupe = "key:" + k
	}
	res, err := m.exec("INSERT OR IGNORE INTO raw_usage_event(id,workspace_id,issue_key,issue_id,source,dedupe_key,payload,run_id) VALUES(?,?,?,?,?,?,?,?)",
		newID(), m.c.WorkspaceID, issueKey, issueID, source, dedupe, string(raw), m.runID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		m.rep.UsageEventsCreated++
	} else {
		m.rep.UsageEventsDuplicate++
	}
	return nil
}

// reconcile proves the arithmetic before commit: everything read was either created or
// recognised as already present, and every source record resolves to a stored entity.
func (m *importer) reconcile(commentsSeen, eventsSeen, eventsBefore int) error {
	r := m.rep
	fail := func(what string) error {
		return domain.Fail("reconcile_failed", "Import did not reconcile ("+what+"); nothing was imported", "")
	}
	if r.IssuesCreated+r.IssuesUnchanged+r.IssuesChangedAtSource != len(m.snap.store.Issues) {
		return fail("issue counts")
	}
	if r.CommentsCreated+r.CommentsExisting != commentsSeen {
		return fail("comment counts")
	}
	if r.UsageEventsCreated+r.UsageEventsDuplicate != eventsSeen {
		return fail("usage event counts")
	}
	var after int
	if err := m.tx.QueryRowContext(m.ctx, "SELECT count(*) FROM raw_usage_event WHERE workspace_id=?", m.c.WorkspaceID).Scan(&after); err != nil {
		return err
	}
	if after-eventsBefore != r.UsageEventsCreated {
		return fail("stored usage events")
	}
	// Every source record must resolve to a stored Tiimi issue, whichever run created it.
	for _, source := range m.issues {
		var n int
		if err := m.tx.QueryRowContext(m.ctx, `SELECT count(*) FROM import_map g JOIN issue i ON i.id=g.entity_id AND i.workspace_id=g.workspace_id
 WHERE g.workspace_id=? AND g.source_kind=? AND g.entity_kind='issue' AND g.source_id=?`, m.c.WorkspaceID, legacyKind, source).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return fail("issue mapping for " + source)
		}
	}
	return nil
}

// FinalizeLegacy freezes the source store against further legacy writes after a verified,
// current import. It is deliberate and reversible (delete the marker). It does not delete
// or alter any legacy data, and does not claim Tiimi has taken over sessions, queued
// writes or usage collection.
func (s *Service) FinalizeLegacy(ctx context.Context, c domain.Context, in domain.LegacyFinalizeRequest) (res domain.LegacyFinalizeResult, err error) {
	if err = requireHuman(c); err != nil {
		return
	}
	if in.Confirm != domain.FreezeConfirmation {
		return res, domain.Fail("validation_failed", `Set confirm to "`+domain.FreezeConfirmation+`" to freeze the legacy store`, "confirm")
	}
	snap, err := s.readLegacy(in.SourceHome)
	if err != nil {
		return
	}
	if p := snap.preflight; p.OpenSessions+p.PendingOutbox+p.PendingLedgerBatches > 0 {
		return res, domain.Fail("legacy_work_pending", fmt.Sprintf(
			"Legacy tk still has work in flight (open sessions %d, queued writes %d, unposted usage batches %d); finish or flush it first",
			p.OpenSessions, p.PendingOutbox, p.PendingLedgerBatches), "sourceHome")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return
	}
	var runID, backupDir string
	err = tx.QueryRowContext(ctx, "SELECT id,backup_dir FROM import_run WHERE workspace_id=? AND source_kind=? AND source_path=? ORDER BY started_at DESC, rowid DESC LIMIT 1",
		c.WorkspaceID, legacyKind, snap.home).Scan(&runID, &backupDir)
	if errors.Is(err, sql.ErrNoRows) {
		return res, domain.Fail("import_required", "Import this source before freezing it", "sourceHome")
	}
	if err != nil {
		return
	}
	// The source must be exactly what was imported.
	raw, rerr := os.ReadFile(filepath.Join(backupDir, "MANIFEST.json"))
	var m manifest
	if rerr != nil || json.Unmarshal(raw, &m) != nil {
		return res, domain.Fail("import_required", "The import backup manifest is missing or unreadable; import again", "sourceHome")
	}
	imported := map[string]string{}
	for _, f := range m.Files {
		imported[f.Path] = f.SHA256
	}
	for _, f := range snap.files {
		if imported[f.rel] != sha(f.bytes) {
			return res, domain.Fail("source_changed", "The legacy store changed after it was imported ("+f.rel+"); import again, then freeze", "sourceHome")
		}
		delete(imported, f.rel)
	}
	if len(imported) > 0 {
		return res, domain.Fail("source_changed", "Files that were imported no longer exist in the legacy store; import again, then freeze", "sourceHome")
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, "UPDATE import_run SET finalized_at=? WHERE id=?", at, runID); err != nil {
		return
	}
	dir := filepath.Join(snap.home, "local")
	res.RunID = runID
	res.MarkerPath, err = tkstore.WriteMigrationMarker(dir, tkstore.MigrationMarker{WorkspaceID: c.WorkspaceID, RunID: runID, At: at})
	if err != nil {
		return
	}
	if err = tx.Commit(); err != nil {
		os.Remove(res.MarkerPath)
	}
	return
}
