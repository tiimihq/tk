// Package localapi is the owner-only local transport. It currently authenticates
// the OS account as the scratch workspace's local person, not as a scoped agent.
package localapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tiimihq/tk/internal/app"
	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
	"github.com/tiimihq/tk/internal/secrets"
	"github.com/tiimihq/tk/internal/storage/sqlite"
)

type Request struct {
	Protocol    int             `json:"protocol"`
	WorkspaceID string          `json:"workspaceId"`
	Method      string          `json:"method"`
	Input       json.RawMessage `json:"input"`
	// Credential, when present, authenticates the caller as an agent. It is part of the
	// envelope, never of a command's input. A credential that fails authentication fails the
	// request: it never falls back to a person's access.
	Credential string `json:"credential,omitempty"`
}
type Response struct {
	Result any           `json:"result,omitempty"`
	Error  *domain.Error `json:"error,omitempty"`
}

// Hello is the handshake. protocol, workspaceId and actor are the original v1 fields;
// the rest are additive. instanceId changes every time the service process starts, so a
// client can tell a restarted service from the same one; epoch changes when the database
// is replaced, which invalidates change cursors.
type Hello struct {
	Protocol       int          `json:"protocol"`
	WorkspaceID    string       `json:"workspaceId"`
	Actor          domain.Actor `json:"actor"`
	MinProtocol    int          `json:"minProtocol"`
	MaxProtocol    int          `json:"maxProtocol"`
	InstanceID     string       `json:"instanceId"`
	Epoch          string       `json:"epoch"`
	SchemaVersion  int          `json:"schemaVersion"`
	ServiceVersion string       `json:"serviceVersion"`
	Capabilities   []string     `json:"capabilities"`
	// Scopes is set when the caller is an agent: what its credential allows. Capabilities then
	// lists only the methods those scopes permit, so an agent discovers exactly what it can do.
	Scopes []string `json:"scopes,omitempty"`
}

// Version is the service build version, set by the binary that embeds the service.
var Version = "dev"

// Capabilities lists every method the service implements. Clients use it instead of
// guessing from the version. A test keeps it identical to the dispatch table.
var Capabilities = []string{
	"hello", "issues.create", "issues.update", "issues.get", "issues.search",
	"issues.transition", "issues.readiness", "issues.link", "issues.unlink", "issues.reorder",
	"templates.list", "templates.get", "templates.events", "templates.create", "templates.update", "templates.archive", "templates.restore",
	"imports.sources", "imports.preview", "imports.apply", "imports.runs",
	"metrics.query", "metrics.records", "metrics.definitions", "workspace.get", "workspace.rename", "search.status", "search.rebuild", "attachments.add", "attachments.list", "attachments.get", "attachments.detach", "drafts.get", "drafts.put", "drafts.discard", "views.list", "views.create", "views.update", "views.delete",
	"rules.list", "rules.get", "rules.events", "rules.presets", "rules.create", "rules.update", "rules.archive", "rules.restore", "rules.adopt",
	"fields.list", "fields.events", "fields.create", "fields.update", "fields.archive", "fields.restore",
	"issues.file", "issues.merge_duplicate", "issues.provenance", "schema.describe", "issues.decline", "issues.defer", "issues.split", "comments.list", "comments.add",
	"sprints.list", "sprints.get", "sprints.events", "sprints.report", "sprints.create", "sprints.update", "sprints.add_issues", "sprints.remove_issues", "sprints.start", "sprints.close", "sprints.cancel",
	"projects.list", "projects.get", "projects.events", "projects.create", "projects.update", "projects.archive", "projects.restore", "milestones.create", "milestones.update", "milestones.set_state",
	"inbox.list", "inbox.count", "inbox.mark_read", "inbox.mark_done", "inbox.preferences", "inbox.set_preference",
	"issues.claim", "issues.claim_next", "issues.heartbeat", "issues.release", "issues.claims",
	"changes", "changes.wait", "legacy.preview", "legacy.import", "legacy.finalize",
	"service.status", "service.shutdown",
	"backup.create", "backup.list", "backup.verify", "export.create",
	"teammates.list", "teammates.get", "teammates.profiles", "teammates.events",
	"teammates.create_agent", "teammates.update", "teammates.set_profile", "teammates.deactivate", "teammates.reactivate",
	"teammates.issue_credential", "teammates.credentials", "teammates.revoke_credential",
	"attempts.start", "attempts.record", "attempts.attach_session", "attempts.end_session", "attempts.finish",
	"attempts.cancel", "attempts.answer", "attempts.list", "attempts.get", "attempts.context",
	"reviews.submit", "reviews.accept", "reviews.return", "reviews.reopen", "reviews.list", "reviews.get", "handoffs.record",
	"usage.record", "usage.record_batch", "usage.summary", "usage.events", "usage.adjustments", "usage.allocate", "usage.normalize_legacy",
	"usage.cost", "pricing.rates", "pricing.set_rate", "pricing.clear_rate",
	"forecasts.get", "forecasts.set", "forecasts.adopt", "forecasts.dismiss",
	"budgets.list", "budgets.alerts", "budgets.set", "budgets.retire", "budgets.ack",
	"connections.list", "connections.events", "connections.add", "connections.check", "connections.enable", "connections.disable", "connections.remove", "connections.scan",
	"secrets.list", "secrets.events", "secrets.add", "secrets.replace", "secrets.remove",
	"t3.status", "t3.events", "t3.connect", "t3.check", "t3.disconnect", "t3.options", "t3.set_launch",
	"dispatch.launch", "dispatch.cancel", "dispatch.list", "dispatch.get", "dispatch.events", "dispatch.reconcile",
	"themes.list", "themes.inspect", "themes.install", "themes.compiled", "themes.active", "themes.activate", "themes.reset", "themes.remove", "themes.events",
}

