package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/domain"
)

// The usage ledger (B031).
//
// Every source's report is kept verbatim as an observation. Observations of the same provider
// request collapse into one canonical event, so a request seen by two collectors is counted once;
// when they disagree the event is flagged and the most trusted source's numbers are used, never a
// sum. Tokens are stored and summed; money is derived later (B032) and is not computed here.
//
// Attribution is by session binding: usage names a (harness, session) and that session is bound to
// exactly one attempt, within that attempt's time window. Usage that cannot be attributed is kept
// as unattributed with the reason, never dropped and never guessed onto an issue.
// Recording needs no operation ID: (source, sourceEventId) is the idempotency key, so a collector
// can resend freely.

const usageEventCols = `e.rowid,e.id,e.canonical_key,e.harness,e.provider,e.model,e.session_external_id,e.occurred_ms,
 e.fresh_input,e.cache_read,e.cache_write_5m,e.cache_write_1h,e.output,e.reasoning,e.inclusive,e.granularity,e.replies,e.conflict,
 (SELECT count(*) FROM usage_observation o WHERE o.event_id=e.id),
 e.issue_id,e.attempt_id,e.session_id,e.attribution,e.unattributed_reason`

func nullInt(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func ptrInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func scanUsageEvent(row scanner) (domain.UsageEvent, error) {
	var e domain.UsageEvent
	var occurred int64
	var fresh, cr, w5, w1, out, reasoning, replies sql.NullInt64
	var inclusive, conflict int
	var issue, attempt, session sql.NullString
	if err := row.Scan(&e.Seq, &e.ID, &e.CanonicalKey, &e.Harness, &e.Provider, &e.Model, &e.SessionExternalID, &occurred,
		&fresh, &cr, &w5, &w1, &out, &reasoning, &inclusive, &e.Granularity, &replies, &conflict, &e.Observations,
		&issue, &attempt, &session, &e.Attribution, &e.UnattributedReason); err != nil {
		return e, err
	}
	e.OccurredAt = msStamp(occurred)
	e.Tokens = domain.Tokens{FreshInput: ptrInt(fresh), CacheRead: ptrInt(cr), CacheWrite5m: ptrInt(w5), CacheWrite1h: ptrInt(w1), Output: ptrInt(out), Reasoning: ptrInt(reasoning)}
	e.Inclusive, e.Conflict = inclusive == 1, conflict == 1
	if replies.Valid {
		n := int(replies.Int64)
		e.Replies = &n
	}
	for _, p := range []struct {
		src sql.NullString
		dst **string
	}{{issue, &e.IssueID}, {attempt, &e.AttemptID}, {session, &e.SessionID}} {
		if p.src.Valid {
			v := p.src.String
			*p.dst = &v
		}
	}
	return e, nil
}

func (s *Service) loadUsageEvent(ctx context.Context, tx *sql.Tx, workspaceID, id string) (domain.UsageEvent, error) {
	e, err := scanUsageEvent(tx.QueryRowContext(ctx, "SELECT "+usageEventCols+" FROM usage_event e WHERE e.id=? AND e.workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return e, domain.Fail("not_found", "Usage event not found", "eventId")
	}
	if err != nil {
		return e, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT source FROM usage_observation WHERE event_id=? ORDER BY source", id)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	e.Sources = []string{}
	for rows.Next() {
		var src string
		if err = rows.Scan(&src); err != nil {
			return e, err
		}
		e.Sources = append(e.Sources, src)
	}
	return e, rows.Err()
}

type attribution struct {
	attribution, reason string
	issueID, attemptID  string
	sessionRowID        string
}

// attribute decides where usage is charged. explicit is an attempt the reporter named. It never
// guesses: without a bound session inside the attempt's window the usage stays unattributed.
func (s *Service) attribute(ctx context.Context, tx *sql.Tx, c domain.Context, harness, session, explicit string, occurredMS int64) (attribution, error) {
	skew := domain.WindowSkew.Milliseconds()
	agent := c.Actor.Kind == "agent" // the internal system actor and people are not limited to their own attempts
	var bound struct {
		id, attemptID string
		ok            bool
	}
	if session != "" {
		err := tx.QueryRowContext(ctx, "SELECT id,attempt_id FROM attempt_session WHERE workspace_id=? AND harness=? AND external_id=?", c.WorkspaceID, harness, session).Scan(&bound.id, &bound.attemptID)
		if err == nil {
			bound.ok = true
		} else if !errors.Is(err, sql.ErrNoRows) {
			return attribution{}, err
		}
	}
	if explicit != "" {
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, explicit)
		if err != nil {
			return attribution{}, err
		}
		if agent && a.actorID != c.Actor.ID {
			return attribution{}, domain.Fail("permission_denied", "An agent can report usage only for its own attempts", "attemptId")
		}
		if bound.ok && bound.attemptID != a.id {
			return attribution{}, domain.FailWith("attribution_conflict", "That session is bound to a different attempt", "attemptId", map[string]any{"sessionAttemptId": bound.attemptID})
		}
		out := attribution{attribution: domain.AttributionAttempt, issueID: a.issueID, attemptID: a.id}
		if bound.ok {
			out.sessionRowID = bound.id
		}
		return out, nil
	}
	switch {
	case session == "":
		return attribution{attribution: domain.AttributionUnattributed, reason: domain.UnattributedNoSession}, nil
	case !bound.ok:
		return attribution{attribution: domain.AttributionUnattributed, reason: domain.UnattributedNotBound}, nil
	}
	a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, bound.attemptID)
	if err != nil {
		return attribution{}, err
	}
	end := s.nowMS()
	if a.ended.Valid {
		end = a.ended.Int64
	}
	if occurredMS < a.started-skew || occurredMS > end+skew {
		return attribution{attribution: domain.AttributionUnattributed, reason: domain.UnattributedOutsideWindow}, nil
	}
	if agent && a.actorID != c.Actor.ID {
		return attribution{}, domain.Fail("permission_denied", "An agent can report usage only for its own attempts", "sessionExternalId")
	}
	return attribution{attribution: domain.AttributionAttempt, issueID: a.issueID, attemptID: a.id, sessionRowID: bound.id}, nil
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// recordUsage records one observation inside tx.
func (s *Service) recordUsage(ctx context.Context, tx *sql.Tx, c domain.Context, in domain.RecordUsage) (domain.UsageRecorded, error) {
	var zero domain.UsageRecorded
	if err := domain.ValidateUsageIdentity(in); err != nil {
		return zero, err
	}
	source := strings.TrimSpace(in.Source)
	if c.Actor.Kind == "agent" {
		if source != "" && source != "agent-report" {
			return zero, domain.Fail("permission_denied", "An agent reports usage as agent-report; other sources are for the collector's owner", "source")
		}
		source = "agent-report"
	}
	if source == "" {
		return zero, domain.Fail("validation_failed", "source is required; one of: "+strings.Join(domain.KnownSources(), ", "), "source")
	}
	trust, ok := domain.SourceTrust(source)
	if !ok {
		return zero, domain.Fail("validation_failed", "Unknown source; one of: "+strings.Join(domain.KnownSources(), ", "), "source")
	}
	harness, sourceEventID := strings.TrimSpace(in.Harness), strings.TrimSpace(in.SourceEventID)
	session, requestID := strings.TrimSpace(in.SessionExternalID), strings.TrimSpace(in.RequestID)
	occurred, err := domain.ParseOccurred(in.OccurredAt, time.UnixMilli(s.nowMS()))
	if err != nil {
		return zero, err
	}
	gran := in.Granularity
	if gran == "" {
		gran = domain.GranularityRequest
	}
	if gran == domain.GranularityRequest && in.Replies != nil && *in.Replies != 1 {
		return zero, domain.Fail("validation_failed", "A request-level event has one reply; use granularity batch for a sum", "replies")
	}
	tokens, err := domain.NormalizeUsage(in.Shape, in.Usage)
	if err != nil {
		return zero, err
	}
	if !tokens.Known() {
		return zero, domain.Fail("validation_failed", "The report contains no token counts", "usage")
	}
	raw := in.Raw
	if len(raw) == 0 {
		raw, _ = json.Marshal(in.Usage)
	}
	if len(raw) > domain.MaxUsageRaw || !json.Valid(raw) {
		return zero, domain.Fail("validation_failed", fmt.Sprintf("raw must be valid JSON of at most %d bytes", domain.MaxUsageRaw), "raw")
	}

	// The same observation delivered again changes nothing.
	var existingEvent string
	err = tx.QueryRowContext(ctx, "SELECT event_id FROM usage_observation WHERE workspace_id=? AND source=? AND source_event_id=?", c.WorkspaceID, source, sourceEventID).Scan(&existingEvent)
	if err == nil {
		e, err := s.loadUsageEvent(ctx, tx, c.WorkspaceID, existingEvent)
		return domain.UsageRecorded{Event: e, Duplicate: true}, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}

	attr, err := s.attribute(ctx, tx, c, harness, session, strings.TrimSpace(in.AttemptID), occurred.UnixMilli())
	if err != nil {
		return zero, err
	}
	key := domain.CanonicalKey(in.Provider, requestID, harness, session, occurred, in.Model, tokens, source, sourceEventID)
	obsID, now := newID(), s.nowMS()
	var replies any
	if in.Replies != nil {
		replies = *in.Replies
	}
	incl := 0
	if in.Inclusive {
		incl = 1
	}

	var eventID string
	created := false
	err = tx.QueryRowContext(ctx, "SELECT id FROM usage_event WHERE workspace_id=? AND canonical_key=?", c.WorkspaceID, key).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		eventID, created = newID(), true
		if _, err = tx.ExecContext(ctx, `INSERT INTO usage_event(id,workspace_id,canonical_key,harness,provider,model,session_external_id,occurred_ms,
 fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning,inclusive,granularity,replies,chosen_observation_id,conflict,
 issue_id,attempt_id,session_id,attribution,unattributed_reason,created_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?,?,?,?,?)`,
			eventID, c.WorkspaceID, key, harness, strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), session, occurred.UnixMilli(),
			nullInt(tokens.FreshInput), nullInt(tokens.CacheRead), nullInt(tokens.CacheWrite5m), nullInt(tokens.CacheWrite1h), nullInt(tokens.Output), nullInt(tokens.Reasoning),
			incl, gran, replies, obsID, nullStr(attr.issueID), nullStr(attr.attemptID), nullStr(attr.sessionRowID), attr.attribution, attr.reason, now); err != nil {
			return zero, err
		}
	} else if err != nil {
		return zero, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO usage_observation(id,workspace_id,event_id,source,source_event_id,trust,reported_by,observed_ms,occurred_ms,model,provider,
 inclusive,granularity,replies,fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning,raw) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		obsID, c.WorkspaceID, eventID, source, sourceEventID, trust, c.Actor.ID, now, occurred.UnixMilli(), strings.TrimSpace(in.Model), strings.TrimSpace(in.Provider),
		incl, gran, replies, nullInt(tokens.FreshInput), nullInt(tokens.CacheRead), nullInt(tokens.CacheWrite5m), nullInt(tokens.CacheWrite1h), nullInt(tokens.Output), nullInt(tokens.Reasoning), string(raw)); err != nil {
		return zero, err
	}
	if !created {
		if err = s.reconcileObservations(ctx, tx, eventID); err != nil {
			return zero, err
		}
	}
	e, err := s.loadUsageEvent(ctx, tx, c.WorkspaceID, eventID)
	return domain.UsageRecorded{Event: e, Created: created, Deduplicated: !created}, err
}

