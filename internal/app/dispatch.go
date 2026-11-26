package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tiimihq/tk/internal/collect"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
	"github.com/tiimihq/tk/internal/t3probe"
	"github.com/tiimihq/tk/internal/t3signin"
)

// Dispatch to T3 Code (B048): starting, following, stopping and reconciling runs.
//
// What every function here upholds:
//   - A person starts and stops runs. Nothing starts one on its own: no queue, no retry that creates a
//     second run, no "start the next issue".
//   - Launching needs five things to be true at once, checked on every launch: a connected link, a sign-in
//     that grants operate, a person's separate switch turned on, a server whose launch and cancel take
//     retry keys, and an agent teammate whose profile declares the T3 harness. The model, the runtime mode
//     and the place are chosen by the person from what the server lists; none has a default.
//   - The attempt, the claim and the issue keep their own lifecycles. A run is the dispatch of an attempt:
//     "completed" in T3 finishes the attempt as succeeded and gives the claim back, and that is all. It is
//     not review and not acceptance, and nothing is submitted.
//   - Tiimi concludes only what T3's own status set supports. An unrecognised status is recorded as
//     unknown and never ends an attempt.
//   - A launch is retry-safe because it carries a key derived from the run: a reply that was lost is
//     retried with the same key and finds the same thread. If T3 never confirms, the run is abandoned
//     after a bounded number of tries, and the record says a thread may exist in T3.
//   - A cancel is a request. It is acknowledged when T3 says so, and complete only when T3 reports the run
//     ended. It is retried with its own key until acknowledged.
//   - The network is never touched while a database transaction is open.
//   - The sign-in is read inside this process, sent only to the T3 address, and kept out of every record.
//   - If the claim under a run ends (the lease lapsed, someone released it), Tiimi asks T3 to stop the
//     run, because work nobody holds is not allowed to keep spending.

const t3CallTimeout = 25 * time.Second

type runRow struct {
	id, workspaceID, issueID, attemptID, claimID, agentID, phase, t3Status, outcome string
	clientReq, title, marker, prompt, instance, driver, model, mode                 string
	cancelReason, lastError, launchedBy                                             string
	threadID, t3RunID, project, logSession, cancelBy                                sql.NullString
	cancelReq, cancelAck, lastTry, launched, lastSeen, ended, logBound              sql.NullInt64
	scratch                                                                         bool
	created                                                                         int64
	tries                                                                           int
}

const runCols = "id,workspace_id,issue_id,attempt_id,claim_id,agent_id,phase,t3_status,outcome,thread_id,t3_run_id,client_request_id,title,title_marker,prompt,instance,driver,model,runtime_mode,t3_project_id,scratch,cancel_requested_ms,cancel_acked_ms,cancel_reason,cancel_by,launch_tries,last_try_ms,last_error,launched_by,created_ms,launched_ms,last_seen_ms,ended_ms,log_session_id,log_bound_ms"

func scanRun(row scanner) (runRow, error) {
	var r runRow
	var scratch int
	err := row.Scan(&r.id, &r.workspaceID, &r.issueID, &r.attemptID, &r.claimID, &r.agentID, &r.phase, &r.t3Status, &r.outcome, &r.threadID, &r.t3RunID, &r.clientReq, &r.title, &r.marker, &r.prompt, &r.instance, &r.driver, &r.model, &r.mode,
		&r.project, &scratch, &r.cancelReq, &r.cancelAck, &r.cancelReason, &r.cancelBy, &r.tries, &r.lastTry, &r.lastError, &r.launchedBy, &r.created, &r.launched, &r.lastSeen, &r.ended, &r.logSession, &r.logBound)
	r.scratch = scratch == 1
	return r, err
}

