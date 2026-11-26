package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/extimport"
)

// Imports from external trackers (B049). The parsing, mapping and deciding rules are in internal/extimport; this
// file stores what an import did and makes it safe to repeat.
//
// What every function here upholds:
//   - Only a person previews or applies an import, and applies only what they previewed (the preview's digest
//     must be sent back). Nothing here connects to the external tracker: it reads a file the person saved.
//   - A repeat is a no-op. A record is keyed by its source identity; the same payload changes nothing, and the
//     same payload with the same mapping is the same run, so a run that was cut short is resumed by repeating it.
//   - Local work is never overwritten. A record changed at the source is applied only to an issue nobody has
//     edited since the import; otherwise it is a reported conflict and Tiimi's copy is kept.
//   - Nothing is lost silently: records that do not fit are skipped with a reason, what has no home is listed
//     and kept verbatim, and nothing is shortened.
//   - Nothing is invented or promoted: no people are created, and imported work is Triage, Draft, Done or
//     Canceled, never Ready, In progress or In review.
//   - Each chunk of records commits whole, so an interruption leaves complete records and a run that can resume.

type importPlanItem struct {
	it     extimport.Issue
	hash   string
	known  *extimport.Known
	action string
	reason string
	mapped extimport.Mapped
}

type importPlan struct {
	parsed  extimport.Parsed
	mapping extimport.Mapping
	items   []importPlanItem
	preview domain.ImportPreview
	ref     string
	skipped int
}

func toMapping(m domain.ImportMapping) extimport.Mapping {
	return extimport.Mapping{ProjectID: m.ProjectID, Statuses: m.Statuses, Identities: m.Identities, Types: m.Types, Priorities: m.Priorities}
}

func fromMapping(m extimport.Mapping) domain.ImportMapping {
	return domain.ImportMapping{ProjectID: m.ProjectID, Statuses: m.Statuses, Identities: m.Identities, Types: m.Types, Priorities: m.Priorities}
}

func ownerCheck(ctx context.Context, tx *sql.Tx, workspaceID, actorID string) error {
	var kind string
	var active int
	err := tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", actorID, workspaceID).Scan(&kind, &active)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("there is no person %q in this workspace", actorID)
	case err != nil:
		return err
	case kind != "human" || active != 1:
		return fmt.Errorf("%q is not an active person: only a person can be an owner", actorID)
	}
	return nil
}