// SecretStore chooses where the service keeps credentials for outside services. It is the operating
// system's credential store; tests replace it so nothing touches a real keychain.
var SecretStore = secrets.Default

const maxWaiters = 64

// Runtime is per-process state: identity of this run and the ability to stop it.
type Runtime struct {
	InstanceID string
	Started    time.Time
	Shutdown   func() // nil when the host cannot stop itself
	waiters    atomic.Int64
	stopping   atomic.Bool
}

func NewRuntime(shutdown func()) *Runtime {
	var b [16]byte
	rand.Read(b[:])
	return &Runtime{InstanceID: hex.EncodeToString(b[:]), Started: time.Now().UTC(), Shutdown: shutdown}
}

type Status struct {
	InstanceID    string `json:"instanceId"`
	PID           int    `json:"pid"`
	StartedAt     string `json:"startedAt"`
	UptimeSeconds int64  `json:"uptimeSeconds"`
	Epoch         string `json:"epoch"`
	SchemaVersion int    `json:"schemaVersion"`
	Waiters       int64  `json:"waiters"`
	Stopping      bool   `json:"stopping"`
}

func decode(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return domain.Fail("validation_failed", e.Error(), "input")
	}
	if e := d.Decode(new(any)); e != io.EOF {
		return domain.Fail("validation_failed", "Expected exactly one JSON value", "input")
	}
	return nil
}

// Dispatch runs a request as the person who owns the workspace.
func Dispatch(ctx context.Context, s *app.Service, c domain.Context, rt *Runtime, r Request) (any, error) {
	return DispatchAs(ctx, s, domain.Principal{Context: c, Human: true}, rt, r)
}