// reconcileObservations recomputes an event's conflict flag and chosen numbers from all its
// observations: the most trusted observation wins (earliest on a tie), and the flag is set when
// any two disagree on a category both report. Observations are never summed.
func (s *Service) reconcileObservations(ctx context.Context, tx *sql.Tx, eventID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,trust,model,provider,inclusive,granularity,replies,fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning
 FROM usage_observation WHERE event_id=? ORDER BY trust DESC, observed_ms ASC, id ASC`, eventID)
	if err != nil {
		return err
	}
	type obs struct {
		id, model, provider, gran string
		trust, inclusive          int
		replies                   sql.NullInt64
		tokens                    domain.Tokens
	}
	var all []obs
	for rows.Next() {
		var o obs
		var f, cr, w5, w1, out, r sql.NullInt64
		if err = rows.Scan(&o.id, &o.trust, &o.model, &o.provider, &o.inclusive, &o.gran, &o.replies, &f, &cr, &w5, &w1, &out, &r); err != nil {
			rows.Close()
			return err
		}
		o.tokens = domain.Tokens{FreshInput: ptrInt(f), CacheRead: ptrInt(cr), CacheWrite5m: ptrInt(w5), CacheWrite1h: ptrInt(w1), Output: ptrInt(out), Reasoning: ptrInt(r)}
		all = append(all, o)
	}
	rows.Close()
	if len(all) == 0 {
		return nil
	}
	conflict := 0
	for i := range all {
		for j := i + 1; j < len(all); j++ {
			if domain.TokensConflict(all[i].tokens, all[j].tokens) {
				conflict = 1
			}
		}
	}
	best := all[0]
	var replies any
	if best.replies.Valid {
		replies = best.replies.Int64
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_event SET fresh_input=?,cache_read=?,cache_write_5m=?,cache_write_1h=?,output=?,reasoning=?,inclusive=?,granularity=?,replies=?,
 chosen_observation_id=?,conflict=?,model=CASE WHEN ?<>'' THEN ? ELSE model END,provider=CASE WHEN ?<>'' THEN ? ELSE provider END WHERE id=?`,
		nullInt(best.tokens.FreshInput), nullInt(best.tokens.CacheRead), nullInt(best.tokens.CacheWrite5m), nullInt(best.tokens.CacheWrite1h), nullInt(best.tokens.Output), nullInt(best.tokens.Reasoning),
		best.inclusive, best.gran, replies, best.id, conflict, best.model, best.model, best.provider, best.provider, eventID)
	return err
}