func loadRun(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID, id string) (runRow, error) {
	r, err := scanRun(q.QueryRowContext(ctx, "SELECT "+runCols+" FROM t3_run WHERE id=? AND workspace_id=?", id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, domain.Fail("not_found", "Run not found", "id")
	}
	return r, err
}

func optStamp(v sql.NullInt64) *string {
	if !v.Valid {
		return nil
	}
	s := msStamp(v.Int64)
	return &s
}

func optStr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func publicRun(r runRow) domain.Run {
	return domain.Run{ID: r.id, IssueID: r.issueID, AttemptID: r.attemptID, ClaimID: r.claimID, AgentID: r.agentID, Phase: r.phase, T3Status: r.t3Status, Outcome: r.outcome,
		ThreadID: optStr(r.threadID), T3RunID: optStr(r.t3RunID), Title: r.title, Prompt: r.prompt, Instance: r.instance, Model: r.model, RuntimeMode: r.mode, T3ProjectID: optStr(r.project), Scratch: r.scratch,
		CancelRequestedAt: optStamp(r.cancelReq), CancelAcknowledgedAt: optStamp(r.cancelAck), CancelReason: r.cancelReason, LaunchTries: r.tries, LastError: r.lastError, LaunchedBy: r.launchedBy,
		CreatedAt: msStamp(r.created), LaunchedAt: optStamp(r.launched), LastSeenAt: optStamp(r.lastSeen), EndedAt: optStamp(r.ended), LogSessionBound: r.logSession.Valid}
}

func addRunEvent(ctx context.Context, tx *sql.Tx, workspaceID, runID, actorID, kind string, detail any, at int64) error {
	raw, _ := json.Marshal(detail)
	_, err := tx.ExecContext(ctx, "INSERT INTO t3_run_event(workspace_id,run_id,at_ms,actor_id,kind,detail) VALUES(?,?,?,?,?,?)", workspaceID, runID, at, actorID, kind, string(raw))
	return err
}

// t3Failure turns anything that went wrong talking to T3 into text that is safe to store and show.
func t3Failure(err error, token ...string) string {
	if err == nil {
		return ""
	}
	msg := strings.ReplaceAll(secrets.Scrub(err.Error(), token...), "\n", " ")
	switch {
	case errors.Is(err, t3signin.ErrSignInEnded):
		msg = "T3 no longer accepts the sign-in: sign in again (tk tiimi t3-connect)"
	case errors.Is(err, t3signin.ErrNotT3):
		msg = "the server did not answer as T3 Code: " + msg
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// withRemote runs fn with a live, signed-in connection to the linked server. The sign-in is read inside this
// process and does not outlive the call. No transaction is open while fn runs.
func (s *Service) withRemote(ctx context.Context, c domain.Context, fn func(r *t3signin.Remote) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return err
	}
	link, found, err := loadT3(ctx, tx, c.WorkspaceID)
	tx.Rollback()
	if err != nil {
		return err
	}
	if !found {
		return domain.Fail("not_connected", "T3 is not connected. Connect it first: tk tiimi t3-connect", "")
	}
	if cur := s.publicT3(link); cur.Status == domain.T3SignInEnded || cur.Status == domain.T3CredentialMissing {
		return domain.Fail("not_ready", "T3 cannot be used right now: "+cur.Detail, "")
	}
	base, err := t3probe.ValidateBase(link.address)
	if err != nil {
		return domain.Fail("validation_failed", err.Error(), "address")
	}
	return s.UseSecret(ctx, c, link.secretID, func(token string) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		r, err := t3signin.Dial(cctx, base, token, nil)
		if err != nil {
			return errors.New(t3Failure(err, token))
		}
		if err = fn(r); err != nil {
			var de *domain.Error
			if errors.As(err, &de) {
				return err
			}
			return errors.New(t3Failure(err, token))
		}
		return nil
	})
}

// T3RunOptions reads, live, what a person can choose when starting a run: provider instances and models,
// runtime modes, and (when asked) T3 project titles. Project titles are returned and not stored.
func (s *Service) T3RunOptions(ctx context.Context, c domain.Context, q domain.RunOptionsQuery) (t3signin.RunOptions, error) {
	var out t3signin.RunOptions
	if err := requireHuman(c); err != nil {
		return out, domain.Fail("permission_denied", "Only a person can ask T3 what a run could use", "actor")
	}
	err := s.withRemote(ctx, c, func(r *t3signin.Remote) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		o, err := r.Options(cctx, q.Projects)
		out = o
		return err
	})
	return out, err
}

func runIDFor(workspaceID, operationID string) string {
	sum := sha256.Sum256([]byte("t3run:" + workspaceID + ":" + operationID))
	return "run_" + hex.EncodeToString(sum[:])[:24]
}

func (s *Service) agentContext(workspaceID, agentID string) domain.Context {
	return domain.Context{WorkspaceID: workspaceID, Actor: domain.Actor{ID: agentID, Kind: "agent"}}
}