// DispatchAs runs a request as an authenticated principal. An agent is held to its scopes and to
// the human-only list before any handler runs; a method with no access decision is closed to it.
func DispatchAs(ctx context.Context, s *app.Service, p domain.Principal, rt *Runtime, r Request) (any, error) {
	c := p.Context
	if r.Protocol != domain.Protocol {
		return nil, domain.Fail("protocol_incompatible", "Client and service protocol differ", "protocol")
	}
	if rt == nil {
		rt = NewRuntime(nil)
	}
	if r.Method == "hello" {
		epoch, schema, e := s.Info(ctx)
		if e != nil {
			return nil, e
		}
		h := Hello{Protocol: domain.Protocol, WorkspaceID: c.WorkspaceID, Actor: c.Actor, MinProtocol: domain.Protocol, MaxProtocol: domain.Protocol,
			InstanceID: rt.InstanceID, Epoch: epoch, SchemaVersion: schema, ServiceVersion: Version, Capabilities: Capabilities}
		if !p.Human {
			h.Capabilities, h.Scopes = p.VisibleMethods(Capabilities), p.Scopes
		}
		return h, nil
	}
	if r.WorkspaceID != c.WorkspaceID {
		return nil, domain.Fail("permission_denied", "Workspace mismatch", "workspaceId")
	}
	if e := p.Allows(r.Method); e != nil {
		return nil, e
	}
	switch r.Method {
	case "issues.create":
		var in domain.Create
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Create(ctx, c, in)
	case "issues.update":
		var in domain.Update
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Update(ctx, c, in)
	case "issues.transition":
		var in domain.Transition
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Transition(ctx, c, in)
	case "issues.link", "issues.unlink":
		var in domain.Link
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "issues.link" {
			return s.Link(ctx, c, in)
		}
		return s.Unlink(ctx, c, in)
	case "issues.reorder":
		var in domain.Reorder
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Reorder(ctx, c, in)
	case "issues.claim":
		var in domain.ClaimRequest
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Claim(ctx, c, in)
	case "issues.claim_next":
		var in domain.ClaimNext
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ClaimNext(ctx, c, in)
	case "issues.heartbeat":
		var in domain.Heartbeat
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Heartbeat(ctx, c, in)
	case "issues.release":
		var in domain.Release
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Release(ctx, c, in)
	case "issues.claims":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Claims(ctx, c, in.ID)
	case "teammates.list":
		var in domain.TeammateQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListTeammates(ctx, c, in)
	case "teammates.get", "teammates.profiles", "teammates.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		switch r.Method {
		case "teammates.get":
			return s.GetTeammate(ctx, c, in.ID)
		case "teammates.profiles":
			return s.Profiles(ctx, c, in.ID)
		}
		return s.TeammateEvents(ctx, c, in.ID)
	case "teammates.create_agent":
		var in domain.CreateAgent
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateAgent(ctx, c, in)
	case "teammates.update":
		var in domain.UpdateTeammate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateTeammate(ctx, c, in)
	case "teammates.set_profile":
		var in domain.SetProfile
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetProfile(ctx, c, in)
	case "reviews.submit":
		var in domain.SubmitWork
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SubmitWork(ctx, c, in)
	case "reviews.accept":
		var in domain.AcceptWork
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AcceptWork(ctx, c, in)
	case "reviews.return":
		var in domain.ReturnWork
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ReturnWork(ctx, c, in)
	case "reviews.reopen":
		var in domain.ReopenWork
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ReopenWork(ctx, c, in)
	case "reviews.list":
		var in domain.ReviewQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListSubmissions(ctx, c, in)
	case "reviews.get":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.GetSubmission(ctx, c, in.ID)
	case "handoffs.record":
		var in domain.RecordHandoff
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RecordHandoff(ctx, c, in)
	case "attempts.start":
		var in domain.StartAttempt
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.StartAttempt(ctx, c, in)
	case "attempts.record":
		var in domain.RecordEvent
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RecordEvent(ctx, c, in)
	case "attempts.attach_session":
		var in domain.AttachSession
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AttachSession(ctx, c, in)
	case "attempts.end_session":
		var in domain.EndSession
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.EndSession(ctx, c, in)
	case "attempts.finish":
		var in domain.FinishAttempt
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.FinishAttempt(ctx, c, in)
	case "attempts.cancel":
		var in domain.CancelAttempt
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CancelAttempt(ctx, c, in)
	case "attempts.answer":
		var in domain.AnswerQuestion
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AnswerQuestion(ctx, c, in)
	case "attempts.list", "attempts.context":
		var in struct {
			ID string `json:"id"` // an issue ID or identifier
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "attempts.list" {
			return s.ListAttempts(ctx, c, in.ID)
		}
		return s.AttemptContext(ctx, c, in.ID)
	case "usage.record":
		var in domain.RecordUsage
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RecordUsage(ctx, c, in)
	case "usage.record_batch":
		var in domain.RecordUsageBatch
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RecordUsageBatch(ctx, c, in)
	case "usage.summary":
		var in domain.UsageQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UsageSummary(ctx, c, in)
	case "usage.events":
		var in domain.UsageEventsQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UsageEvents(ctx, c, in)
	case "usage.adjustments":
		var in struct {
			EventID string `json:"eventId"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UsageAdjustments(ctx, c, in.EventID)
	case "usage.allocate":
		var in domain.AllocateUsage
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AllocateUsage(ctx, c, in)
	case "usage.normalize_legacy":
		var in struct {
			OperationID string `json:"operationId"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.NormalizeLegacyUsage(ctx, c, in.OperationID)
	case "budgets.list":
		return s.Budgets(ctx, c)
	case "budgets.alerts":
		return s.BudgetAlerts(ctx, c)
	case "budgets.set":
		var in domain.SetBudget
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetBudget(ctx, c, in)
	case "budgets.retire":
		var in domain.RetireBudget
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RetireBudget(ctx, c, in)
	case "budgets.ack":
		var in domain.AckAlert
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AckBudgetAlert(ctx, c, in)
	case "forecasts.get":
		var in struct {
			IssueID string `json:"issueId"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Forecasts(ctx, c, in.IssueID)
	case "forecasts.set":
		var in domain.SetForecast
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetForecast(ctx, c, in)
	case "forecasts.adopt", "forecasts.dismiss":
		var in domain.ForecastRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "forecasts.adopt" {
			return s.AdoptForecast(ctx, c, in)
		}
		return s.DismissForecast(ctx, c, in)
	case "usage.cost":
		var in domain.CostQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UsageCost(ctx, c, in)
	case "pricing.rates":
		return s.PricingRates(ctx, c)
	case "pricing.set_rate":
		var in domain.SetRate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetRate(ctx, c, in)
	case "pricing.clear_rate":
		var in domain.ClearRate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ClearRate(ctx, c, in)
	case "connections.list":
		return s.ConnectionsList(ctx, c)
	case "connections.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ConnectionEvents(ctx, c, in.ID)
	case "connections.add":
		var in domain.AddConnection
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AddConnection(ctx, c, in)
	case "connections.check", "connections.enable", "connections.disable", "connections.remove":
		var in domain.ConnectionRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		switch r.Method {
		case "connections.check":
			return s.CheckConnection(ctx, c, in)
		case "connections.enable":
			return s.EnableConnection(ctx, c, in)
		case "connections.disable":
			return s.DisableConnection(ctx, c, in)
		}
		return s.RemoveConnection(ctx, c, in)
	case "sprints.list":
		var in domain.SprintQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListSprints(ctx, c, in)
	case "sprints.get", "sprints.events", "sprints.report":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		switch r.Method {
		case "sprints.get":
			return s.GetSprint(ctx, c, in.ID)
		case "sprints.events":
			return s.SprintEvents(ctx, c, in.ID)
		}
		return s.SprintReport(ctx, c, in.ID)
	case "sprints.create":
		var in domain.CreateSprint
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateSprint(ctx, c, in)
	case "sprints.update":
		var in domain.UpdateSprint
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateSprint(ctx, c, in)
	case "sprints.add_issues", "sprints.remove_issues":
		var in domain.SprintScope
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "sprints.add_issues" {
			return s.AddToSprint(ctx, c, in)
		}
		return s.RemoveFromSprint(ctx, c, in)
	case "sprints.start", "sprints.cancel":
		var in domain.SprintRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "sprints.start" {
			return s.StartSprint(ctx, c, in)
		}
		return s.CancelSprint(ctx, c, in)
	case "sprints.close":
		var in domain.CloseSprint
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CloseSprint(ctx, c, in)
	case "projects.list":
		var in domain.ProjectQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListProjects(ctx, c, in)
	case "projects.get", "projects.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "projects.get" {
			return s.GetProject(ctx, c, in.ID)
		}
		return s.ProjectEvents(ctx, c, in.ID)
	case "projects.create":
		var in domain.CreateProject
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateProject(ctx, c, in)
	case "projects.update":
		var in domain.UpdateProject
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateProject(ctx, c, in)
	case "projects.archive", "projects.restore":
		var in domain.ProjectRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "projects.archive" {
			return s.ArchiveProject(ctx, c, in)
		}
		return s.RestoreProject(ctx, c, in)
	case "milestones.create":
		var in domain.CreateMilestone
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateMilestone(ctx, c, in)
	case "milestones.update":
		var in domain.UpdateMilestone
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateMilestone(ctx, c, in)
	case "milestones.set_state":
		var in domain.SetMilestoneState
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetMilestoneState(ctx, c, in)
	case "inbox.list":
		var in domain.InboxQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.InboxList(ctx, c, in)
	case "inbox.count":
		return s.InboxCount(ctx, c)
	case "inbox.mark_read", "inbox.mark_done":
		var in domain.InboxMark
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "inbox.mark_read" {
			return s.InboxMarkRead(ctx, c, in)
		}
		return s.InboxMarkDone(ctx, c, in)
	case "inbox.preferences":
		return s.InboxPreferences(ctx, c)
	case "inbox.set_preference":
		var in domain.SetInboxPreference
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetInboxPreference(ctx, c, in)
	case "fields.list":
		return s.FieldsList(ctx, c)
	case "fields.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.FieldEvents(ctx, c, in.ID)
	case "fields.create":
		var in domain.CreateField
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateField(ctx, c, in)
	case "fields.update":
		var in domain.UpdateField
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateField(ctx, c, in)
	case "fields.archive", "fields.restore":
		var in domain.FieldRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "fields.archive" {
			return s.ArchiveField(ctx, c, in)
		}
		return s.RestoreField(ctx, c, in)
	case "attachments.add":
		var in domain.AddAttachment
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AddAttachment(ctx, c, in)
	case "attachments.list":
		var in domain.AttachmentQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Attachments(ctx, c, in)
	case "attachments.get":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Attachment(ctx, c, in.ID)
	case "attachments.detach":
		var in domain.DetachAttachment
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.DetachAttachment(ctx, c, in)
	case "drafts.get", "drafts.discard":
		var in domain.DraftKey
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "drafts.get" {
			return s.GetDraft(ctx, c, in)
		}
		return s.DiscardDraft(ctx, c, in)
	case "drafts.put":
		var in domain.PutDraft
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.PutDraft(ctx, c, in)
	case "search.status":
		return s.SearchStatus(ctx, c)
	case "search.rebuild":
		return s.SearchRebuild(ctx, c)
	case "views.list":
		return s.Views(ctx, c)
	case "views.create":
		var in domain.CreateView
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateView(ctx, c, in)
	case "views.update":
		var in domain.UpdateView
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateView(ctx, c, in)
	case "views.delete":
		var in domain.ViewRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.DeleteView(ctx, c, in)
	case "workspace.get":
		return s.Workspace(ctx, c)
	case "workspace.rename":
		var in domain.RenameWorkspace
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RenameWorkspace(ctx, c, in)
	case "metrics.query":
		var in domain.MetricsQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Metrics(ctx, c, in)
	case "metrics.records":
		var in domain.MetricsRecordsQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.MetricRecords(ctx, c, in)
	case "metrics.definitions":
		return s.MetricsDefinitions(ctx, c)
	case "rules.list":
		var in domain.RuleQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListRules(ctx, c, in)
	case "rules.presets":
		return s.RulePresets(ctx, c)
	case "rules.get", "rules.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "rules.get" {
			return s.GetRule(ctx, c, in.ID)
		}
		return s.RuleEvents(ctx, c, in.ID)
	case "rules.create":
		var in domain.CreateRule
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateRule(ctx, c, in)
	case "rules.update":
		var in domain.UpdateRule
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateRule(ctx, c, in)
	case "rules.adopt":
		var in domain.AdoptRule
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AdoptRule(ctx, c, in)
	case "rules.archive", "rules.restore":
		var in domain.RuleRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "rules.archive" {
			return s.ArchiveRule(ctx, c, in)
		}
		return s.RestoreRule(ctx, c, in)
	case "templates.list":
		var in domain.TemplateQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListTemplates(ctx, c, in)
	case "templates.get", "templates.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "templates.get" {
			return s.GetTemplate(ctx, c, in.ID)
		}
		return s.TemplateEvents(ctx, c, in.ID)
	case "templates.create":
		var in domain.CreateTemplate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CreateTemplate(ctx, c, in)
	case "templates.update":
		var in domain.UpdateTemplate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.UpdateTemplate(ctx, c, in)
	case "templates.archive", "templates.restore":
		var in domain.TemplateRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "templates.archive" {
			return s.ArchiveTemplate(ctx, c, in)
		}
		return s.RestoreTemplate(ctx, c, in)
	case "issues.file":
		var in domain.File
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.FileIssue(ctx, c, in)
	case "issues.merge_duplicate":
		var in domain.MergeDuplicate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.MergeDuplicate(ctx, c, in)
	case "issues.decline":
		var in domain.Decline
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Decline(ctx, c, in)
	case "issues.defer":
		var in domain.Defer
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Defer(ctx, c, in)
	case "comments.list":
		var in struct {
			IssueID string `json:"issueId"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Comments(ctx, c, in.IssueID)
	case "comments.add":
		var in domain.AddComment
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AddComment(ctx, c, in)
	case "issues.split":
		var in domain.Split
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Split(ctx, c, in)
	case "issues.provenance":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.IssueProvenance(ctx, c, in.ID)
	case "schema.describe":
		sc, e := s.Schema(ctx, c)
		if e != nil {
			return nil, e
		}
		sc.Methods = Capabilities
		if !p.Human {
			sc.Methods = p.VisibleMethods(Capabilities)
		}
		return sc, nil
	case "t3.status":
		return s.T3Status(ctx, c)
	case "t3.events":
		return s.T3Events(ctx, c)
	case "t3.connect":
		var in domain.ConnectT3
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ConnectT3(ctx, c, in)
	case "t3.check":
		var in domain.T3Ref
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CheckT3(ctx, c, in)
	case "imports.sources":
		return s.ImportSources(ctx, c)
	case "imports.runs":
		return s.ImportRuns(ctx, c)
	case "imports.preview", "imports.apply":
		var in domain.ImportRequest
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "imports.preview" {
			return s.PreviewImport(ctx, c, in)
		}
		return s.ApplyImport(ctx, c, in)
	case "themes.list":
		return s.ThemesList(ctx, c)
	case "themes.inspect":
		var in domain.ThemeArchive
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.InspectTheme(ctx, c, in)
	case "themes.install":
		var in domain.InstallTheme
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.InstallTheme(ctx, c, in)
	case "themes.compiled":
		var in domain.ThemeRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CompiledTheme(ctx, c, in)
	case "themes.active":
		return s.ActiveTheme(ctx, c)
	case "themes.activate":
		var in domain.ActivateTheme
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ActivateTheme(ctx, c, in)
	case "themes.reset":
		var in domain.ThemeOp
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ResetTheme(ctx, c, in)
	case "themes.remove":
		var in domain.RemoveTheme
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RemoveTheme(ctx, c, in)
	case "themes.events":
		return s.ThemeEvents(ctx, c)
	case "t3.options":
		var in domain.RunOptionsQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.T3RunOptions(ctx, c, in)
	case "t3.set_launch":
		var in domain.SetLaunch
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SetLaunch(ctx, c, in)
	case "dispatch.launch":
		var in domain.LaunchRun
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.LaunchRun(ctx, c, in)
	case "dispatch.cancel":
		var in domain.CancelRun
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.CancelRun(ctx, c, in)
	case "dispatch.list":
		var in domain.RunQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListRuns(ctx, c, in)
	case "dispatch.get", "dispatch.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "dispatch.get" {
			return s.GetRun(ctx, c, in.ID)
		}
		return s.RunEvents(ctx, c, in.ID)
	case "dispatch.reconcile":
		return s.ReconcileNow(ctx, c)
	case "t3.disconnect":
		var in domain.T3Ref
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.DisconnectT3(ctx, c, in)
	case "secrets.list":
		return s.SecretsList(ctx, c)
	case "secrets.events":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.SecretEvents(ctx, c, in.ID)
	case "secrets.add":
		var in domain.AddSecret
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.AddSecret(ctx, c, in)
	case "secrets.replace":
		var in domain.ReplaceSecret
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ReplaceSecret(ctx, c, in)
	case "secrets.remove":
		var in domain.SecretRef
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RemoveSecret(ctx, c, in)
	case "connections.scan":
		var in domain.ScanRequest
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ScanConnections(ctx, c, in)
	case "attempts.get":
		var in domain.AttemptQuery
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.GetAttempt(ctx, c, in)
	case "teammates.issue_credential":
		var in domain.IssueCredential
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.IssueCredential(ctx, c, in)
	case "teammates.credentials":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.ListCredentials(ctx, c, in.ID)
	case "teammates.revoke_credential":
		var in domain.RevokeCredential
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.RevokeCredential(ctx, c, in)
	case "teammates.deactivate":
		var in domain.Deactivate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Deactivate(ctx, c, in)
	case "teammates.reactivate":
		var in domain.Reactivate
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Reactivate(ctx, c, in)
	case "backup.create", "backup.list", "export.create":
		var in struct{}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		switch r.Method {
		case "backup.create":
			return s.CreateBackup(ctx, c)
		case "backup.list":
			return s.ListBackups(ctx, c)
		}
		return s.Export(ctx, c)
	case "backup.verify":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.VerifyBackup(ctx, c, in.ID)
	case "issues.readiness":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Readiness(ctx, c, in.ID)
	case "issues.get":
		var in struct {
			ID string `json:"id"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Get(ctx, c, in.ID)
	case "issues.search":
		var in domain.Query
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Search(ctx, c, in)
	case "changes":
		var in struct {
			After int64 `json:"after,string"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.Changes(ctx, c, in.After)
	case "changes.wait":
		var in struct {
			After     int64  `json:"after,string"`
			Epoch     string `json:"epoch"`
			TimeoutMs int    `json:"timeoutMs"`
		}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if in.TimeoutMs < 0 {
			return nil, domain.Fail("validation_failed", "timeoutMs must not be negative", "timeoutMs")
		}
		if rt.waiters.Add(1) > maxWaiters {
			rt.waiters.Add(-1)
			return nil, domain.Fail("resource_exhausted", "Too many clients are waiting for changes; retry shortly", "")
		}
		defer rt.waiters.Add(-1)
		return s.WaitChanges(ctx, c, in.After, in.Epoch, time.Duration(in.TimeoutMs)*time.Millisecond)
	case "service.status":
		var in struct{}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		epoch, schema, e := s.Info(ctx)
		if e != nil {
			return nil, e
		}
		return Status{InstanceID: rt.InstanceID, PID: os.Getpid(), StartedAt: rt.Started.Format(time.RFC3339), UptimeSeconds: int64(time.Since(rt.Started).Seconds()),
			Epoch: epoch, SchemaVersion: schema, Waiters: rt.waiters.Load(), Stopping: rt.stopping.Load()}, nil
	case "service.shutdown":
		var in struct{}
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if c.Actor.Kind != "human" {
			return nil, domain.Fail("permission_denied", "Only a person can stop the service", "actor")
		}
		if rt.Shutdown == nil {
			return nil, domain.Fail("capability_unavailable", "This host cannot stop the service", "")
		}
		if rt.stopping.CompareAndSwap(false, true) {
			// Reply first; stopping drains in-flight calls and releases subscribers.
			time.AfterFunc(100*time.Millisecond, rt.Shutdown)
		}
		return map[string]bool{"stopping": true}, nil
	case "legacy.preview", "legacy.import":
		var in domain.LegacyImportRequest
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		if r.Method == "legacy.preview" {
			return s.PreviewLegacy(ctx, c, in)
		}
		return s.ImportLegacy(ctx, c, in)
	case "legacy.finalize":
		var in domain.LegacyFinalizeRequest
		if e := decode(r.Input, &in); e != nil {
			return nil, e
		}
		return s.FinalizeLegacy(ctx, c, in)
	default:
		return nil, domain.Fail("capability_unavailable", "Unknown method", "method")
	}
}
func Handler(s *app.Service, c domain.Context, rt *Runtime) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "POST" || r.URL.Path != "/v1" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, domain.MaxImportRequestSize))
		var req Request
		if e == nil {
			e = decode(raw, &req)
		}
		// Only a method that carries a file may be large, and each has its own bound; every other request keeps the small one.
		if e == nil && len(raw) > 128*1024 {
			limit := 128 * 1024
			switch req.Method {
			case "themes.inspect", "themes.install":
				limit = domain.MaxThemeRequestSize
			case "imports.preview", "imports.apply":
				limit = domain.MaxImportRequestSize
			case "attachments.add":
				limit = domain.MaxAttachmentRequestSize
			case "drafts.put":
				limit = domain.MaxDraftRequestSize
			}
			if len(raw) > limit {
				e = domain.Fail("request_too_large", fmt.Sprintf("This request is larger than the %d bytes this method accepts", limit), "")
			}
		}
		var result any
		if e == nil {
			ctx, cancel := context.WithTimeout(r.Context(), methodTimeout(req.Method))
			defer cancel()
			principal := domain.Principal{Context: c, Human: true}
			if req.Credential != "" {
				// A credential that does not authenticate fails the request. It is never
				// ignored in favour of the person's access.
				principal, e = s.Authenticate(ctx, req.Credential)
			}
			if e == nil {
				result, e = DispatchAs(ctx, s, principal, rt, req)
			}
		}
		response := Response{Result: result}
		if e != nil {
			var de *domain.Error
			if !errors.As(e, &de) {
				de = &domain.Error{Code: "internal_error", Message: "Local operation failed; no success was confirmed"}
			}
			response = Response{Error: de}
		}
		json.NewEncoder(w).Encode(response)
	})
}