// RecordUsage records one usage observation. See the file comment for the rules.
func (s *Service) RecordUsage(ctx context.Context, c domain.Context, in domain.RecordUsage) (domain.UsageRecorded, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UsageRecorded{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.UsageRecorded{}, err
	}
	res, err := s.recordUsage(ctx, tx, c, in)
	if err != nil {
		return res, err
	}
	if err = tx.Commit(); err != nil {
		return res, err
	}
	if res.Created || res.Deduplicated {
		s.feed.notify()
	}
	return res, nil
}

// RecordUsageBatch records many observations. Each is independent: one bad item is reported with
// its index and the rest are recorded. A collector replays the whole batch after a failure.
func (s *Service) RecordUsageBatch(ctx context.Context, c domain.Context, in domain.RecordUsageBatch) (domain.UsageBatchResult, error) {
	out := domain.UsageBatchResult{Results: []domain.UsageBatchItem{}}
	if len(in.Events) == 0 || len(in.Events) > domain.MaxUsageBatch {
		return out, domain.Fail("validation_failed", fmt.Sprintf("A batch holds 1–%d events", domain.MaxUsageBatch), "events")
	}
	for i, ev := range in.Events {
		r, err := s.RecordUsage(ctx, c, ev)
		item := domain.UsageBatchItem{Index: i}
		var de *domain.Error
		switch {
		case err == nil:
			item.Recorded = &r
			switch {
			case r.Duplicate:
				out.Duplicate++
			case r.Created:
				out.Created++
			default:
				out.Deduplicated++
			}
		case errors.As(err, &de):
			item.Error = de
			out.Failed++
		default:
			return out, err // a storage failure is not an item's fault
		}
		out.Results = append(out.Results, item)
	}
	return out, nil
}