// LaunchRun starts one run of one issue in T3. It is the only way a run begins.
func (s *Service) LaunchRun(ctx context.Context, c domain.Context, in domain.LaunchRun) (domain.Run, error) {
	var zero domain.Run
	if err := requireHuman(c); err != nil {
		return zero, domain.Fail("permission_denied", "Only a person can start a run", "actor")
	}
	if err := domain.ValidateLaunch(in); err != nil {
		return zero, err
	}
	if len(in.OperationID) < 8 || len(in.OperationID) > 128 {
		return zero, domain.Fail("validation_failed", "Operation ID must contain 8–128 bytes", "operationId")
	}
	runID := runIDFor(c.WorkspaceID, in.OperationID)
	// A retry of a launch that already got as far as recording the run just carries on from there.
	if existing, err := s.runByID(ctx, c, runID); err == nil {
		if existing.issueID != in.IssueID {
			return zero, domain.Fail("operation_conflict", "Operation ID already used with different input", "operationId")
		}
		return s.finishLaunch(ctx, c, runID)
	}
	issue, agentID, err := s.launchPreflight(ctx, c, in)
	if err != nil {
		return zero, err
	}
	var driver string
	err = s.withRemote(ctx, c, func(r *t3signin.Remote) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		o, err := r.Options(cctx, in.T3ProjectID != "")
		if err != nil {
			return err
		}
		if !o.RetrySafe {
			return domain.Fail("not_ready", "This server's launch or cancel has no retry key, so a run could not be started or stopped safely", "")
		}
		listed := false
		for _, p := range o.Providers {
			if p.Instance == in.Instance {
				for _, m := range p.Models {
					if m == in.Model {
						listed, driver = true, p.Driver
					}
				}
			}
		}
		if !listed {
			return domain.Fail("validation_failed", "T3 does not list the model "+in.Model+" on "+in.Instance+". See what it lists: tk tiimi call <dir> t3.options", "model")
		}
		modeListed := false
		for _, m := range o.Modes {
			if m == in.RuntimeMode {
				modeListed = true
			}
		}
		if !modeListed {
			return domain.Fail("validation_failed", "T3 does not list the runtime mode "+in.RuntimeMode+"; it lists: "+strings.Join(o.Modes, ", "), "runtimeMode")
		}
		if in.T3ProjectID != "" {
			found := o.MoreProjects
			for _, p := range o.Projects {
				if p.ID == in.T3ProjectID {
					found = true
				}
			}
			if !found {
				return domain.Fail("validation_failed", "T3 does not list that project. See what it lists: tk tiimi call <dir> t3.options with {\"projects\":true}", "t3ProjectId")
			}
		}
		return nil
	})
	if err != nil {
		return zero, err
	}

	// Take the work for the agent and open its attempt. Both are idempotent, keyed by the run.
	agent := s.agentContext(c.WorkspaceID, agentID)
	claim, err := s.Claim(ctx, agent, domain.ClaimRequest{OperationID: runID + "-claim", ID: issue.ID, LeaseSeconds: domain.RunLeaseSeconds})
	if err != nil {
		return zero, err
	}
	detail, err := s.StartAttempt(ctx, agent, domain.StartAttempt{OperationID: runID + "-attempt", IssueID: issue.ID, ClaimID: claim.Claim.ID, Generation: claim.Claim.Generation})
	if err != nil {
		// The work was taken but the attempt could not open: give it back rather than hold it.
		_, _ = s.Release(ctx, agent, domain.Release{OperationID: runID + "-undo", ID: issue.ID, ClaimID: claim.Claim.ID, Generation: claim.Claim.Generation, Reason: "the attempt could not be started for a T3 run"})
		return zero, err
	}
	marker := domain.RunMarker(runID)
	title := domain.RunTitle(issue.Identifier, issue.Title, marker)
	prompt := domain.RunPrompt(detail.Brief)
	digest := struct {
		Issue, Project, Instance, Model, Mode string
		Scratch, Over                         bool
	}{in.IssueID, in.T3ProjectID, in.Instance, in.Model, in.RuntimeMode, in.Scratch, in.OverBudget}
	_, err = run(s, ctx, c, in.OperationID, "dispatch_launch", digest, func(tx *sql.Tx) (domain.Run, *domain.Issue, error) {
		now := s.nowMS()
		var project any
		if in.T3ProjectID != "" {
			project = in.T3ProjectID
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO t3_run(id,workspace_id,issue_id,attempt_id,claim_id,agent_id,phase,client_request_id,title,title_marker,prompt,instance,driver,model,runtime_mode,t3_project_id,scratch,launched_by,created_ms) VALUES(?,?,?,?,?,?,'launching',?,?,?,?,?,?,?,?,?,?,?,?)",
			runID, c.WorkspaceID, issue.ID, detail.Attempt.ID, claim.Claim.ID, agentID, "tiimi-"+runID, title, marker, prompt, in.Instance, driver, in.Model, in.RuntimeMode, project, b2i(in.Scratch), c.Actor.ID, now); err != nil {
			return zero, nil, err
		}
		if err := addRunEvent(ctx, tx, c.WorkspaceID, runID, c.Actor.ID, "launching", map[string]any{"model": in.Model, "instance": in.Instance, "runtimeMode": in.RuntimeMode, "scratch": in.Scratch, "overBudget": in.OverBudget}, now); err != nil {
			return zero, nil, err
		}
		r, err := loadRun(ctx, tx, c.WorkspaceID, runID)
		return publicRun(r), nil, err
	})
	if err != nil {
		return zero, err
	}
	return s.finishLaunch(ctx, c, runID)
}

// finishLaunch sends the launch to T3 once, now, and returns the run as it stands. If T3 does not answer the
// run stays "launching" and the background pass retries with the same key; that is not an error.
func (s *Service) finishLaunch(ctx context.Context, c domain.Context, runID string) (domain.Run, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if err := s.pushLaunch(ctx, c, runID, true); err != nil {
		return domain.Run{}, err
	}
	r, err := s.runByID(ctx, c, runID)
	return publicRun(r), err
}

func (s *Service) runByID(ctx context.Context, c domain.Context, id string) (runRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return runRow{}, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return runRow{}, err
	}
	return loadRun(ctx, tx, c.WorkspaceID, id)
}