// Serve holds the instance lock for the entire database lifetime. A second
// service cannot delete the live socket or acquire a competing write connection.
func Serve(ctx context.Context, dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("scratch directory must be absolute")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("scratch directory must be a real directory with mode 0700")
	}
	unlock, e := lock(filepath.Join(dir, "service.lock"))
	if e != nil {
		return e
	}
	defer unlock()
	socket := filepath.Join(dir, "service.sock")
	if info, e := os.Lstat(socket); e == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to replace non-socket %s", socket)
		}
		if e = os.Remove(socket); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	// A restore cut short by a crash is finished (or cancelled) before anything opens the
	// database; otherwise a fresh empty database would be created and the data would look lost.
	if note, e := backup.RecoverInterrupted(dir); e != nil {
		return e
	} else if note != "" {
		log.Printf("tiimi-service: %s", note)
	}
	db, e := sqlite.Open(filepath.Join(dir, "workspace.db"))
	if e != nil {
		return e
	}
	defer db.Close()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	service := app.New(db)
	service.SetDataDir(dir)
	service.SetBuild(Version)
	service.SetSecretStore(SecretStore())
	service.SetSafeAppearance(SafeAppearance)
	identity, e := service.Bootstrap()
	if e != nil {
		return e
	}
	raw, e := net.Listen("unix", socket)
	if e != nil {
		return e
	}
	defer raw.Close()
	if e = os.Chmod(socket, 0600); e != nil {
		return e
	}
	// Leases lapse on their own: sweep at startup (claims that expired while the service was
	// down are recovered) and periodically. Claim commands also sweep before they decide.
	var sweeper sync.WaitGroup
	defer func() { stop(); sweeper.Wait() }() // before db.Close
	sweeper.Add(1)
	go func() {
		defer sweeper.Done()
		sweep := func() {
			if n, err := service.ExpireClaims(ctx); err != nil && ctx.Err() == nil {
				log.Printf("tiimi-service: lease sweep failed: %v", err)
			} else if n > 0 {
				log.Printf("tiimi-service: expired %d lapsed claim(s)", n)
			}
		}
		autoBackup := func() {
			if e, err := service.AutoBackup(ctx); err != nil && ctx.Err() == nil {
				log.Printf("tiimi-service: scheduled backup failed: %v", err)
			} else if e != nil {
				log.Printf("tiimi-service: scheduled backup %s", e.ID)
			}
		}
		// Usage from linked sessions is collected in the background, only for connections a person enabled.
		collectUsage := func() {
			if err := service.CollectEnabled(ctx); err != nil && ctx.Err() == nil {
				log.Printf("tiimi-service: usage collection: %v", err)
			}
		}
		// Budgets are checked against the usage that has arrived; this only raises warnings.
		checkBudgets := func() {
			if err := service.EvaluateBudgets(ctx); err != nil && ctx.Err() == nil {
				log.Printf("tiimi-service: budget check: %v", err)
			}
		}
		// Runs started in T3 are followed here: launches confirmed, claims kept alive, stops delivered, endings
		// learned. This never starts a run.
		reconcileRuns := func() {
			if err := service.ReconcileRuns(ctx); err != nil && ctx.Err() == nil {
				log.Printf("tiimi-service: T3 runs: %v", err)
			}
		}
		sweep()
		autoBackup()
		collectUsage()
		checkBudgets()
		reconcileRuns()
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		lastBackupCheck := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				sweep()
				collectUsage()
				checkBudgets()
				reconcileRuns()
				if time.Since(lastBackupCheck) >= time.Hour {
					lastBackupCheck = time.Now()
					autoBackup()
				}
			}
		}
	}()
	listener := newGuardedListener(raw)
	rt := NewRuntime(stop)
	server := &http.Server{Handler: Handler(service, identity, rt), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			service.Close() // release subscribers so the drain below is quick
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			server.Shutdown(shutdown)
		case <-done:
		}
	}()
	e = server.Serve(listener)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}