// reattributeSession gives usage that arrived before its session was bound to an attempt to that
// attempt, once the binding exists. Only unattributed usage inside the attempt's window moves;
// usage a person adjusted is never touched.
func (s *Service) reattributeSession(ctx context.Context, tx *sql.Tx, a attemptRow, sessionRowID, harness, external string) error {
	skew := domain.WindowSkew.Milliseconds()
	end := s.nowMS()
	if a.ended.Valid {
		end = a.ended.Int64
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_event SET attribution='attempt',issue_id=?,attempt_id=?,session_id=?,unattributed_reason=''
 WHERE workspace_id=? AND harness=? AND session_external_id=? AND attribution='unattributed' AND occurred_ms>=? AND occurred_ms<=?`,
		a.issueID, a.id, sessionRowID, a.workspaceID, harness, external, a.started-skew, end+skew)
	return err
}

// UsageSummary totals what an issue (or one attempt) has consumed.
func (s *Service) UsageSummary(ctx context.Context, c domain.Context, q domain.UsageQuery) (domain.UsageSummary, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UsageSummary{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return domain.UsageSummary{}, err
	}
	return s.usageSummaryTx(ctx, tx, c, q)
}

// usageSummaryTx is UsageSummary inside a transaction that has already authorized the caller.
func (s *Service) usageSummaryTx(ctx context.Context, tx *sql.Tx, c domain.Context, q domain.UsageQuery) (domain.UsageSummary, error) {
	var out domain.UsageSummary
	var err error
	if (q.IssueID == "") == (q.AttemptID == "") {
		return out, domain.Fail("validation_failed", "Give exactly one of issueId or attemptId", "issueId")
	}
	var issueID string
	var only string
	if q.AttemptID != "" {
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, q.AttemptID)
		if err != nil {
			return out, err
		}
		issueID, only = a.issueID, a.id
	} else {
		i, err := get(ctx, tx, c, q.IssueID)
		if err != nil {
			return out, err
		}
		issueID = i.ID
	}
	out.IssueID = issueID
	out.Attempts = []domain.AttemptUsage{}
	rows, err := tx.QueryContext(ctx, "SELECT id,number,state,actor_id FROM attempt WHERE issue_id=? AND workspace_id=? ORDER BY number", issueID, c.WorkspaceID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var u domain.AttemptUsage
		if err = rows.Scan(&u.AttemptID, &u.Number, &u.State, &u.ActorID); err != nil {
			rows.Close()
			return out, err
		}
		if only == "" || only == u.AttemptID {
			out.Attempts = append(out.Attempts, u)
		}
	}
	rows.Close()
	total := domain.NewTotals()
	for i := range out.Attempts {
		evs, err := rollupEvents(ctx, tx, "attempt_id=?", out.Attempts[i].AttemptID)
		if err != nil {
			return out, err
		}
		parents := map[string]string{}
		ps, err := tx.QueryContext(ctx, "SELECT id,coalesce(parent_id,'') FROM attempt_session WHERE attempt_id=?", out.Attempts[i].AttemptID)
		if err != nil {
			return out, err
		}
		for ps.Next() {
			var id, parent string
			if err = ps.Scan(&id, &parent); err != nil {
				ps.Close()
				return out, err
			}
			parents[id] = parent
		}
		ps.Close()
		t, _ := domain.Rollup(evs, parents)
		out.Attempts[i].Totals = t
		total.Merge(t)
	}
	out.IssueLevel = domain.NewTotals().Finish()
	if only == "" {
		evs, err := rollupEvents(ctx, tx, "issue_id=? AND attempt_id IS NULL", issueID)
		if err != nil {
			return out, err
		}
		for i := range evs {
			evs[i].SessionID = "" // issue-level usage has no attempt sessions
		}
		out.IssueLevel, _ = domain.Rollup(evs, nil)
		total.Merge(out.IssueLevel)
	}
	out.Totals = total.Finish()
	return out, nil
}

func rollupEvents(ctx context.Context, tx *sql.Tx, where string, arg any) ([]domain.RollupEvent, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,coalesce(session_id,''),inclusive,conflict,fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning
 FROM usage_event WHERE `+where+` ORDER BY rowid`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.RollupEvent
	for rows.Next() {
		var e domain.RollupEvent
		var incl, conf int
		var f, cr, w5, w1, o, r sql.NullInt64
		if err = rows.Scan(&e.ID, &e.SessionID, &incl, &conf, &f, &cr, &w5, &w1, &o, &r); err != nil {
			return nil, err
		}
		e.Inclusive, e.Conflict = incl == 1, conf == 1
		e.Tokens = domain.Tokens{FreshInput: ptrInt(f), CacheRead: ptrInt(cr), CacheWrite5m: ptrInt(w5), CacheWrite1h: ptrInt(w1), Output: ptrInt(o), Reasoning: ptrInt(r)}
		out = append(out, e)
	}
	return out, rows.Err()
}

// UsageEvents lists canonical events, oldest first, a page at a time.
func (s *Service) UsageEvents(ctx context.Context, c domain.Context, q domain.UsageEventsQuery) ([]domain.UsageEvent, error) {
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Limit < 1 || q.Limit > 500 || q.After < 0 {
		return nil, domain.Fail("validation_failed", "limit is 1–500 and after is not negative", "limit")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	where, args := "e.workspace_id=? AND e.rowid>?", []any{c.WorkspaceID, q.After}
	if q.Unattributed {
		if q.IssueID != "" || q.AttemptID != "" {
			return nil, domain.Fail("validation_failed", "unattributed cannot be combined with an issue or attempt", "unattributed")
		}
		where += " AND e.issue_id IS NULL"
	}
	if q.IssueID != "" {
		i, err := get(ctx, tx, c, q.IssueID)
		if err != nil {
			return nil, err
		}
		where += " AND e.issue_id=?"
		args = append(args, i.ID)
	}
	if q.AttemptID != "" {
		a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, q.AttemptID)
		if err != nil {
			return nil, err
		}
		where += " AND e.attempt_id=?"
		args = append(args, a.id)
	}
	args = append(args, q.Limit)
	rows, err := tx.QueryContext(ctx, "SELECT "+usageEventCols+" FROM usage_event e WHERE "+where+" ORDER BY e.rowid LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	out := []domain.UsageEvent{}
	for rows.Next() {
		e, err := scanUsageEvent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		e.Sources = []string{}
		out = append(out, e)
	}
	rows.Close()
	for i := range out {
		full, err := s.loadUsageEvent(ctx, tx, c.WorkspaceID, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Sources = full.Sources
	}
	return out, nil
}

// AllocateUsage corrects where an event is charged. It is a person's call and is recorded as an
// adjustment (with the reason and what it replaced); an adjusted event is never moved
// automatically again.
func (s *Service) AllocateUsage(ctx context.Context, c domain.Context, in domain.AllocateUsage) (domain.UsageEvent, error) {
	return run(s, ctx, c, in.OperationID, "usage_allocate", in, func(tx *sql.Tx) (domain.UsageEvent, *domain.Issue, error) {
		var zero domain.UsageEvent
		reason := strings.TrimSpace(in.Reason)
		if reason == "" || len(reason) > 500 {
			return zero, nil, domain.Fail("validation_failed", "A reason of 1–500 characters is required", "reason")
		}
		ev, err := s.loadUsageEvent(ctx, tx, c.WorkspaceID, in.EventID)
		if err != nil {
			return zero, nil, err
		}
		var toIssue, toAttempt string
		switch {
		case in.AttemptID != "":
			a, err := loadAttemptRow(ctx, tx, c.WorkspaceID, in.AttemptID)
			if err != nil {
				return zero, nil, err
			}
			if in.IssueID != "" {
				i, err := get(ctx, tx, c, in.IssueID)
				if err != nil {
					return zero, nil, err
				}
				if i.ID != a.issueID {
					return zero, nil, domain.Fail("validation_failed", "That attempt belongs to a different issue", "attemptId")
				}
			}
			toIssue, toAttempt = a.issueID, a.id
		case in.IssueID != "":
			i, err := get(ctx, tx, c, in.IssueID)
			if err != nil {
				return zero, nil, err
			}
			toIssue = i.ID
		}
		same := func(p *string, v string) bool { return (p == nil && v == "") || (p != nil && *p == v) }
		if same(ev.IssueID, toIssue) && same(ev.AttemptID, toAttempt) {
			return zero, nil, domain.Fail("no_change", "The event is already charged there", "eventId")
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO usage_adjustment(workspace_id,event_id,at_ms,by_id,reason,from_attribution,from_issue_id,from_attempt_id,to_issue_id,to_attempt_id) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			c.WorkspaceID, ev.ID, s.nowMS(), c.Actor.ID, reason, ev.Attribution, ev.IssueID, ev.AttemptID, nullStr(toIssue), nullStr(toAttempt)); err != nil {
			return zero, nil, err
		}
		why := ""
		if toIssue == "" {
			why = domain.UnattributedAdjustedAway
		}
		if _, err = tx.ExecContext(ctx, "UPDATE usage_event SET attribution='adjusted',issue_id=?,attempt_id=?,session_id=NULL,unattributed_reason=? WHERE id=?", nullStr(toIssue), nullStr(toAttempt), why, ev.ID); err != nil {
			return zero, nil, err
		}
		out, err := s.loadUsageEvent(ctx, tx, c.WorkspaceID, ev.ID)
		return out, nil, err
	})
}

// UsageAdjustments lists the corrections made to one event, oldest first.
func (s *Service) UsageAdjustments(ctx context.Context, c domain.Context, eventID string) ([]domain.UsageAdjustment, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	if _, err = s.loadUsageEvent(ctx, tx, c.WorkspaceID, eventID); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,event_id,at_ms,by_id,reason,from_attribution,from_issue_id,from_attempt_id,to_issue_id,to_attempt_id FROM usage_adjustment WHERE event_id=? ORDER BY id", eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageAdjustment{}
	for rows.Next() {
		var a domain.UsageAdjustment
		var at int64
		var fi, fa, ti, ta sql.NullString
		if err = rows.Scan(&a.ID, &a.EventID, &at, &a.ByID, &a.Reason, &a.FromAttribution, &fi, &fa, &ti, &ta); err != nil {
			return nil, err
		}
		a.At = msStamp(at)
		for _, p := range []struct {
			src sql.NullString
			dst **string
		}{{fi, &a.FromIssueID}, {fa, &a.FromAttemptID}, {ti, &a.ToIssueID}, {ta, &a.ToAttemptID}} {
			if p.src.Valid {
				v := p.src.String
				*p.dst = &v
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// NormalizeLegacyUsage turns the raw usage events imported from legacy tk into ledger events.
// The raw rows are kept untouched. Legacy events are summed batches charged to an issue with no
// session, so they cannot be matched against later per-request events: they are recorded at
// batch granularity and that limit is part of their provenance. Running it again normalizes only
// what is new, and gives previously unmatched events an issue once that issue has been imported.
func (s *Service) NormalizeLegacyUsage(ctx context.Context, c domain.Context, operationID string) (domain.NormalizeLegacyResult, error) {
	return run(s, ctx, c, operationID, "usage_normalize_legacy", struct{}{}, func(tx *sql.Tx) (domain.NormalizeLegacyResult, *domain.Issue, error) {
		var res domain.NormalizeLegacyResult
		rows, err := tx.QueryContext(ctx, "SELECT id,issue_key,coalesce(issue_id,''),dedupe_key,payload FROM raw_usage_event WHERE workspace_id=? ORDER BY rowid", c.WorkspaceID)
		if err != nil {
			return res, nil, err
		}
		type raw struct{ id, key, issueID, dedupe, payload string }
		var all []raw
		for rows.Next() {
			var r raw
			if err = rows.Scan(&r.id, &r.key, &r.issueID, &r.dedupe, &r.payload); err != nil {
				rows.Close()
				return res, nil, err
			}
			all = append(all, r)
		}
		rows.Close()
		for _, r := range all {
			issueID := r.issueID
			if issueID == "" {
				err := tx.QueryRowContext(ctx, "SELECT id FROM issue WHERE workspace_id=? AND (identifier=? OR id IN (SELECT issue_id FROM issue_alias WHERE workspace_id=? AND alias=?))",
					c.WorkspaceID, strings.ToUpper(r.key), c.WorkspaceID, strings.ToUpper(r.key)).Scan(&issueID)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return res, nil, err
				}
			}
			sourceEventID := "legacy:" + r.key + ":" + r.dedupe
			var eventID string
			err := tx.QueryRowContext(ctx, "SELECT event_id FROM usage_observation WHERE workspace_id=? AND source='tk-legacy' AND source_event_id=?", c.WorkspaceID, sourceEventID).Scan(&eventID)
			if err == nil {
				res.AlreadyNormalized++
				if issueID != "" {
					// The issue may have been imported after the usage was first normalized.
					if _, err = tx.ExecContext(ctx, "UPDATE usage_event SET attribution='issue',issue_id=?,unattributed_reason='' WHERE id=? AND attribution='unattributed' AND unattributed_reason=?",
						issueID, eventID, domain.UnattributedLegacyIssue); err != nil {
						return res, nil, err
					}
				}
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return res, nil, err
			}
			ev, ok := legacyEvent(r.payload)
			if !ok {
				res.Invalid++
				continue
			}
			occurred, perr := time.Parse(time.RFC3339Nano, ev.occurredAt)
			if perr != nil || occurred.Year() < 2000 {
				res.Invalid++
				continue
			}
			tokens, perr := domain.NormalizeUsage("paperclip", ev.usage)
			if perr != nil || !tokens.Known() {
				res.Invalid++
				continue
			}
			eventID, obsID, now := newID(), newID(), s.nowMS()
			attr, reason := domain.AttributionIssue, ""
			if issueID == "" {
				attr, reason = domain.AttributionUnattributed, domain.UnattributedLegacyIssue
				res.Unattributed++
			}
			var replies any
			gran := domain.GranularityBatch
			if ev.replies > 0 {
				replies = ev.replies
			} else {
				gran = domain.GranularitySession // a total of unknown size
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO usage_event(id,workspace_id,canonical_key,harness,provider,model,session_external_id,occurred_ms,
 fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning,inclusive,granularity,replies,chosen_observation_id,conflict,
 issue_id,attempt_id,session_id,attribution,unattributed_reason,created_ms) VALUES(?,?,?,?,?,?,'',?,?,?,?,?,?,NULL,0,?,?,?,0,?,NULL,NULL,?,?,?)`,
				eventID, c.WorkspaceID, "src:tk-legacy:"+sourceEventID, "tk", ev.provider, ev.model, occurred.UnixMilli(),
				nullInt(tokens.FreshInput), nullInt(tokens.CacheRead), nullInt(tokens.CacheWrite5m), nullInt(tokens.CacheWrite1h), nullInt(tokens.Output),
				gran, replies, obsID, nullStr(issueID), attr, reason, now); err != nil {
				return res, nil, err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO usage_observation(id,workspace_id,event_id,source,source_event_id,trust,reported_by,observed_ms,occurred_ms,model,provider,
 inclusive,granularity,replies,fresh_input,cache_read,cache_write_5m,cache_write_1h,output,reasoning,raw) VALUES(?,?,?,'tk-legacy',?,?,?,?,?,?,?,0,?,?,?,?,?,?,?,NULL,?)`,
				obsID, c.WorkspaceID, eventID, sourceEventID, mustTrust("tk-legacy"), c.Actor.ID, now, occurred.UnixMilli(), ev.model, ev.provider, gran, replies,
				nullInt(tokens.FreshInput), nullInt(tokens.CacheRead), nullInt(tokens.CacheWrite5m), nullInt(tokens.CacheWrite1h), nullInt(tokens.Output), r.payload); err != nil {
				return res, nil, err
			}
			res.Normalized++
		}
		return res, nil, nil
	})
}

func mustTrust(source string) int {
	t, _ := domain.SourceTrust(source)
	return t
}

type legacyParsed struct {
	occurredAt, provider, model string
	replies                     int
	usage                       map[string]any
}

// legacyEvent reads what ledger events need from a legacy cost event payload. Anything it cannot
// read is invalid and stays raw.
func legacyEvent(payload string) (legacyParsed, bool) {
	var m map[string]any
	if json.Unmarshal([]byte(payload), &m) != nil {
		return legacyParsed{}, false
	}
	p := legacyParsed{usage: m}
	p.occurredAt, _ = m["occurredAt"].(string)
	p.provider, _ = m["provider"].(string)
	p.model, _ = m["model"].(string)
	if tk, ok := m["tokens"].(map[string]any); ok {
		if r, ok := tk["replies"].(float64); ok && r >= 1 && r < 1e9 {
			p.replies = int(r)
		}
	}
	return p, p.occurredAt != ""
}