// buildImportPlan reads and judges a request without writing anything.
func (s *Service) buildImportPlan(ctx context.Context, tx *sql.Tx, c domain.Context, in domain.ImportRequest) (*importPlan, error) {
	src, ok := extimport.SourceByID(in.Source)
	if !ok {
		return nil, domain.Fail("validation_failed", "Unknown source "+in.Source, "source")
	}
	if !src.Supported {
		return nil, domain.FailWith("source_unsupported", src.Name+" cannot be imported into Tiimi yet. "+src.How, "source", map[string]any{"limits": src.Limits})
	}
	if len(in.Payload) == 0 {
		return nil, domain.Fail("validation_failed", "payload is required: the file you saved from the tracker", "payload")
	}
	if len(in.Payload) > extimport.MaxPayloadBytes {
		return nil, domain.Fail("validation_failed", fmt.Sprintf("The file is %d bytes; at most %d can be imported at once", len(in.Payload), extimport.MaxPayloadBytes), "payload")
	}
	mapping := toMapping(in.Mapping)
	var problems []domain.Problem
	for _, p := range mapping.Validate() {
		problems = append(problems, domain.Problem{Field: "mapping", Code: "invalid", Message: p})
	}
	if mapping.ProjectID != "" {
		p, err := loadProject(ctx, tx, c.WorkspaceID, mapping.ProjectID)
		switch {
		case isCode(err, "not_found"):
			problems = append(problems, domain.Problem{Field: "mapping.projectId", Code: "not_found", Message: "There is no project " + mapping.ProjectID})
		case err != nil:
			return nil, err
		case p.ArchivedAt != nil:
			problems = append(problems, domain.Problem{Field: "mapping.projectId", Code: "invalid_state", Message: "The project " + p.Name + " is archived"})
		}
	}
	keys := make([]string, 0, len(mapping.Identities))
	for k := range mapping.Identities {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := ownerCheck(ctx, tx, c.WorkspaceID, strings.TrimSpace(mapping.Identities[k])); err != nil {
			problems = append(problems, domain.Problem{Field: "mapping.identities", Code: "invalid", Message: k + ": " + err.Error()})
		}
	}
	if len(problems) > 0 {
		return nil, domain.ProblemsError(problems)
	}
	parsed, err := extimport.Parse(in.Source, in.Payload, strings.TrimSpace(in.SourceRef))
	if err != nil {
		return nil, domain.Fail("invalid_payload", err.Error(), "payload")
	}
	mj, _ := json.Marshal(fromMapping(mapping))
	digest := sha(append([]byte(in.Source+"\x00"+strings.TrimSpace(in.SourceRef)+"\x00"+sha(in.Payload)+"\x00"), mj...))
	plan := &importPlan{parsed: parsed, mapping: mapping, ref: strings.TrimSpace(in.SourceRef)}
	pv := domain.ImportPreview{Source: in.Source, Digest: digest, Samples: []domain.ImportDecision{}, Skips: []domain.ImportSkip{}, Statuses: []domain.ImportStatusRow{}, People: []domain.ImportPerson{}, Unmapped: map[string]int{}, Warnings: []string{}}
	for _, sk := range parsed.Skipped {
		pv.Skipped++
		if len(pv.Skips) < domain.MaxImportSamples {
			pv.Skips = append(pv.Skips, domain.ImportSkip{SourceID: sk.SourceID, Reason: sk.Reason})
		}
	}
	inFile := map[string]bool{}
	for _, it := range parsed.Issues {
		inFile[it.SourceID] = true
	}
	statusRows := map[string]*domain.ImportStatusRow{}
	people := map[string]*domain.ImportPerson{}
	ids := lowerKeys(mapping.Identities)
	var noParent, started, aliasTaken int
	for _, it := range parsed.Issues {
		pi := importPlanItem{it: it, hash: sha(it.Raw), mapped: extimport.Map(it, mapping)}
		var rec struct {
			hash string
			id   string
			rev  int64
		}
		err := tx.QueryRowContext(ctx, "SELECT payload_hash,issue_id,imported_revision FROM external_record WHERE workspace_id=? AND source=? AND source_id=?", c.WorkspaceID, it.Source, it.SourceID).Scan(&rec.hash, &rec.id, &rec.rev)
		switch {
		case err == nil:
			var cur int64
			if err = tx.QueryRowContext(ctx, "SELECT revision FROM issue WHERE id=?", rec.id).Scan(&cur); err != nil {
				return nil, err
			}
			pi.known = &extimport.Known{Hash: rec.hash, IssueID: rec.id, ImportedRevision: rec.rev, IssueRevision: cur}
		case !errors.Is(err, sql.ErrNoRows):
			return nil, err
		}
		pi.action, pi.reason = extimport.Decide(it, pi.hash, pi.known)
		plan.items = append(plan.items, pi)
		switch pi.action {
		case extimport.ActionCreate:
			pv.Create++
		case extimport.ActionUpdate:
			pv.Update++
		case extimport.ActionUnchanged:
			pv.Unchanged++
		case extimport.ActionConflict:
			pv.Conflict++
		case extimport.ActionSkip:
			pv.Skipped++
			if len(pv.Skips) < domain.MaxImportSamples {
				pv.Skips = append(pv.Skips, domain.ImportSkip{SourceID: it.SourceID, Reason: pi.reason})
			}
		}
		if pi.action != extimport.ActionSkip {
			row := statusRows[strings.ToLower(it.State)]
			if row == nil {
				row = &domain.ImportStatusRow{State: it.State, MapsTo: pi.mapped.Status, Rule: pi.mapped.StatusRule}
				statusRows[strings.ToLower(it.State)] = row
			}
			row.Count++
			if it.StartedAtSource {
				started++
			}
		}
		for _, a := range it.Assignees {
			pr := people[strings.ToLower(a)]
			if pr == nil {
				_, mapped := ids[strings.ToLower(a)]
				pr = &domain.ImportPerson{Name: a, Mapped: mapped}
				people[strings.ToLower(a)] = pr
			}
			pr.Count++
		}
		for _, u := range it.Unmapped {
			pv.Unmapped[u]++
		}
		if pi.action == extimport.ActionCreate {
			if it.ParentSourceID != "" && !inFile[it.ParentSourceID] {
				var n int
				if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM external_record WHERE workspace_id=? AND source=? AND source_id=?", c.WorkspaceID, it.Source, it.ParentSourceID).Scan(&n); err != nil {
					return nil, err
				}
				if n == 0 {
					noParent++
				}
			}
			if it.Alias != "" {
				var n int
				if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM issue_alias WHERE workspace_id=? AND alias=?", c.WorkspaceID, it.Alias).Scan(&n); err != nil {
					return nil, err
				}
				if n > 0 {
					aliasTaken++
				}
			}
		}
		if len(pv.Samples) < domain.MaxImportSamples && pi.action != extimport.ActionUnchanged {
			pv.Samples = append(pv.Samples, sampleOf(pi))
		}
	}
	for _, pi := range plan.items {
		if len(pv.Samples) >= domain.MaxImportSamples {
			break
		}
		if pi.action == extimport.ActionUnchanged {
			pv.Samples = append(pv.Samples, sampleOf(pi))
		}
	}
	for _, r := range statusRows {
		pv.Statuses = append(pv.Statuses, *r)
	}
	sort.Slice(pv.Statuses, func(i, j int) bool { return pv.Statuses[i].State < pv.Statuses[j].State })
	unmappedPeople := 0
	for _, p := range people {
		pv.People = append(pv.People, *p)
		if !p.Mapped {
			unmappedPeople++
		}
	}
	sort.Slice(pv.People, func(i, j int) bool { return strings.ToLower(pv.People[i].Name) < strings.ToLower(pv.People[j].Name) })
	pv.Total = len(parsed.Issues) + len(parsed.Skipped)
	plan.skipped = pv.Skipped
	if unmappedPeople > 0 {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("%d %s in the file %s not mapped to a person, so no one is made the owner for them. Their names are kept in each issue's record.", unmappedPeople, pluralize(unmappedPeople, "assignee", "assignees"), pluralize(unmappedPeople, "is", "are")))
	}
	if started > 0 {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("%d %s started at the source. Imported work is never In progress (that needs a claim), so %s land in Triage; the source's state is kept.", started, pluralize(started, "issue was", "issues were"), pluralize(started, "it lands", "they land")))
	}
	if noParent > 0 {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("%d %s a parent that is not in this file or an earlier import, so %s imported without a parent.", noParent, pluralize(noParent, "issue names", "issues name"), pluralize(noParent, "it is", "they are")))
	}
	if aliasTaken > 0 {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("%d %s already belongs to a different Tiimi issue, so %s imported without it.", aliasTaken, pluralize(aliasTaken, "identifier", "identifiers"), pluralize(aliasTaken, "that issue is", "those issues are")))
	}
	if pv.Conflict > 0 {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("%d %s at the source after Tiimi's copy was edited. Tiimi's copy is kept; the source's newer version is kept in its record.", pv.Conflict, pluralize(pv.Conflict, "issue changed", "issues changed")))
	}
	if len(pv.Unmapped) > 0 {
		pv.Warnings = append(pv.Warnings, "Some fields have no home in Tiimi (listed below). They are not lost: each issue keeps the source's whole record.")
	}
	var run domain.ImportRun
	if r, err := s.loadImportRun(ctx, tx, c.WorkspaceID, digest); err == nil && r.State == "completed" {
		run = r
		pv.AlreadyApplied = &run
	} else if err != nil && !isCode(err, "not_found") {
		return nil, err
	}
	plan.preview = pv
	return plan, nil
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func lowerKeys(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return out
}