// launchPreflight checks everything that can be checked without asking T3 and names what is wrong.
func (s *Service) launchPreflight(ctx context.Context, c domain.Context, in domain.LaunchRun) (domain.Issue, string, error) {
	var zero domain.Issue
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return zero, "", err
	}
	if err = authorize(ctx, tx, c); err != nil {
		tx.Rollback()
		return zero, "", err
	}
	link, found, err := loadT3(ctx, tx, c.WorkspaceID)
	if err != nil {
		tx.Rollback()
		return zero, "", err
	}
	issue, ierr := get(ctx, tx, c, in.IssueID)
	var agentID string
	var profile *domain.Profile
	var kind string
	var active int
	if ierr == nil && issue.ExecutorID != nil {
		agentID = *issue.ExecutorID
		if err = tx.QueryRowContext(ctx, "SELECT kind,active FROM actor WHERE id=? AND workspace_id=?", agentID, c.WorkspaceID).Scan(&kind, &active); err == nil && kind == "agent" {
			profile, err = currentProfile(ctx, tx, agentID)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			return zero, "", err
		}
	}
	tx.Rollback()

	switch {
	case !found:
		return zero, "", domain.Fail("not_connected", "T3 is not connected. Connect it first: tk tiimi t3-connect", "")
	case ierr != nil:
		return zero, "", ierr
	}
	cur := s.publicT3(link)
	switch {
	case cur.Status != domain.T3Connected:
		return zero, "", domain.Fail("not_ready", "T3 is not connected right now ("+cur.Status+"): "+cur.Detail, "")
	case !link.launch:
		return zero, "", domain.Fail("launch_off", "Launching from Tiimi is off. Turn it on: tk tiimi call <dir> t3.set_launch  with {\"enabled\":true}", "")
	case !link.operate:
		return zero, "", domain.Fail("not_ready", "The T3 sign-in does not grant "+domain.T3ScopeOperate+". Sign in again: tk tiimi t3-connect --allow-launch", "")
	case !link.offered || !link.retryKey:
		return zero, "", domain.Fail("not_ready", "This T3 server does not offer launch, wait and cancel with retry keys, so Tiimi will not launch", "")
	case issue.ExecutorID == nil:
		return zero, "", domain.Fail("not_launchable", "Assign an agent teammate as the executor first: a run is work done by an agent", "issueId")
	case kind != "agent" || active != 1:
		return zero, "", domain.Fail("not_launchable", "The executor is not an active agent teammate", "issueId")
	}
	if err = domain.ValidateLaunchHarness(profile); err != nil {
		return zero, "", err
	}
	if !in.OverBudget {
		statuses, err := s.Budgets(ctx, c)
		if err != nil {
			return zero, "", err
		}
		for _, b := range statuses {
			covers := b.Budget.Scope == domain.BudgetScopeWorkspace || (b.Budget.Scope == domain.BudgetScopeAgent && b.Budget.ScopeID == agentID) || (b.Budget.Scope == domain.BudgetScopeIssue && b.Budget.ScopeID == issue.ID)
			if covers && b.Level == domain.LevelExceeded {
				return zero, "", domain.FailWith("budget_exceeded", "A budget that covers this work is already exceeded ("+b.Budget.ScopeLabel+"). Budgets only warn; to start anyway, say so with overBudget", "overBudget", map[string]any{"budgetId": b.Budget.ID})
			}
		}
	}
	return issue, agentID, nil
}

// pushLaunch sends one launch to T3 for a run that has not been confirmed. force skips the retry backoff
// (a person just asked); the background pass respects it.
func (s *Service) pushLaunch(ctx context.Context, c domain.Context, runID string, force bool) error {
	r, err := s.runByID(ctx, c, runID)
	if err != nil {
		return err
	}
	if r.phase != domain.RunLaunching {
		return nil
	}
	now := s.nowMS()
	if !force && r.lastTry.Valid && now-r.lastTry.Int64 < backoffMS(r.tries) {
		return nil
	}
	var res t3signin.LaunchResult
	callErr := s.withRemote(ctx, c, func(rm *t3signin.Remote) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		var err error
		res, err = rm.Launch(cctx, t3signin.LaunchRequest{Title: r.title, Message: r.prompt, ProjectID: r.project.String, Scratch: r.scratch, Instance: r.instance, Driver: r.driver, Model: r.model, RuntimeMode: r.mode, ClientRequestID: r.clientReq})
		return err
	})
	if callErr != nil {
		return s.launchFailed(ctx, c, r, callErr)
	}
	return s.launchConfirmed(ctx, c, r, res)
}

func backoffMS(tries int) int64 {
	d := int64(15000)
	for i := 0; i < tries && d < 300000; i++ {
		d *= 2
	}
	if d > 300000 {
		d = 300000
	}
	return d
}