// methodTimeout bounds a call. Imports read and write whole legacy stores in one transaction;
// a timeout rolls it back completely, so the limit is generous but finite.
func methodTimeout(method string) time.Duration {
	if strings.HasPrefix(method, "legacy.") {
		return 110 * time.Second
	}
	if method == "backup.create" || method == "backup.verify" || method == "export.create" {
		return 110 * time.Second
	}
	if method == "changes.wait" {
		return app.MaxWait + 5*time.Second
	}
	return 5 * time.Second
}

// ErrUnavailable marks a transport failure: the call may or may not have reached the
// service. It is never returned for a structured service error.
var ErrUnavailable = errors.New("local service unavailable")

type Client struct{ http *http.Client }

func NewClient(dir string) *Client {
	return &Client{&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "service.sock"))
	}}}}
}
func (c *Client) Call(ctx context.Context, r Request) (json.RawMessage, error) {
	raw, e := json.Marshal(r)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, methodTimeout(r.Method)+3*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", "http://local/v1", bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	res, e := c.http.Do(req)
	if e != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, e)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnavailable, res.StatusCode)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *domain.Error   `json:"error"`
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, responseLimit(r.Method))).Decode(&envelope); e != nil {
		return nil, e
	}
	if envelope.Error != nil {
		return nil, envelope.Error
	}
	return envelope.Result, nil
}

// responseLimit bounds how much of an answer the client reads. Only a method that returns a file may be large: an
// attachment is at most 10 MiB, about 13.4 MiB as base64.
func responseLimit(method string) int64 {
	if method == "attachments.get" {
		return domain.MaxAttachmentRequestSize + 64<<10
	}
	return 2 << 20
}