func sampleOf(pi importPlanItem) domain.ImportDecision {
	d := domain.ImportDecision{SourceID: pi.it.SourceID, Ref: pi.it.Ref, Title: pi.it.Title, Action: pi.action, Reason: pi.reason, ExternalStatus: pi.it.State, Status: pi.mapped.Status, Type: pi.mapped.Type, Priority: pi.mapped.Priority}
	if pi.known != nil {
		d.IssueID = pi.known.IssueID
	}
	return d
}

// PreviewImport judges a file and says exactly what applying it would do. It writes nothing.
func (s *Service) PreviewImport(ctx context.Context, c domain.Context, in domain.ImportRequest) (domain.ImportPreview, error) {
	if err := requireHuman(c); err != nil {
		return domain.ImportPreview{}, domain.Fail("permission_denied", "Only a person can import work", "actor")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.ImportPreview{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.ImportPreview{}, err
	}
	plan, err := s.buildImportPlan(ctx, tx, c, in)
	if err != nil {
		return domain.ImportPreview{}, err
	}
	return plan.preview, nil
}

// ImportSources lists every tracker Tiimi knows about and what it can do with each.
func (s *Service) ImportSources(ctx context.Context, c domain.Context) ([]extimport.Source, error) {
	if err := requireHuman(c); err != nil {
		return nil, domain.Fail("permission_denied", "Only a person can import work", "actor")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	return extimport.Sources(), nil
}

func (s *Service) loadImportRun(ctx context.Context, tx *sql.Tx, workspaceID, digest string) (domain.ImportRun, error) {
	return scanImportRun(tx.QueryRowContext(ctx, "SELECT "+runImportCols+" FROM external_import_run WHERE workspace_id=? AND digest=?", workspaceID, digest))
}

const runImportCols = "id,source,source_ref,digest,state,total,created_n,updated_n,unchanged_n,conflict_n,skipped_n,next_index,mapping,warnings,skipped,error,started_ms,finished_ms,started_by"

func scanImportRun(row scanner) (domain.ImportRun, error) {
	var r domain.ImportRun
	var mapping, warnings, skipped string
	var started int64
	var finished sql.NullInt64
	var next int
	err := row.Scan(&r.ID, &r.Source, &r.SourceRef, &r.Digest, &r.State, &r.Total, &r.Created, &r.Updated, &r.Unchanged, &r.Conflicts, &r.Skipped, &next, &mapping, &warnings, &skipped, &r.Error, &started, &finished, &r.StartedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.Fail("not_found", "Import not found", "id")
	}
	if err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(mapping), &r.Mapping)
	if json.Unmarshal([]byte(warnings), &r.Warnings) != nil || r.Warnings == nil {
		r.Warnings = []string{}
	}
	if json.Unmarshal([]byte(skipped), &r.Skips) != nil || r.Skips == nil {
		r.Skips = []domain.ImportSkip{}
	}
	r.Done = next
	r.StartedAt = msStamp(started)
	if finished.Valid {
		v := msStamp(finished.Int64)
		r.Finished = &v
	}
	return r, nil
}

// ApplyImport writes what a preview said, in chunks that each commit whole. Repeating a finished apply returns
// its result; repeating one that was cut short resumes it.
func (s *Service) ApplyImport(ctx context.Context, c domain.Context, in domain.ImportRequest) (domain.ImportRun, error) {
	var zero domain.ImportRun
	if err := requireHuman(c); err != nil {
		return zero, domain.Fail("permission_denied", "Only a person can import work", "actor")
	}
	if len(in.OperationID) < 8 || len(in.OperationID) > 128 {
		return zero, domain.Fail("validation_failed", "Operation ID must contain 8–128 bytes", "operationId")
	}
	s.importMu.Lock()
	defer s.importMu.Unlock()
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return zero, err
	}
	plan, err := s.buildImportPlan(ctx, tx, c, in)
	tx.Rollback()
	if err != nil {
		return zero, err
	}
	switch {
	case in.ExpectedDigest == "":
		return zero, domain.Fail("preview_required", "Preview the import first, then apply exactly what you saw by sending its digest as expectedDigest", "expectedDigest")
	case in.ExpectedDigest != plan.preview.Digest:
		return zero, domain.Fail("stale_preview", "The file or the mapping is not the one that was previewed, or Tiimi's issues changed since; preview again", "expectedDigest")
	}
	runID := "imp_" + plan.preview.Digest[:20]
	now := s.nowMS()
	if err = s.startImportRun(ctx, c, runID, in, plan, now); err != nil {
		return zero, err
	}
	run, err := s.importRunByID(ctx, c, runID)
	if err != nil {
		return zero, err
	}
	if run.State == "completed" {
		return run, nil
	}
	for run.Done < len(plan.items) {
		end := run.Done + domain.ImportChunk
		if end > len(plan.items) {
			end = len(plan.items)
		}
		if err = s.importChunk(ctx, c, runID, plan, run.Done, end); err != nil {
			s.failImportRun(ctx, c, runID, err)
			return zero, err
		}
		if run, err = s.importRunByID(ctx, c, runID); err != nil {
			return zero, err
		}
	}
	if err = s.finishImportRun(ctx, c, runID, plan); err != nil {
		s.failImportRun(ctx, c, runID, err)
		return zero, err
	}
	return s.importRunByID(ctx, c, runID)
}