func (s *Service) launchConfirmed(ctx context.Context, c domain.Context, r runRow, res t3signin.LaunchResult) error {
	status := domain.NormalizeStatus(res.Status)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	now := s.nowMS()
	var runID any
	if res.RunID != "" {
		runID = res.RunID
	}
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET phase='active',thread_id=?,t3_run_id=?,t3_status=?,launched_ms=?,last_seen_ms=?,last_try_ms=?,last_error='' WHERE id=? AND phase='launching'", res.ThreadID, runID, status, now, now, now, r.id); err != nil {
		return err
	}
	if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "launched", map[string]any{"status": status, "afterTries": r.tries + 1}, now); err != nil {
		return err
	}
	// The T3 thread is bound to the attempt as an external session, so it is listed with the attempt.
	if a, err := loadAttemptRow(ctx, tx, r.workspaceID, r.attemptID); err == nil {
		if _, err = s.attachSession(ctx, tx, a, r.agentID, domain.SessionInput{Kind: "session", Harness: "t3", ExternalID: res.ThreadID, Label: r.marker}); err != nil {
			var de *domain.Error
			if !errors.As(err, &de) { // a refusal (for example, already bound) must not undo a confirmed launch
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Service) launchFailed(ctx context.Context, c domain.Context, r runRow, cause error) error {
	var de *domain.Error
	if errors.As(cause, &de) && (de.Code == "not_connected" || de.Code == "not_ready") {
		// Not T3's answer: the link is not usable right now. Try again later, without spending a try.
		return s.noteRunProblem(ctx, c, r, cause.Error(), false)
	}
	msg := t3Failure(cause)
	tries := r.tries + 1
	if tries >= domain.MaxLaunchTries {
		if err := s.noteRunProblem(ctx, c, r, msg, true); err != nil { // the last try is on the record too
			return err
		}
		return s.endRun(ctx, c, r.id, domain.OutcomeLaunchAbandon, "", "T3 never confirmed the launch after "+fmt.Sprint(tries)+" tries ("+msg+"). A thread may exist in T3: look for "+r.marker+" there and stop it if it does.")
	}
	return s.noteRunProblem(ctx, c, r, msg, true)
}

// noteRunProblem records why a run could not move, and (when asked) counts a launch try.
func (s *Service) noteRunProblem(ctx context.Context, c domain.Context, r runRow, msg string, count bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	now := s.nowMS()
	if count {
		if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET launch_tries=launch_tries+1,last_try_ms=?,last_error=? WHERE id=?", now, msg, r.id); err != nil {
			return err
		}
	} else if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET last_error=? WHERE id=?", msg, r.id); err != nil {
		return err
	}
	if r.lastError != msg { // one event per distinct problem, not one per pass
		if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "launch_retry", map[string]any{"problem": msg, "tries": r.tries + b2i(count)}, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// endRun makes a run final, then settles its attempt and gives its claim back.
func (s *Service) endRun(ctx context.Context, c domain.Context, id, outcome, t3Status, summary string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	r, err := loadRun(ctx, tx, c.WorkspaceID, id)
	if err != nil {
		return err
	}
	if r.phase == domain.RunEnded {
		return nil
	}
	now := s.nowMS()
	if t3Status == "" {
		t3Status = r.t3Status
	}
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET phase='ended',outcome=?,t3_status=?,ended_ms=?,last_seen_ms=?,last_error=? WHERE id=?", outcome, t3Status, now, now, summaryIfProblem(outcome, summary), r.id); err != nil {
		return err
	}
	if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "ended", map[string]any{"outcome": outcome, "t3Status": t3Status, "summary": summary, "cancelRequested": r.cancelReq.Valid}, now); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return s.settleRun(ctx, c.WorkspaceID, r.id, summary)
}

func summaryIfProblem(outcome, summary string) string {
	if outcome == domain.OutcomeLaunchAbandon || outcome == domain.OutcomeLeaseLapsed {
		if len(summary) > 300 {
			return summary[:300]
		}
		return summary
	}
	return ""
}

// settleRun finishes the attempt under an ended run and gives the claim back. It is safe to repeat: whatever
// is already done is skipped, so a pass that was cut short is completed by the next.
func (s *Service) settleRun(ctx context.Context, workspaceID, runID, summary string) error {
	// A lease that lapsed while the run was going interrupts its attempt; do that first so the rest agrees.
	if _, err := s.ExpireClaims(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	r, err := loadRun(ctx, tx, workspaceID, runID)
	if err != nil {
		tx.Rollback()
		return err
	}
	a, aerr := loadAttemptRow(ctx, tx, workspaceID, r.attemptID)
	var gen int64
	var claimState string
	cerr := tx.QueryRowContext(ctx, "SELECT generation,state FROM claim WHERE id=?", r.claimID).Scan(&gen, &claimState)
	tx.Rollback()
	if aerr != nil {
		return aerr
	}
	agent := s.agentContext(workspaceID, r.agentID)
	if domain.AttemptActive(a.state) {
		outcome, cancel := domain.AttemptOutcome(r.outcome, r.cancelReq.Valid)
		switch {
		case r.outcome == domain.OutcomeLaunchAbandon, r.outcome == domain.OutcomeLeaseLapsed:
			outcome, cancel = "failed", false
		case outcome == "":
			outcome = "interrupted"
		}
		if summary == "" {
			summary = settleSummary(r.outcome, r.cancelReq.Valid)
		}
		if cancel && r.cancelBy.Valid {
			person := domain.Context{WorkspaceID: workspaceID, Actor: domain.Actor{ID: r.cancelBy.String, Kind: "human"}}
			if _, err = s.CancelAttempt(ctx, person, domain.CancelAttempt{OperationID: runID + "-cancel-attempt", AttemptID: r.attemptID, Reason: "cancelled from Tiimi: " + clampReason(r.cancelReason, "no reason given")}); err != nil && !isCode(err, "attempt_ended") {
				return err
			}
		} else if _, err = s.FinishAttempt(ctx, agent, domain.FinishAttempt{OperationID: runID + "-finish", AttemptID: r.attemptID, Outcome: outcome, Summary: summary}); err != nil && !isCode(err, "attempt_ended", "stale_claim", "claim_expired") {
			return err
		}
	}
	if cerr == nil && claimState == domain.ClaimActive {
		if _, err = s.Release(ctx, agent, domain.Release{OperationID: runID + "-release", ID: r.issueID, ClaimID: r.claimID, Generation: gen, Reason: "the T3 run ended (" + r.outcome + ")"}); err != nil && !isCode(err, "stale_claim", "claim_expired") {
			return err
		}
	}
	return nil
}

func settleSummary(outcome string, cancelled bool) string {
	switch outcome {
	case domain.OutcomeCompleted:
		return "T3 reported the run completed. This is not acceptance, and nothing was submitted for review: read the thread in T3 and decide."
	case domain.OutcomeFailed, domain.OutcomeRolledBack:
		return "T3 reported the run " + strings.ReplaceAll(outcome, "_", " ") + "."
	case domain.OutcomeCancelled, domain.OutcomeInterrupted:
		if cancelled {
			return "The run was stopped from Tiimi."
		}
		return "The run was stopped in T3."
	}
	return "The T3 run ended (" + outcome + ")."
}

func isCode(err error, codes ...string) bool {
	var de *domain.Error
	if !errors.As(err, &de) {
		return false
	}
	for _, c := range codes {
		if de.Code == c {
			return true
		}
	}
	return false
}

// CancelRun asks T3 to stop a run. It records the request at once and sends it now; if T3 cannot be reached
// the request waits and is sent by the next pass. The run is not "cancelled" until T3 says it ended.
func (s *Service) CancelRun(ctx context.Context, c domain.Context, in domain.CancelRun) (domain.Run, error) {
	var zero domain.Run
	if err := requireHuman(c); err != nil {
		return zero, domain.Fail("permission_denied", "Only a person can stop a run", "actor")
	}
	_, err := run(s, ctx, c, in.OperationID, "dispatch_cancel", in, func(tx *sql.Tx) (domain.Run, *domain.Issue, error) {
		r, err := loadRun(ctx, tx, c.WorkspaceID, in.ID)
		if err != nil {
			return zero, nil, err
		}
		if r.phase == domain.RunEnded {
			return zero, nil, domain.Fail("already_ended", "This run has already ended ("+r.outcome+")", "id")
		}
		if r.cancelReq.Valid {
			return publicRun(r), nil, nil // asked already: asking again changes nothing
		}
		reason := clampReason(in.Reason, "stopped by a person")
		now := s.nowMS()
		if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET cancel_requested_ms=?,cancel_reason=?,cancel_by=? WHERE id=?", now, reason, c.Actor.ID, r.id); err != nil {
			return zero, nil, err
		}
		if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "cancel_requested", map[string]any{"reason": reason, "phase": r.phase}, now); err != nil {
			return zero, nil, err
		}
		r, err = loadRun(ctx, tx, c.WorkspaceID, r.id)
		return publicRun(r), nil, err
	})
	if err != nil {
		return zero, err
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if err = s.reconcileRun(ctx, c, in.ID, true); err != nil {
		return zero, err
	}
	r, err := s.runByID(ctx, c, in.ID)
	return publicRun(r), err
}

// ReconcileRuns moves every run that is not settled as far as T3 allows: confirms launches, keeps the claim
// under a run alive, delivers cancels, learns statuses, ends runs T3 says ended, and finds the session log
// of a run so its usage is collected. It never starts anything. One pass at a time.
func (s *Service) ReconcileRuns(ctx context.Context) error {
	if !s.runMu.TryLock() {
		return nil
	}
	defer s.runMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.workspace_id FROM t3_run r JOIN attempt a ON a.id=r.attempt_id
 WHERE r.phase<>'ended' OR a.state IN ('running','waiting') OR (r.log_session_id IS NULL AND r.launched_ms IS NOT NULL AND r.launched_ms > ? AND r.outcome<>'launch_abandoned')
 ORDER BY r.created_ms`, s.nowMS()-2*3600*1000)
	if err != nil {
		tx.Rollback()
		return err
	}
	type ref struct{ id, ws string }
	var refs []ref
	for rows.Next() {
		var x ref
		if err = rows.Scan(&x.id, &x.ws); err != nil {
			rows.Close()
			tx.Rollback()
			return err
		}
		refs = append(refs, x)
	}
	rows.Close()
	tx.Rollback()
	var first error
	for _, x := range refs {
		sys, err := s.systemFor(ctx, x.ws)
		if err == nil {
			err = s.reconcileRun(ctx, sys, x.id, false)
		}
		if err != nil && first == nil && ctx.Err() == nil {
			first = fmt.Errorf("run %s: %w", x.id, err)
		}
	}
	return first
}

// ReconcileNow runs one pass when a person asks.
func (s *Service) ReconcileNow(ctx context.Context, c domain.Context) ([]domain.Run, error) {
	if err := requireHuman(c); err != nil {
		return nil, domain.Fail("permission_denied", "Only a person can ask for this", "actor")
	}
	s.runMu.Lock()
	defer s.runMu.Unlock()
	runs, err := s.ListRuns(ctx, c, domain.RunQuery{OpenOnly: true})
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		if err = s.reconcileRun(ctx, c, r.ID, true); err != nil {
			return nil, err
		}
	}
	return s.ListRuns(ctx, c, domain.RunQuery{OpenOnly: true})
}

func (s *Service) systemFor(ctx context.Context, workspaceID string) (domain.Context, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Context{}, err
	}
	defer tx.Rollback()
	return s.systemContext(ctx, tx, workspaceID)
}

// reconcileRun does one run's share of a pass. force skips the launch-retry backoff.
func (s *Service) reconcileRun(ctx context.Context, c domain.Context, id string, force bool) error {
	r, err := s.runByID(ctx, c, id)
	if err != nil {
		return err
	}
	if r.phase == domain.RunEnded {
		if err = s.settleRun(ctx, c.WorkspaceID, r.id, ""); err != nil {
			return err
		}
		return s.bindLog(ctx, c, r)
	}
	if r.phase == domain.RunLaunching {
		if err = s.pushLaunch(ctx, c, r.id, force); err != nil {
			return err
		}
		if r, err = s.runByID(ctx, c, id); err != nil || r.phase != domain.RunActive {
			return err
		}
	}
	// The claim under a run is what lets it spend. Keep it alive while the run is going, and if it ended
	// underneath the run, stop the run.
	if r, err = s.holdClaim(ctx, c, r); err != nil {
		return err
	}
	if r.cancelReq.Valid && !r.cancelAck.Valid && r.threadID.Valid {
		if r, err = s.pushCancel(ctx, c, r); err != nil || r.phase == domain.RunEnded {
			return err
		}
		if !r.cancelAck.Valid {
			return nil // the stop could not be delivered: say so, and try again next pass
		}
	}
	if r.threadID.Valid {
		if r, err = s.followRun(ctx, c, r); err != nil {
			return err
		}
	}
	if r.phase == domain.RunEnded {
		return s.settleRun(ctx, c.WorkspaceID, r.id, "")
	}
	return s.bindLog(ctx, c, r)
}

// holdClaim renews the lease when it is half used, and turns "the claim ended" into a stop request.
func (s *Service) holdClaim(ctx context.Context, c domain.Context, r runRow) (runRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	var state string
	var gen, expires int64
	err = tx.QueryRowContext(ctx, "SELECT state,generation,expires_ms FROM claim WHERE id=?", r.claimID).Scan(&state, &gen, &expires)
	tx.Rollback()
	if err != nil {
		return r, err
	}
	now := s.nowMS()
	if state != domain.ClaimActive || expires <= now {
		if r.cancelReq.Valid {
			return r, nil
		}
		return s.requestStop(ctx, c, r, "the claim under this run ended while it was going, so nobody holds the work; Tiimi asked T3 to stop it", true)
	}
	if expires-now < int64(domain.RunLeaseSeconds)*500 {
		if _, err = s.Heartbeat(ctx, s.agentContext(r.workspaceID, r.agentID), domain.Heartbeat{ID: r.issueID, ClaimID: r.claimID, Generation: gen, LeaseSeconds: domain.RunLeaseSeconds}); err != nil && !isCode(err, "stale_claim", "claim_expired") {
			return r, err
		}
	}
	return r, nil
}

// requestStop records a stop request made by Tiimi itself (not a person). lapsed marks it as the lease's.
func (s *Service) requestStop(ctx context.Context, c domain.Context, r runRow, reason string, lapsed bool) (runRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return r, err
	}
	now := s.nowMS()
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET cancel_requested_ms=?,cancel_reason=? WHERE id=? AND cancel_requested_ms IS NULL", now, reason, r.id); err != nil {
		return r, err
	}
	kind := "cancel_requested"
	if lapsed {
		kind = "lease_lapsed"
	}
	if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, kind, map[string]any{"reason": reason}, now); err != nil {
		return r, err
	}
	if err = tx.Commit(); err != nil {
		return r, err
	}
	return s.runByID(ctx, c, r.id)
}

// pushCancel sends the stop request to T3, with a key so repeating it is safe, and records T3's answer.
func (s *Service) pushCancel(ctx context.Context, c domain.Context, r runRow) (runRow, error) {
	var res t3signin.InterruptResult
	err := s.withRemote(ctx, c, func(rm *t3signin.Remote) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		var err error
		res, err = rm.Interrupt(cctx, r.threadID.String, r.t3RunID.String, clampReason(r.cancelReason, "stopped from Tiimi"), "tiimi-cancel-"+r.id)
		return err
	})
	if err != nil {
		return r, s.noteRunProblem(ctx, c, r, "the stop request could not be delivered: "+t3Failure(err), false)
	}
	switch status := res.Status; {
	case status == "interrupt_requested":
		return s.ackCancel(ctx, c, r, status)
	case status == "no_active_run":
		// Nothing is running, so there is nothing to stop; whether it ended well is for the status to say.
		return s.ackCancel(ctx, c, r, status)
	case domain.StatusClass(status) == "terminal":
		if err = s.endRun(ctx, c, r.id, status, status, ""); err != nil {
			return r, err
		}
	}
	return s.runByID(ctx, c, r.id)
}

func (s *Service) ackCancel(ctx context.Context, c domain.Context, r runRow, answer string) (runRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return r, err
	}
	now := s.nowMS()
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET cancel_acked_ms=?,last_error='' WHERE id=? AND cancel_acked_ms IS NULL", now, r.id); err != nil {
		return r, err
	}
	if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "cancel_acknowledged", map[string]any{"t3Said": answer}, now); err != nil {
		return r, err
	}
	if err = tx.Commit(); err != nil {
		return r, err
	}
	return s.runByID(ctx, c, r.id)
}

// followRun asks T3 where the run stands and ends it if T3 says it ended. A timeout never ends anything.
func (s *Service) followRun(ctx context.Context, c domain.Context, r runRow) (runRow, error) {
	var w t3signin.WaitResult
	err := s.withRemote(ctx, c, func(rm *t3signin.Remote) error {
		cctx, cancel := context.WithTimeout(ctx, t3CallTimeout)
		defer cancel()
		var err error
		w, err = rm.Wait(cctx, r.threadID.String, r.t3RunID.String, time.Second)
		return err
	})
	if err != nil {
		return r, s.noteRunProblem(ctx, c, r, "T3 could not be asked where the run stands: "+t3Failure(err), false)
	}
	status := domain.NormalizeStatus(w.Status)
	switch domain.StatusClass(status) {
	case "terminal":
		if err = s.endRun(ctx, c, r.id, status, status, ""); err != nil {
			return r, err
		}
		return s.runByID(ctx, c, r.id)
	case "idle":
		// T3 says nothing is running. After a stop that T3 acknowledged, that is the stop having worked.
		if r.cancelAck.Valid {
			if err = s.endRun(ctx, c, r.id, domain.OutcomeInterrupted, "idle", ""); err != nil {
				return r, err
			}
			return s.runByID(ctx, c, r.id)
		}
	}
	return s.noteStatus(ctx, c, r, status)
}

func (s *Service) noteStatus(ctx context.Context, c domain.Context, r runRow, status string) (runRow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return r, err
	}
	now := s.nowMS()
	problem := ""
	if status == domain.T3StatusUnknown {
		problem = "T3 reported a status Tiimi does not recognise, so the run is left as it is"
	}
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET t3_status=?,last_seen_ms=?,last_error=? WHERE id=? AND phase<>'ended'", status, now, problem, r.id); err != nil {
		return r, err
	}
	if status != r.t3Status {
		if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "status", map[string]any{"from": r.t3Status, "to": status}, now); err != nil {
			return r, err
		}
	}
	if err = tx.Commit(); err != nil {
		return r, err
	}
	return s.runByID(ctx, c, r.id)
}

// bindLog finds the provider session behind a run by the unique marker in its thread title, and binds that
// session to the attempt so its usage is collected like any other. It runs only for a run Tiimi started,
// only when a person has enabled the Claude Code connection, and reads only short title records from logs
// modified since the launch. A thread hosted by another provider is not found, and its usage is not linked.
func (s *Service) bindLog(ctx context.Context, c domain.Context, r runRow) error {
	if r.logSession.Valid || !r.launched.Valid || r.outcome == domain.OutcomeLaunchAbandon || s.nowMS()-r.launched.Int64 > 2*3600*1000 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	var root string
	var enabled int
	err = tx.QueryRowContext(ctx, "SELECT root,enabled FROM connection WHERE workspace_id=? AND kind=?", r.workspaceID, collect.KindClaudeLogs).Scan(&root, &enabled)
	tx.Rollback()
	if errors.Is(err, sql.ErrNoRows) || (err == nil && enabled != 1) {
		return nil
	}
	if err != nil {
		return err
	}
	session, ok, err := collect.FindClaudeSession(ctx, root, r.marker, time.UnixMilli(r.launched.Int64).Add(-time.Minute))
	if err != nil || !ok {
		return nil // not there yet (or not a Claude thread); try again next pass
	}
	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return err
	}
	a, err := loadAttemptRow(ctx, tx, r.workspaceID, r.attemptID)
	if err != nil {
		return err
	}
	if _, err = s.attachSession(ctx, tx, a, r.agentID, domain.SessionInput{Kind: "session", Harness: "claude-code", ExternalID: session, Label: r.marker}); err != nil {
		if isCode(err, "already_bound") {
			return nil // another attempt owns it; never move usage between attempts
		}
		return err
	}
	now := s.nowMS()
	if _, err = tx.ExecContext(ctx, "UPDATE t3_run SET log_session_id=?,log_bound_ms=? WHERE id=?", session, now, r.id); err != nil {
		return err
	}
	if err = addRunEvent(ctx, tx, r.workspaceID, r.id, c.Actor.ID, "log_bound", map[string]any{"harness": "claude-code"}, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ListRuns lists runs, newest first.
func (s *Service) ListRuns(ctx context.Context, c domain.Context, q domain.RunQuery) ([]domain.Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	where, args := "workspace_id=?", []any{c.WorkspaceID}
	if q.IssueID != "" {
		issue, err := get(ctx, tx, c, q.IssueID)
		if err != nil {
			return nil, err
		}
		where, args = where+" AND issue_id=?", append(args, issue.ID)
	}
	if q.OpenOnly {
		where += " AND phase<>'ended'"
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+runCols+" FROM t3_run WHERE "+where+" ORDER BY created_ms DESC, id LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, publicRun(r))
	}
	return out, rows.Err()
}

// GetRun returns one run.
func (s *Service) GetRun(ctx context.Context, c domain.Context, id string) (domain.Run, error) {
	r, err := s.runByID(ctx, c, id)
	if err != nil {
		return domain.Run{}, err
	}
	return publicRun(r), nil
}

// RunEvents is the append-only history of one run, newest first.
func (s *Service) RunEvents(ctx context.Context, c domain.Context, id string) ([]domain.RunEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorize(ctx, tx, c); err != nil {
		return nil, err
	}
	if _, err = loadRun(ctx, tx, c.WorkspaceID, id); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,run_id,at_ms,actor_id,kind,detail FROM t3_run_event WHERE workspace_id=? AND run_id=? ORDER BY id DESC LIMIT ?", c.WorkspaceID, id, domain.MaxRunEventsOut)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RunEvent{}
	for rows.Next() {
		var e domain.RunEvent
		var at int64
		var detail string
		if err = rows.Scan(&e.ID, &e.RunID, &at, &e.Actor, &e.Kind, &detail); err != nil {
			return nil, err
		}
		e.At = msStamp(at)
		_ = json.Unmarshal([]byte(detail), &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}