func (s *Service) importRunByID(ctx context.Context, c domain.Context, id string) (domain.ImportRun, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.ImportRun{}, err
	}
	defer tx.Rollback()
	return scanImportRun(tx.QueryRowContext(ctx, "SELECT "+runImportCols+" FROM external_import_run WHERE id=? AND workspace_id=?", id, c.WorkspaceID))
}

func (s *Service) startImportRun(ctx context.Context, c domain.Context, runID string, in domain.ImportRequest, plan *importPlan, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	mj, _ := json.Marshal(fromMapping(plan.mapping))
	wj, _ := json.Marshal(plan.preview.Warnings)
	skips := plan.preview.Skips
	if len(skips) > domain.MaxImportSkipsStored {
		skips = skips[:domain.MaxImportSkipsStored]
	}
	sj, _ := json.Marshal(skips)
	if _, err = tx.ExecContext(ctx, `INSERT INTO external_import_run(id,workspace_id,source,source_ref,digest,operation_id,state,total,skipped_n,mapping,warnings,skipped,started_ms,started_by)
 VALUES(?,?,?,?,?,?,'running',?,?,?,?,?,?,?) ON CONFLICT(workspace_id,digest) DO UPDATE SET state=CASE WHEN state='completed' THEN state ELSE 'running' END, error=CASE WHEN state='completed' THEN error ELSE '' END`,
		runID, c.WorkspaceID, in.Source, plan.ref, plan.preview.Digest, in.OperationID, plan.preview.Total, plan.skipped, string(mj), string(wj), string(sj), now, c.Actor.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) failImportRun(ctx context.Context, c domain.Context, runID string, cause error) {
	msg := cause.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	_, _ = s.db.ExecContext(ctx, "UPDATE external_import_run SET state='failed',error=? WHERE id=? AND workspace_id=? AND state<>'completed'", msg, runID, c.WorkspaceID)
}

// importChunk applies records [from,to) in one transaction and records how far the run got in the same one.
func (s *Service) importChunk(ctx context.Context, c domain.Context, runID string, plan *importPlan, from, to int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	var created, updated, unchanged, conflicts int
	now := s.nowMS()
	for _, pi := range plan.items[from:to] {
		act, err := s.applyOne(ctx, tx, c, runID, plan, pi, now)
		if err != nil {
			return fmt.Errorf("%s: %w", pi.it.Ref, err)
		}
		switch act {
		case extimport.ActionCreate:
			created++
		case extimport.ActionUpdate:
			updated++
		case extimport.ActionConflict:
			conflicts++
		case extimport.ActionUnchanged:
			unchanged++
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE external_import_run SET created_n=created_n+?,updated_n=updated_n+?,unchanged_n=unchanged_n+?,conflict_n=conflict_n+?,next_index=? WHERE id=?", created, updated, unchanged, conflicts, to, runID); err != nil {
		return err
	}
	return tx.Commit()
}

func stampFrom(ext string) string {
	t, err := time.Parse(time.RFC3339, ext)
	if err != nil {
		return ""
	}
	return stamp(t)
}

func jsonList(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func addImportEvent(ctx context.Context, tx *sql.Tx, c domain.Context, it extimport.Issue, runID, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO external_record_event(workspace_id,source,source_id,run_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?,?,?)", c.WorkspaceID, it.Source, it.SourceID, runID, at, c.Actor.ID, kind, string(raw))
	return err
}

// applyOne judges the record again against what the database holds now, then acts. Re-judging inside the
// transaction is what makes a repeat, a resume and a concurrent edit all safe.
func (s *Service) applyOne(ctx context.Context, tx *sql.Tx, c domain.Context, runID string, plan *importPlan, pi importPlanItem, now int64) (string, error) {
	it := pi.it
	var known *extimport.Known
	var recHash, issueID string
	var impRev, cur int64
	err := tx.QueryRowContext(ctx, "SELECT payload_hash,issue_id,imported_revision FROM external_record WHERE workspace_id=? AND source=? AND source_id=?", c.WorkspaceID, it.Source, it.SourceID).Scan(&recHash, &issueID, &impRev)
	switch {
	case err == nil:
		if err = tx.QueryRowContext(ctx, "SELECT revision FROM issue WHERE id=?", issueID).Scan(&cur); err != nil {
			return "", err
		}
		known = &extimport.Known{Hash: recHash, IssueID: issueID, ImportedRevision: impRev, IssueRevision: cur}
	case !errors.Is(err, sql.ErrNoRows):
		return "", err
	}
	action, reason := extimport.Decide(it, pi.hash, known)
	switch action {
	case extimport.ActionCreate:
		if err = s.createImported(ctx, tx, c, runID, plan, pi, now); err != nil {
			return "", err
		}
	case extimport.ActionUpdate:
		if err = s.updateImported(ctx, tx, c, runID, pi, known, now); err != nil {
			return "", err
		}
	case extimport.ActionConflict:
		if _, err = tx.ExecContext(ctx, `UPDATE external_record SET run_id=?,payload_hash=?,raw=?,unmapped=?,ref=?,url=?,external_status=?,started_at_source=?,labels=?,assignees=?,creator=?,external_updated=?,diverged=1,updated_ms=?
 WHERE workspace_id=? AND source=? AND source_id=?`, runID, pi.hash, string(it.Raw), jsonList(it.Unmapped), it.Ref, it.URL, it.State, b2i(it.StartedAtSource), jsonList(it.Labels), jsonList(it.Assignees), it.Creator, it.UpdatedAt, now, c.WorkspaceID, it.Source, it.SourceID); err != nil {
			return "", err
		}
		if err = addImportEvent(ctx, tx, c, it, runID, "conflict", map[string]any{"ref": it.Ref, "reason": reason}, now); err != nil {
			return "", err
		}
	}
	return action, nil
}

func (s *Service) createImported(ctx context.Context, tx *sql.Tx, c domain.Context, runID string, plan *importPlan, pi importPlanItem, now int64) error {
	it, mp := pi.it, pi.mapped
	var n int64
	if err := tx.QueryRowContext(ctx, "UPDATE workspace SET counter=counter+1 WHERE id=? RETURNING counter", c.WorkspaceID).Scan(&n); err != nil {
		return err
	}
	rank, err := nextRank(ctx, tx, c.WorkspaceID, mp.Priority, "")
	if err != nil {
		return err
	}
	created := stampFrom(it.CreatedAt)
	if created == "" {
		created = stamp(time.UnixMilli(now))
	}
	updated := stampFrom(it.UpdatedAt)
	if updated == "" {
		updated = created
	}
	// The source's creator is not a person Tiimi knows. The importing person is recorded as creator by
	// convention; origin='import' marks that this is not a fact about who made the work.
	issue := domain.Issue{ID: newID(), Identifier: fmt.Sprintf("TI-%d", n), WorkspaceID: c.WorkspaceID, Title: it.Title, Description: it.Body, Status: mp.Status, CreatorID: c.Actor.ID,
		Revision: 1, CreatedAt: created, UpdatedAt: updated, Type: mp.Type, Priority: mp.Priority, Rank: rank, Acceptance: []string{}, WorkKind: domain.WorkOther, CustomFields: map[string]any{}}
	var owner, project any
	if mp.OwnerID != "" {
		o := mp.OwnerID
		issue.OwnerID, owner = &o, o
	}
	if plan.mapping.ProjectID != "" {
		p := plan.mapping.ProjectID
		issue.ProjectID, project = &p, p
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO issue(id,identifier,workspace_id,title,description,status,creator_id,owner_id,project_id,revision,created_at,updated_at,origin,type,priority,rank) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'import',?,?,?)",
		issue.ID, issue.Identifier, issue.WorkspaceID, issue.Title, issue.Description, issue.Status, issue.CreatorID, owner, project, issue.Revision, issue.CreatedAt, issue.UpdatedAt, issue.Type, issue.Priority, issue.Rank); err != nil {
		return err
	}
	if err = recordHistory(ctx, tx, c, issue, s.nowMS()); err != nil {
		return err
	}
	if it.Alias != "" {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO issue_alias(workspace_id,alias,issue_id,source) VALUES(?,?,?,?)", c.WorkspaceID, it.Alias, issue.ID, it.Source); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO external_record(workspace_id,source,source_id,issue_id,first_run_id,run_id,payload_hash,raw,unmapped,ref,url,external_status,started_at_source,labels,assignees,creator,external_updated,imported_revision,diverged,imported_ms,updated_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?)`, c.WorkspaceID, it.Source, it.SourceID, issue.ID, runID, runID, pi.hash, string(it.Raw), jsonList(it.Unmapped), it.Ref, it.URL, it.State, b2i(it.StartedAtSource),
		jsonList(it.Labels), jsonList(it.Assignees), it.Creator, it.UpdatedAt, issue.Revision, now, now); err != nil {
		return err
	}
	return addImportEvent(ctx, tx, c, it, runID, "created", map[string]any{"ref": it.Ref, "identifier": issue.Identifier, "status": issue.Status}, now)
}

func (s *Service) updateImported(ctx context.Context, tx *sql.Tx, c domain.Context, runID string, pi importPlanItem, known *extimport.Known, now int64) error {
	it, mp := pi.it, pi.mapped
	issue, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", known.IssueID))
	if err != nil {
		return err
	}
	if issue.Revision != known.ImportedRevision {
		return domain.Fail("conflict", "The issue was edited while the import ran", "")
	}
	rank := issue.Rank
	if issue.Priority != mp.Priority {
		if rank, err = nextRank(ctx, tx, c.WorkspaceID, mp.Priority, issue.ID); err != nil {
			return err
		}
	}
	issue.Title, issue.Description, issue.Status, issue.Type, issue.Priority, issue.Rank = it.Title, it.Body, mp.Status, mp.Type, mp.Priority, rank
	issue.Revision++
	issue.UpdatedAt = stamp(time.UnixMilli(now))
	if _, err = tx.ExecContext(ctx, "UPDATE issue SET title=?,description=?,status=?,type=?,priority=?,rank=?,revision=?,updated_at=? WHERE id=?",
		issue.Title, issue.Description, issue.Status, issue.Type, issue.Priority, issue.Rank, issue.Revision, issue.UpdatedAt, issue.ID); err != nil {
		return err
	}
	if err = recordHistory(ctx, tx, c, issue, s.nowMS()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE external_record SET run_id=?,payload_hash=?,raw=?,unmapped=?,ref=?,url=?,external_status=?,started_at_source=?,labels=?,assignees=?,creator=?,external_updated=?,imported_revision=?,diverged=0,updated_ms=?
 WHERE workspace_id=? AND source=? AND source_id=?`, runID, pi.hash, string(it.Raw), jsonList(it.Unmapped), it.Ref, it.URL, it.State, b2i(it.StartedAtSource), jsonList(it.Labels), jsonList(it.Assignees), it.Creator, it.UpdatedAt, issue.Revision, now, c.WorkspaceID, it.Source, it.SourceID); err != nil {
		return err
	}
	return addImportEvent(ctx, tx, c, it, runID, "updated", map[string]any{"ref": it.Ref, "status": issue.Status}, now)
}

// finishImportRun links parents for the issues this run created (a parent may come later in the file than its
// child, so this waits until every record exists), notes what could not be linked, and closes the run.
func (s *Service) finishImportRun(ctx context.Context, c domain.Context, runID string, plan *importPlan) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	var warnings []string
	now := s.nowMS()
	for _, pi := range plan.items {
		it := pi.it
		if it.ParentSourceID == "" || pi.action == extimport.ActionSkip {
			continue
		}
		var childID string
		var firstRun string
		if err = tx.QueryRowContext(ctx, "SELECT issue_id,first_run_id FROM external_record WHERE workspace_id=? AND source=? AND source_id=?", c.WorkspaceID, it.Source, it.SourceID).Scan(&childID, &firstRun); err != nil || firstRun != runID {
			continue // only the issues this run created are linked; an issue that existed keeps its own place
		}
		var parentID string
		if err = tx.QueryRowContext(ctx, "SELECT issue_id FROM external_record WHERE workspace_id=? AND source=? AND source_id=?", c.WorkspaceID, it.Source, it.ParentSourceID).Scan(&parentID); err != nil {
			continue // the preview already said this parent is not known
		}
		if w, err := s.linkImportedParent(ctx, tx, c, childID, parentID, it.Ref, now); err != nil {
			return err
		} else if w != "" {
			warnings = append(warnings, w)
		}
	}
	if len(warnings) > 0 {
		var cur string
		if err = tx.QueryRowContext(ctx, "SELECT warnings FROM external_import_run WHERE id=?", runID).Scan(&cur); err != nil {
			return err
		}
		var all []string
		_ = json.Unmarshal([]byte(cur), &all)
		all = append(all, warnings...)
		wj, _ := json.Marshal(all)
		if _, err = tx.ExecContext(ctx, "UPDATE external_import_run SET warnings=? WHERE id=?", string(wj), runID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE external_import_run SET state='completed',finished_ms=?,error='' WHERE id=?", now, runID); err != nil {
		return err
	}
	return tx.Commit()
}

// linkImportedParent sets a parent if it is allowed, and says why not if it is not. It keeps the imported
// revision in step so the issue still counts as untouched.
func (s *Service) linkImportedParent(ctx context.Context, tx *sql.Tx, c domain.Context, childID, parentID, ref string, now int64) (string, error) {
	child, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", childID))
	if err != nil {
		return "", err
	}
	parent, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM issue i WHERE i.id=?", parentID))
	if err != nil {
		return "", err
	}
	if child.ParentID != nil || childID == parentID {
		return "", nil
	}
	ancestors, cursor := 0, parent.ParentID
	for cursor != nil && ancestors <= domain.MaxAncestors+1 {
		if *cursor == childID {
			return ref + " was imported without a parent: linking it would make a loop", nil
		}
		var next *string
		if err = tx.QueryRowContext(ctx, "SELECT parent_id FROM issue WHERE id=?", *cursor).Scan(&next); err != nil {
			return "", err
		}
		ancestors++
		cursor = next
	}
	if err = domain.ValidateHierarchy(child.Type, parent.Type, ancestors, 0); err != nil {
		return ref + " was imported without a parent: " + err.Error(), nil
	}
	child.ParentID = &parentID
	child.Revision++
	child.UpdatedAt = stamp(time.UnixMilli(now))
	if _, err = tx.ExecContext(ctx, "UPDATE issue SET parent_id=?,revision=?,updated_at=? WHERE id=?", parentID, child.Revision, child.UpdatedAt, childID); err != nil {
		return "", err
	}
	if err = recordHistory(ctx, tx, c, child, s.nowMS()); err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "UPDATE external_record SET imported_revision=? WHERE issue_id=?", child.Revision, childID)
	return "", err
}

// ImportRuns lists past imports, newest first.
func (s *Service) ImportRuns(ctx context.Context, c domain.Context) ([]domain.ImportRun, error) {
	if err := requireHuman(c); err != nil {
		return nil, domain.Fail("permission_denied", "Only a person can see imports", "actor")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+runImportCols+" FROM external_import_run WHERE workspace_id=? ORDER BY started_ms DESC, id LIMIT 50", c.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ImportRun{}
	for rows.Next() {
		r, err := scanImportRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadExternalOrigin reads where an imported issue came from, or nil for work that was not imported.
func loadExternalOrigin(ctx context.Context, tx *sql.Tx, issueID string) (*domain.ExternalOrigin, error) {
	var o domain.ExternalOrigin
	var labels, assignees, unmapped string
	var started, diverged int
	var imported, updated int64
	err := tx.QueryRowContext(ctx, `SELECT source,source_id,ref,url,external_status,started_at_source,labels,assignees,creator,unmapped,first_run_id,imported_ms,updated_ms,diverged FROM external_record WHERE issue_id=?`, issueID).
		Scan(&o.Source, &o.SourceID, &o.Ref, &o.URL, &o.ExternalStatus, &started, &labels, &assignees, &o.Creator, &unmapped, &o.RunID, &imported, &updated, &diverged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o.StartedAtSrc, o.Diverged = started == 1, diverged == 1
	for _, p := range []struct {
		raw string
		dst *[]string
	}{{labels, &o.Labels}, {assignees, &o.Assignees}, {unmapped, &o.Unmapped}} {
		if json.Unmarshal([]byte(p.raw), p.dst) != nil || *p.dst == nil {
			*p.dst = []string{}
		}
	}
	o.ImportedAt, o.UpdatedAt = msStamp(imported), msStamp(updated)
	return &o, nil
}
