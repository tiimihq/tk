// Protocol v1. Revisions and feed cursors are decimal strings on the wire.
export type Status='draft'|'triage'|'ready'|'in_progress'|'in_review'|'done'|'canceled';
export type IssueType='epic'|'story'|'task'|'bug'|'spike';
export type Priority='urgent'|'high'|'medium'|'low'|'unprioritized';
export const ISSUE_TYPES:readonly IssueType[]=['epic','story','task','bug','spike'];
export const PRIORITIES:readonly Priority[]=['urgent','high','medium','low','unprioritized'];
export const STATUSES:readonly Status[]=['draft','triage','ready','in_progress','in_review','done','canceled'];
export interface Issue {id:string;identifier:string;workspaceId:string;title:string;description:string;status:Status;creatorId:string;ownerId:string|null;executorId:string|null;reviewerId:string|null;revision:string;createdAt:string;updatedAt:string;type:IssueType;priority:Priority;parentId:string|null;rank:string;storyPoints:number|null;acceptance:string[];context:string;validationPlan:string;executionPolicy:string;workKind:'coding'|'other';repository:string;baseRef:string;customFields:Record<string,unknown>;projectId:string|null;milestoneId:string|null;/** The day a deferred Triage issue returns to the queue (F09), at its start in deferredTimezone. */deferredUntil?:string|null;deferredTimezone?:string|null}
/** Every filter applies together. ownerId, executorId, reviewerId and creatorId may be "me": whoever runs the search. */
export interface Query {text:string;status?:Status;open?:boolean;creatorId?:string;ownerId?:string;executorId?:string;reviewerId?:string;executorKind?:'human'|'agent'|'none';type?:IssueType;priority?:Priority;parentId?:string;sort?:'created'|'rank';limit:number;offset:number;fieldId?:string;fieldValue?:string;projectId?:string;milestoneId?:string;sprintId?:string;unscheduled?:boolean;/** hide: leave out Triage issues deferred to a later date (the triage queue); only: just those. */deferred?:'hide'|'only'}
/** A piece of matched text; hit marks the matched words. Plain text, never markup. */
export interface Segment {text:string;hit?:boolean}
export interface Match {issueId:string;reason:'identifier'|'text'|'filter';fields:string[];title?:Segment[];snippet?:Segment[]}
/** total counts matches up to 10,000; totalCapped says there are more. matches says why each issue on the page matched. */
export interface Results {issues:Issue[];hasMore:boolean;coverage:'local-workspace';total?:number;totalCapped?:boolean;matches?:Match[]}
export interface IndexStatus {issues:number;indexed:number;missing:number;orphaned:number;outdated:number;current:boolean;checkedAt:string}
export type ViewQuery=Omit<Query,'limit'|'offset'>&{limit?:number;offset?:number};
export interface SavedView {id:string;name:string;query:ViewQuery;createdBy:string;createdAt:string;updatedAt:string;revision:string}
export interface Hello {protocol:1;workspaceId:string;actor:{id:string;kind:'human'|'agent'};minProtocol?:number;maxProtocol?:number;instanceId?:string;epoch?:string;schemaVersion?:number;serviceVersion?:string;capabilities?:string[];/** Set when the caller is an agent: the scopes its credential carries. */scopes?:Scope[]}
export interface Change {cursor:string;issueId:string;revision:string;actorId:string}
/** A page of committed changes. Cursors are valid only within one epoch; head is the newest cursor when read. */
export interface ChangeBatch {epoch:string;head:string;changes:Change[];hasMore:boolean}
export interface WaitInput {after:string;epoch?:string;timeoutMs?:number}
export interface Update {operationId:string;id:string;expectedRevision:string;title?:string;description?:string;type?:IssueType;priority?:Priority;
 /** '' clears the parent. */parentId?:string;/** '' clears the role. */ownerId?:string;executorId?:string;reviewerId?:string;/** 0 clears the estimate. */storyPoints?:number;
 acceptance?:string[];context?:string;validationPlan?:string;executionPolicy?:string;workKind?:'coding'|'other';repository?:string;baseRef?:string;customFields?:Record<string,unknown>;projectId?:string;milestoneId?:string}
export interface Create {operationId:string;title:string;description:string;type?:IssueType;priority?:Priority}
export interface Transition {operationId:string;id:string;expectedRevision:string;to:Status}
export interface Link {operationId:string;fromId:string;toId:string;kind:'blocks'|'relates'|'duplicates'}
/** Exactly one of afterId, beforeId, top, bottom. */
export interface Reorder {operationId:string;id:string;expectedRevision:string;afterId?:string;beforeId?:string;top?:boolean;bottom?:boolean}
/** A leased, exclusive right to execute an issue. generation is the fencing token: present claimId and generation with every mutation. */
export interface Claim {id:string;issueId:string;holderId:string;generation:string;state:'active'|'released'|'expired'|'superseded';leaseSeconds:number;acquiredAt:string;heartbeatAt:string;expiresAt:string;endedAt:string|null;endReason:string;profileRevision:number|null}
export interface ClaimRequest {operationId:string;id:string;expectedRevision?:string;leaseSeconds?:number}
export interface ClaimNext {operationId:string;leaseSeconds?:number}
export interface ClaimResult {claim:Claim;issue:Issue}
export interface Heartbeat {id:string;claimId:string;generation:string;leaseSeconds?:number}
/** force lets a person end someone else's claim; claimId must still name the claim they saw. */
export interface Release {operationId:string;id:string;claimId:string;generation:string;reason?:string;force?:boolean}
export type BackupKind='auto'|'manual'|'pre-upgrade'|'pre-restore'|'unknown';
/** checksumVerified is true only when a manifest exists and the file matches it; verified alone means the structure is sound. */
export interface BackupEntry {id:string;kind:BackupKind;path:string;createdAt:string;bytes:number;sha256?:string;schemaVersion?:number;epoch?:string;counts?:Record<string,number>;appVersion?:string;verified:boolean;checksumVerified:boolean;problems?:string[]}
export interface ExportResult {path:string;csvPath:string;bytes:number;exportedAt:string;counts:Record<string,number>;excluded:string[]}
export type Harness='claude-code'|'codex'|'gemini'|'cursor'|'t3'|'other';
/** A declared configuration, not a verified integration: nothing proves the harness is installed, signed in or launchable. verified is always false today. */
export interface AgentProfile {revision:number;harness:Harness;environment:string;provider:string;model:string;instructionsRef:string;policies:string[];maxConcurrent:number;note:string;createdAt:string;createdBy:string;verified:boolean}
export interface ProfileInput {harness:Harness;environment?:string;provider?:string;model?:string;instructionsRef?:string;policies?:string[];maxConcurrent?:number;note?:string}
export interface OpenWork {executor:number;owner:number;reviewer:number;activeClaims:number}
/** origin 'import' marks weaker attribution: the actor came from a legacy tk store, not from a verified teammate action. */
export interface Teammate {id:string;kind:'human'|'agent';name:string;role:string;active:boolean;stewardId:string|null;origin:'native'|'import';deactivatedAt:string|null;deactivatedBy:string|null;deactivationReason:string;profile:AgentProfile|null;openWork:OpenWork}
export interface CreateAgent {operationId:string;name:string;role?:string;stewardId?:string;profile:ProfileInput}
export interface UpdateTeammate {operationId:string;id:string;name?:string;role?:string;stewardId?:string}
export interface AssignedIssue {id:string;identifier:string;title:string;status:Status;roles:('executor'|'owner'|'reviewer')[]}
export interface DeactivationResult {teammate:Teammate;releasedClaims:number;needsAttention:AssignedIssue[];needsTotal:number}
export interface TeammateEvent {id:string;at:string;byId:string;kind:'created'|'renamed'|'role_changed'|'steward_changed'|'profile_revised'|'deactivated'|'reactivated';detail:unknown}
export type Scope='issues:read'|'issues:create'|'issues:update'|'issues:transition'|'work:claim'|'teammates:read';
export const SCOPES:readonly Scope[]=['issues:read','issues:create','issues:update','issues:transition','work:claim','teammates:read'];
/** Never contains the secret. prefix is the start of the token, enough to recognise it and not enough to use it. */
export interface AgentCredential {id:string;agentId:string;label:string;prefix:string;scopes:Scope[];createdAt:string;createdBy:string;expiresAt:string;lastUsedAt:string|null;revokedAt:string|null;revokeReason:string;status:'active'|'expired'|'revoked'}
/** secret is shown exactly once, when the credential is created, and cannot be recovered. */
export interface IssuedCredential {credential:AgentCredential;secret:string}
export type AttemptState='running'|'waiting'|'interrupted'|'succeeded'|'failed'|'canceled';
export type AttemptEventKind='started'|'progress'|'note'|'question'|'answer'|'session_attached'|'child_attached'|'child_ended'|'brief_changed'|'interrupted'|'finished'|'canceled';
/** An attempt is one execution under a claim. Its state is independent of the issue's: a finished attempt never moves the issue, and succeeded is not accepted. */
export interface Attempt {id:string;issueId:string;number:number;actorId:string;claimId:string|null;state:AttemptState;resumesAttemptId:string|null;issueRevision:string;profileRevision:number|null;startedAt:string;endedAt:string|null;endReason:string;summary:string;sessions:number;events:number;
 /** True when the issue's brief has changed since this attempt froze its copy. */briefStale:boolean}
export interface AttemptSession {id:string;attemptId:string;parentId:string|null;kind:'session'|'child';harness:Harness;externalId:string;externalUrl:string;label:string;attachedAt:string;endedAt:string|null}
/** late is true for an event that arrived after its attempt ended; it was kept and changed nothing. */
export interface AttemptEvent {id:string;attemptId:string;actorId:string;at:string;kind:AttemptEventKind;late:boolean;dedupeKey:string|null;sessionId:string|null;payload:unknown}
export interface Brief {identifier:string;title:string;type:IssueType;description:string;acceptance:string[];context:string;validationPlan:string;executionPolicy:string;workKind:'coding'|'other';repository:string;baseRef:string}
/** brief and profile are exactly what the attempt was given and ran as, frozen when it started. */
export interface AttemptDetail {attempt:Attempt;brief:Brief;profile:AgentProfile|null;briefChanged:string[];sessions:AttemptSession[];events:AttemptEvent[];hasMoreEvents:boolean}
export interface AttemptSummary {attempt:Attempt;briefChanged:string[];lastEvents:AttemptEvent[]}
/** What a worker taking an issue over reads first. It is context, not a promise that any provider conversation can be resumed. */
export interface AttemptContext {issue:Issue;active:Attempt|null;previous:AttemptSummary[];/** The latest handoff sheet left on this issue. */lastHandoff:Handoff|null}
export interface SessionInput {kind?:'session'|'child';harness:Harness;externalId:string;externalUrl?:string;label?:string;parentSessionId?:string}
export type SubmissionState='pending'|'accepted'|'returned'|'withdrawn'|'reopened';
export type EvidenceKind='check'|'commit'|'link'|'artifact'|'note';
/** Which fields apply depends on kind: check (result, command, output), commit (repository, sha, branch), link (url), artifact (url or path, sha256), note (text). A field that does not belong to the kind is refused. */
export interface EvidenceInput {kind:EvidenceKind;label:string;result?:'pass'|'fail'|'skipped'|'unknown';command?:string;output?:string;repository?:string;sha?:string;branch?:string;url?:string;path?:string;sha256?:string;text?:string}
export interface EvidenceItem {id:string;position:number;evidence:EvidenceInput}
export interface HandoffInput {done?:string;next?:string;failedApproaches?:string[];questions?:string[]}
export interface Handoff {id:string;issueId:string;attemptId:string;actorId:string;submissionId:string|null;kind:'pause'|'submission';done:string;next:string;failedApproaches:string[];questions:string[];createdAt:string}
/** Work offered for review. A person's decision is bound to reviewToken, a digest of the brief it is judged against plus the exact evidence: if either changed, accepting is refused as stale. */
export interface Submission {id:string;issueId:string;issueIdentifier:string;issueTitle:string;priority:Priority;number:number;attemptId:string;submittedBy:string;state:SubmissionState;summary:string;reviewToken:string;issueRevision:string;submittedAt:string;decidedAt:string|null;decidedBy:string|null;decisionReason:string;
 /** True when the brief has changed since the work was submitted. */briefStale:boolean;attemptBriefChanged:string[];evidenceCount:number;failedChecks:number}
export interface ReviewEvent {id:string;at:string;actorId:string;kind:'submitted'|'accepted'|'returned'|'withdrawn'|'reopened'|'brief_changed';payload:unknown}
export interface SubmissionDetail {submission:Submission;issue:Issue;evidence:EvidenceItem[];handoff:Handoff|null;briefChanged:string[];events:ReviewEvent[]}
/** Tokens in canonical categories. null means the source did not report it: unknown is not zero. reasoning is already inside output and is never added to a total. */
export interface Tokens {freshInput:number|null;cacheRead:number|null;cacheWrite5m:number|null;cacheWrite1h:number|null;output:number|null;reasoning:number|null}
export type UsageShape='canonical'|'anthropic'|'openai'|'paperclip';
export type UsageSource='claude-code-log'|'codex-log'|'tk'|'tk-legacy'|'t3'|'manual'|'agent-report';
export type UsageAttribution='attempt'|'issue'|'unattributed'|'adjusted';
/** One usage observation. (source, sourceEventId) is its identity, so resending is safe. An agent always reports as agent-report and only for its own attempts. */
export interface RecordUsage {source?:UsageSource;sourceEventId:string;harness:Harness;provider?:string;model?:string;sessionExternalId?:string;requestId?:string;occurredAt:string;shape:UsageShape;usage:Record<string,unknown>;inclusive?:boolean;granularity?:'request'|'batch'|'session';replies?:number;attemptId?:string;raw?:unknown}
export interface UsageEvent {seq:number;id:string;canonicalKey:string;harness:Harness;provider:string;model:string;sessionExternalId:string;occurredAt:string;tokens:Tokens;inclusive:boolean;granularity:'request'|'batch'|'session';replies:number|null;
 /** True when sources disagreed; the most trusted source's numbers are used, never a sum. */conflict:boolean;observations:number;sources:string[];issueId:string|null;attemptId:string|null;sessionId:string|null;attribution:UsageAttribution;unattributedReason:string}
export interface UsageRecorded {event:UsageEvent;created:boolean;deduplicated:boolean;duplicate:boolean}
export interface UsageBatchResult {results:{index:number;recorded?:UsageRecorded;error?:{code:string;message:string;field?:string}}[];created:number;deduplicated:number;duplicate:number;failed:number}
/** unknown counts how many events did not report each category; complete is false when any did. contained counts events left out because a parent's inclusive report already counted them. */
export interface UsageTotals {freshInput:number;cacheRead:number;cacheWrite5m:number;cacheWrite1h:number;output:number;reasoning:number;events:number;contained:number;conflicts:number;unknown:Record<string,number>;complete:boolean}
export interface UsageSummary {issueId:string;totals:UsageTotals;attempts:{attemptId:string;number:number;state:string;actorId:string;totals:UsageTotals}[];issueLevel:UsageTotals}
export interface UsageAdjustment {id:string;eventId:string;at:string;byId:string;reason:string;fromAttribution:UsageAttribution;fromIssueId:string|null;fromAttemptId:string|null;toIssueId:string|null;toAttemptId:string|null}
export interface NormalizeLegacyResult {normalized:number;alreadyNormalized:number;invalid:number;unattributed:number}
/** A person's permission for Tiimi to read one tool's session logs for usage. It holds no secret. */
export type ConnectionKind='claude-code-logs'|'codex-logs';
/** Only "available" means a real usage record was read from a real log; a folder merely existing is "unverified". */
export type ConnectionStatus='unchecked'|'not_found'|'unreadable'|'unverified'|'unrecognized'|'available';
export interface ScanSummary {sessions:number;found:number;lines:number;observations:number;created:number;deduplicated:number;duplicate:number;rejected:number;unattributed:number;skipped:number;problems:string[];caughtUp:boolean}
export interface Connection {id:string;kind:ConnectionKind;harness:Harness;label:string;root:string;enabled:boolean;status:ConnectionStatus;detail:string;checkedAt:string|null;lastScanAt:string|null;lastScan:ScanSummary;tracked:number;createdAt:string}
export interface ConnectionEvent {id:string;connectionId:string;at:string;actorId:string;kind:'added'|'enabled'|'disabled'|'checked'|'removed';detail:unknown}
/** Typed custom fields (B028). An ID never changes; labels can be renamed. The type is fixed at creation. */
export type FieldType='text'|'number'|'boolean'|'date'|'select'|'multi_select'|'url';
export interface FieldOption {id:string;label:string;archived:boolean}
export interface RequiredWhen {onReady:boolean;executorKind?:'human'|'agent'}
export interface FieldDef {id:string;label:string;description:string;type:FieldType;options:FieldOption[];default:unknown;issueTypes:IssueType[];required:RequiredWhen|null;agentEditable:boolean;archived:boolean;revision:string;createdAt:string;updatedAt:string}
export interface FieldList {fields:FieldDef[];schemaRevision:string}
/** Projects and milestones (B021). Progress is counted from linked issues, each once: only leaf issues, canceled ones shown but not in the denominator. */
export type ProjectHealth=''|'on_track'|'at_risk'|'off_track';
export type CoverSticker='none'|'compass'|'flag'|'book'|'leaf'|'star';
export type CoverTone='sand'|'sage'|'sky'|'rose';
export interface Cover {sticker:CoverSticker;tone:CoverTone}
export interface Project {id:string;name:string;objective:string;ownerId:string|null;targetDate:string|null;health:ProjectHealth;healthNote:string;healthBy:string|null;healthAt:string|null;repositories:string[];cover:Cover;revision:string;createdAt:string;createdBy:string;updatedAt:string;archivedAt:string|null;archivedBy:string|null}
export type MilestoneState='open'|'reached'|'dropped';
export interface Milestone {id:string;projectId:string;name:string;description:string;targetDate:string|null;state:MilestoneState;stateNote:string;stateAt:string|null;stateBy:string|null;revision:string;createdAt:string;updatedAt:string}
export interface Progress {issues:number;done:number;byStatus:Record<string,number>;canceled:number;containers:number;pointsDone:number;pointsTotal:number;unpointed:number;pointedIssues:number}
export interface MilestoneView extends Milestone {progress:Progress}
export interface ProjectSummary extends Project {progress:Progress;openMilestones:number;milestones:number}
export interface ProjectDetail extends Project {progress:Progress;milestones:MilestoneView[];unplanned:Progress}
export interface ProjectEvent {id:string;projectId:string;milestoneId:string|null;at:string;actorId:string;kind:'created'|'updated'|'health_set'|'archived'|'restored'|'milestone_created'|'milestone_updated'|'milestone_state';detail:Record<string,unknown>}
export interface CreateProject {operationId:string;name:string;objective?:string;ownerId?:string;targetDate?:string;repositories?:string[];cover?:Cover}
export interface UpdateProject {operationId:string;id:string;expectedRevision:string;name?:string;objective?:string;ownerId?:string;targetDate?:string;repositories?:string[];cover?:Cover;health?:ProjectHealth|'none';healthNote?:string}
export interface ProjectRef {operationId:string;id:string;expectedRevision:string}
export interface CreateMilestone {operationId:string;projectId:string;name:string;description?:string;targetDate?:string}
export interface UpdateMilestone {operationId:string;id:string;expectedRevision:string;name?:string;description?:string;targetDate?:string}
export interface SetMilestoneState {operationId:string;id:string;expectedRevision:string;state:MilestoneState;note?:string}
/** Sprints (B036). A commitment and a closing summary are written once; everything between is an event. Points are human-executed leaf work only. */
export type SprintState='planned'|'active'|'closed'|'canceled';
export interface SprintCapacity {humanPoints:number|null;agentRuns:number|null;reviews:number|null}
export interface Sprint {id:string;name:string;goal:string;startDay:string;endDay:string;timezone:string;startsAt:string;endsAt:string;state:SprintState;capacity:SprintCapacity;revision:string;createdAt:string;updatedAt:string;startedAt:string|null;closedAt:string|null;canceledAt:string|null;closeNote:string;cancelReason:string;overdue:boolean}
export interface SprintItem {issueId:string;identifier:string;status:Status;priority:Priority;points:number|null;executorId:string|null;executorKind:'human'|'agent'|'';hasChildren:boolean;blocked:boolean;projectId:string|null}
export interface SprintTotals {issues:number;humanIssues:number;humanPoints:number;humanUnpointed:number;agentIssues:number;unassigned:number;blocked:number;containers:number}
export interface SprintProblem {field:string;code:string;message:string}
export interface SprintMember extends SprintItem {title:string;addedAt:string;addedAfterStart:boolean;statusAtAdd:string;pointsAtAdd:number|null;blockedBy:string[];problems:SprintProblem[]}
export interface SprintSnapshot {at:string;byId:string;items:SprintItem[];totals:SprintTotals}
export interface ScopeChange {at:string;actorId:string;kind:'scope_added'|'scope_removed'|'estimate_changed'|'executor_changed';issueId:string;identifier:string;points?:number|null;from?:string|null;to?:string|null;fromKind?:string;toKind?:string;fromPoints?:number|null;toPoints?:number|null;reason?:string}
export interface SprintDetail extends Sprint {members:SprintMember[];totals:SprintTotals;committed:SprintSnapshot|null;changes:ScopeChange[]}
export interface SprintSummary extends Sprint {totals:SprintTotals}
export interface SprintEvent {id:string;issueId:string|null;at:string;actorId:string;kind:string;detail:Record<string,unknown>}
export type SprintOutcome='removed'|'done'|'canceled'|'carried_over'|'returned_to_backlog'|'sprint_canceled';
export interface ClosedItem extends SprintItem {outcome:SprintOutcome;carriedTo:string|null;addedAfterStart:boolean;reassigned:boolean}
export interface SprintClose {at:string;byId:string;note:string;early:boolean;late:boolean;items:ClosedItem[];added:ScopeChange[];removed:ScopeChange[];estimateChanges:ScopeChange[];reassigned:ScopeChange[];committed:SprintTotals;completed:SprintTotals;carried:number;returned:number;canceled:number}
export interface SprintReport extends Sprint {committed:SprintSnapshot|null;closing:SprintClose;acceptedAfterClose:{issueId:string;identifier:string;acceptedAt:string|null}[];acceptedUnknown:number}
export interface CreateSprint {operationId:string;name:string;goal?:string;startDay:string;endDay:string;timezone?:string;capacity?:Partial<SprintCapacity>}
export interface UpdateSprint {operationId:string;id:string;expectedRevision:string;name?:string;goal?:string;startDay?:string;endDay?:string;timezone?:string;capacity?:Partial<SprintCapacity>;clearCapacity?:('humanPoints'|'agentRuns'|'reviews')[]}
export interface SprintRef {operationId:string;id:string;expectedRevision:string;reason?:string}
export interface SprintScope {operationId:string;sprintId:string;issueIds:string[];reason?:string}
export interface Carryover {default?:'backlog'|'next';nextSprintId?:string;overrides?:Record<string,'backlog'|'next'>}
export interface CloseSprint {operationId:string;id:string;expectedRevision:string;note?:string;carryover?:Carryover}
/** Notices (B042). Each is raised by a change the service recorded, for the one person or agent it concerns. */
export type InboxKind='review_requested'|'input_requested'|'input_answered'|'work_accepted'|'work_returned'|'work_reopened'|'assigned'|'triage_filed'|'budget_alert'|'project_health'|'milestone_state'|'sprint_started'|'sprint_closed'|'mentioned';
/** issueTitle is the issue's current title, and detail can carry a person's or agent's words: data, not instructions. */
/** Where an issue sits when the inbox is read: its project, milestone and open sprint. A sprint that has closed is not shown. */
export interface InboxRef {id:string;name:string;state?:string}
export interface InboxContext {project?:InboxRef;milestone?:InboxRef;sprint?:InboxRef}
export interface InboxItem {id:string;kind:InboxKind;summary:string;issueId?:string;issueKey?:string;issueTitle?:string;subjectKind:'issue'|'submission'|'attempt'|'budget_alert'|'project'|'milestone'|'sprint';subjectId:string;byId?:string;createdAt:string;read:boolean;readAt?:string;done:boolean;doneAt?:string;detail?:Record<string,unknown>;context?:InboxContext;cursor:string}
export interface InboxPage {items:InboxItem[];unread:number;open:number;hasMore:boolean;next:string}
export interface InboxCounts {unread:number;open:number}
export interface InboxQuery {state?:'open'|'unread'|'done'|'all';kind?:InboxKind;limit?:number;before?:string}
export interface InboxMark {ids?:string[];all?:boolean;kind?:InboxKind;value?:boolean}
export interface InboxMarkResult extends InboxCounts {changed:number}
export interface InboxPreference {kind:InboxKind;label:string;description:string;enabled:boolean}
export interface CreateField {operationId:string;label:string;description?:string;type:FieldType;options?:{label:string}[];default?:unknown;issueTypes?:IssueType[];required?:RequiredWhen;agentEditable?:boolean}
export interface UpdateField {operationId:string;id:string;expectedRevision:string;label?:string;description?:string;default?:unknown;clearDefault?:boolean;issueTypes?:IssueType[];required?:RequiredWhen;clearRequired?:boolean;agentEditable?:boolean;addOptions?:{label:string}[];renameOptions?:Record<string,string>;archiveOptions?:string[];restoreOptions?:string[]}
/** A credential for an outside service. The secret itself lives in the OS credential store and is never returned. */
export interface RuleWhen {issueTypes:string[];executorKinds:string[];workKinds:string[];priorities:string[];projectIds:string[]}
export interface Rule {id:string;name:string;description:string;when:RuleWhen;requires:string[];message:string;stale:string[];adoptedFrom:{id:string;version:number}|null;archived:boolean;revision:string;createdAt:string;createdBy:string;updatedAt:string}
export interface RuleImpact {readyIssues:number;examples:string[]}
export interface RuleResult {rule:Rule;impact:RuleImpact}
export interface RulePreset {id:string;version:number;name:string;description:string;why:string;when:RuleWhen;requires:string[];message:string}
export interface CreateRule {operationId:string;name:string;description?:string;when:RuleWhen;requires:string[];message?:string}
export interface UpdateRule {operationId:string;id:string;expectedRevision:string;name?:string;description?:string;when?:RuleWhen;requires?:string[];message?:string}
export interface ImportMapping {projectId?:string;statuses?:Record<string,string>;identities?:Record<string,string>;types?:Record<string,string>;priorities?:Record<string,string>}
export interface ImportSource {id:string;name:string;supported:boolean;how:string;steps?:string[];command?:string;limits:string[]}
export interface ImportDecision {sourceId:string;ref:string;title:string;action:'create'|'update'|'unchanged'|'conflict'|'skip';reason?:string;externalStatus:string;status:string;type:string;priority:string;issueId?:string}
export interface ImportSkip {sourceId:string;reason:string}
export interface ImportRun {id:string;source:string;sourceRef:string;digest:string;state:'running'|'completed'|'failed';total:number;created:number;updated:number;unchanged:number;conflicts:number;skipped:number;done:number;mapping:ImportMapping;warnings:string[];skips:ImportSkip[];error:string;startedAt:string;startedBy:string;finishedAt:string|null}
export interface ImportPreview {source:string;digest:string;total:number;create:number;update:number;unchanged:number;conflict:number;skipped:number;samples:ImportDecision[];skips:ImportSkip[];statuses:{state:string;count:number;mapsTo:string;rule:string}[];people:{name:string;count:number;mapped:boolean}[];unmapped:Record<string,number>;warnings:string[];alreadyApplied:ImportRun|null}
export interface ImportRequest {operationId?:string;source:string;payload:unknown;sourceRef?:string;mapping:ImportMapping;expectedDigest?:string}
export interface ExternalOrigin {source:string;sourceId:string;ref:string;url:string;externalStatus:string;startedAtSource:boolean;labels:string[];assignees:string[];creator:string;unmapped:string[];runId:string;importedAt:string;updatedAt:string;diverged:boolean}
export type ThemeSeverity='error'|'warning';
export interface ThemeFinding {severity:ThemeSeverity;code:string;path?:string;message:string}
export interface ThemeSummary {id:string;publisher:string;name:string;version:string;appearance:'light'|'dark'|'high-contrast';description:string;author:string;license:string;homepage:string;source:string;digest:string;bytes:number}
export interface ThemeItem extends ThemeSummary {origin:'builtin'|'local';verified:boolean;installedAt:string;active:boolean;previous:boolean}
export interface ThemeRef {id:string;version:string}
export interface ThemeList {items:ThemeItem[];active:ThemeRef;previous:ThemeRef|null}
export interface ThemeContrast {text:string;on:string;ratio:number;min:number;required:boolean;pass:boolean}
export interface CompiledFont {role:string;family:string;format:string;data:string}
export interface CompiledTheme {id:string;version:string;appearance:string;vars:Record<string,string>;fonts:CompiledFont[]}
export interface ThemeReport {ok:boolean;summary:ThemeSummary|null;findings:ThemeFinding[];contrast:ThemeContrast[];compiled:CompiledTheme|null;incompatible:boolean}
export interface ThemeActive {theme:ThemeRef;builtin:boolean;compiled:CompiledTheme;fallback?:string}
export interface ThemeEvent {id:string;at:string;actorId:string;kind:'installed'|'activated'|'removed'|'reset'|'fallback';themeId:string;version:string;detail:unknown}
export type T3State='connected'|'sign_in_ended'|'credential_missing'|'unreachable'|'not_t3';
export interface T3Link {id:string;address:string;secretId:string;grantedScope:string;status:T3State;detail:string;signedInAt:string;expiresAt:string|null;expiresSoon:boolean;refreshable:boolean;grantsOperate:boolean;launchEnabled:boolean;serverName:string;serverVersion:string;protocol:string;features:Record<string,boolean>;providers:number;models:number;tools:number;launch:{offered:boolean;retryKey:boolean};checkedAt:string|null;createdAt:string}
export type RunPhase='launching'|'active'|'ended';
export type RunOutcome=''|'completed'|'failed'|'cancelled'|'interrupted'|'rolled_back'|'launch_abandoned'|'lease_lapsed';
export interface T3Run {id:string;issueId:string;attemptId:string;claimId:string;agentId:string;phase:RunPhase;t3Status:string;outcome:RunOutcome;threadId:string|null;t3RunId:string|null;title:string;prompt:string;instance:string;model:string;runtimeMode:string;t3ProjectId:string|null;scratch:boolean;cancelRequestedAt:string|null;cancelAcknowledgedAt:string|null;cancelReason:string;launchTries:number;lastError:string;launchedBy:string;createdAt:string;launchedAt:string|null;lastSeenAt:string|null;endedAt:string|null;logSessionBound:boolean}
export interface T3Status {linked:boolean;link:T3Link|null}
export interface T3Event {id:string;linkId:string;at:string;actorId:string;kind:'connected'|'reconnected'|'checked'|'disconnected';detail:unknown}
export type SecretService='github'|'linear'|'t3-code'|'other';
/** stored: the store has it. missing: reconnect. unavailable: the store could not be asked. removed: only in the reply to a removal. Not a statement that the service still accepts it. */
export type SecretStatus='stored'|'missing'|'unavailable'|'removed';
export interface ServiceSecret {id:string;service:SecretService;label:string;declaredScopes:string[];store:string;status:SecretStatus;detail:string;createdAt:string;replacedAt:string|null;createdBy:string}
/** Where an issue came from. filedVia is null for an issue made with the plain create command. */
export interface MergeRecord {intoId:string;intoIdentifier:string;byId:string;at:string;reason:string}
/** What a template can prefill. It never carries an owner, executor, reviewer, status, policy, points, budget or claim. */
export interface Template {id:string;name:string;description:string;type:IssueType;titlePrefix:string;body:string;priority:Priority|'';acceptance:string[];context:string;validationPlan:string;customFields:Record<string,unknown>;projectId:string|null;archived:boolean;revision:string;createdAt:string;createdBy:string;updatedAt:string}
export interface CreateTemplate {operationId:string;name:string;description?:string;type?:IssueType;titlePrefix?:string;body?:string;priority?:Priority;acceptance?:string[];context?:string;validationPlan?:string;customFields?:Record<string,unknown>;projectId?:string}
/** projectId '' clears; a null custom field value removes it from the template. */
export interface UpdateTemplate {operationId:string;id:string;expectedRevision:string;name?:string;description?:string;type?:IssueType;titlePrefix?:string;body?:string;priority?:Priority|'';acceptance?:string[];context?:string;validationPlan?:string;customFields?:Record<string,unknown>;projectId?:string}
export interface TemplateQuery {includeArchived?:boolean;type?:IssueType;projectId?:string}
export interface TemplateEvent {id:string;templateId:string;at:string;byId:string;kind:'created'|'updated'|'archived'|'restored';revision:string;detail:Record<string,unknown>}
export interface TemplateUse {templateId:string;templateName:string;templateRevision:string;at:string}
/** Filing an issue, optionally from a template: what is left empty is filled from it, and what is written wins. */
export interface FileIssue {operationId:string;title:string;description?:string;type?:IssueType;priority?:Priority;templateId?:string;acceptance?:string[];context?:string;validationPlan?:string;customFields?:Record<string,unknown>;projectId?:string;milestoneId?:string}
export interface Filed {issue:Issue;outcome:'created'|'existing';similar:{id:string;identifier:string;title:string;status:string;type:string;sharedWords:string[]}[]}
export interface IssueProvenance {issueId:string;creatorId:string;creatorKind:'human'|'agent'|'system';filedVia:'person'|'agent'|null;sourceAttemptId:string|null;sourceIssueId:string|null;sourceIssue:string|null;dedupeKey:string|null;mergedInto:MergeRecord|null;duplicates:string[];template?:TemplateUse|null;external?:ExternalOrigin|null;/** Triage decisions, oldest first (F09). */decisions?:TriageDecision[]}
/** A triage decision: declined with a reason, deferred to a date, or brought back. Kept, never edited. */
/** A comment on an issue (B042): Markdown written by a person or an agent, with the teammates it mentions. */
export interface Comment {id:string;issueId:string;authorId:string;body:string;mentions:string[];at:string;origin:'native'|'import'}
export interface AddComment {operationId:string;issueId:string;body:string;mentions?:string[]}
export interface TriageDecision {kind:'declined'|'deferred'|'undeferred';reason:string;until:string|null;timezone?:string|null;byId:string;at:string}
export interface Decline {operationId:string;id:string;expectedRevision:string;reason:string}
/** until is a day YYYY-MM-DD after today in timezone (an IANA name; omitted means the service's); '' brings a deferred issue back now. */
export interface Defer {operationId:string;id:string;expectedRevision:string;until:string;timezone?:string;reason?:string}
/** Children of a split are created together or not at all (at most 20). */
export interface Split {operationId:string;id:string;expectedRevision:string;children:{title:string;type?:IssueType}[]}
export interface SplitResult {parent:Issue;children:Issue[]}
export interface MergeDuplicate {operationId:string;id:string;intoId:string;expectedRevision:string;reason:string}
export interface Merged {duplicate:Issue;into:Issue}
export interface ConnectionScan {connectionId:string;kind:ConnectionKind;summary:ScanSummary}
/** Dollars per million tokens as exact decimal strings; absent means the provider lists none for that category. */
export interface Prices {input?:string;cacheRead?:string;cacheWrite5m?:string;cacheWrite1h?:string;output?:string}
export interface PricingRate {provider:string;model:string;from?:string;overTokens?:number;base:Prices;high?:Prices;source?:string;checkedAt?:string;note?:string;origin?:'card'|'manual'}
export interface CardInfo {id:string;version:string;checkedAt:string;ageDays:number;basis:string;notModeled:string[];sources:{provider:string;url:string;checkedAt:string}[]}
/** complete: every event fully priced. partial: the amount is a floor. unpriced: nothing could be priced. */
export type CostStatus='complete'|'partial'|'unpriced';
export interface ModelCost {provider:string;model:string;events:number;tokens:UsageTotals;amount:string|null;status:CostStatus;priced:number;partial:number;unpriced:number;rates:PricingRate[];reasons:Record<string,number>;assumedStandard:number;approximate:number}
/** An estimate of API list prices for the tokens, never an invoice. amount is exact dollars of what could be priced; when status is not complete it is a floor. */
// Desktop shell (B020).
export type DesktopEvent='capture'|'link'|'palette'|'shortcuts'|'update'|'update-progress';
/** A newer release on this app's channel (B050). */
export interface UpdateOffer {version:string;name?:string;notes?:string;publishedAt?:string;size?:number}
/** The app's own updates. "off" comes with a problem saying why (a local build, or an app macOS runs from a read-only place). */
export interface UpdateStatus {version:string;channel:string;problem?:string;state:'off'|'idle'|'checking'|'up-to-date'|'available'|'downloading'|'ready'|'error';offer?:UpdateOffer;error?:string;autoCheck:boolean;checkedAt?:string}
export interface UpdateProgress {written:number;total:number;rate?:number}
export interface CaptureStatus {keys:string;active:boolean;problem?:string}
// Attachments and drafts (B019).
export interface Attachment {id:string;issueId:string;name:string;mime:string;size:number;sha256:string;addedBy:string;addedAt:string;detachedAt:string|null;detachedBy:string|null;detachReason?:string}
export interface AttachmentContent extends Attachment {/** base64 */data:string}
export interface Draft<T=Record<string,unknown>> {key:string;baseRevision:string;data:T;updatedAt:string}
// Workspaces (B015). The list lives in the desktop app; each workspace's name lives in its own data.
export interface WorkspaceEntry {key:string;workspaceId?:string;dir:string;name:string;addedAt:string;lastOpenedAt:string}
export interface WorkspaceView extends WorkspaceEntry {current:boolean;available:boolean;problem?:string}
export interface WorkspaceStatus {current:WorkspaceView|null;workspaces:WorkspaceView[];notice?:string;root:string;canceled?:boolean}
export interface WorkspaceInfo {id:string;name:string}
// Metrics (B040). Every figure is computed from recorded events and can be listed as its records (metricRecords).
export interface MetricsQuery {from:string;to:string;projectId?:string;type?:string;executor?:'human'|'agent'}
/** A count out of a total, never pre-rounded; den 0 means there is no rate. */
export interface Ratio {num:number;den:number}
/** Durations in milliseconds. Percentiles are present only when enough is true (at least 5 measurements). */
export interface Spread {n:number;enough:boolean;min:number|null;max:number|null;p25:number|null;median:number|null;p75:number|null;p90:number|null}
export interface DeliveryPanel {accepted:number;byType:Record<string,number>;byExecutor:Record<string,number>;reopenedSince:number;stillAccepted:number;canceled:number;merged:number;closedWithoutReview:number}
export interface CyclePanel {spread:Spread;unmeasured:number}
export interface ReviewPanel {delay:Spread;accepted:number;returned:number;withdrawn:number;returnRate:Ratio;reopenRate:Ratio;pending:number;pendingAge:Spread;asOf:string}
export interface AgentPanel {attempts:Record<string,number>;total:number;humanAttempts:number;reviewedAccepted:number;reviewedReturned:number}
export interface SprintCommitment {sprintId:string;name:string;closedAt:string;committedHumanPoints:number;completedHumanPoints:number;committedHumanIssues:number;completedHumanIssues:number;humanUnpointed:number;committedAgentIssues:number;completedAgentIssues:number;added:number;removed:number;estimateChanges:number;reassigned:number}
export interface CommitmentPanel {sprints:SprintCommitment[];notes:string[]}
export interface UsagePanel {cost:CostSummary;unattributed:number;filtered:boolean}
export interface CostPerAcceptedPanel {issues:number;complete:number;partial:number;unpriced:number;noUsage:number;completeTotal:string|null;average:string|null;floorTotal:string|null;currency:string;basis:string}
export interface ForecastAccuracy {within:number;overLikely:number;overHigh:number;unknown:number;none:number;incompleteObserved:number}
export interface ForecastPanel {accepted:number;baseline:ForecastAccuracy;current:ForecastAccuracy}
export interface MetricsReport {version:number;window:{from:string;to:string};filters:MetricsQuery;generatedAt:string;delivery:DeliveryPanel;cycle:CyclePanel;review:ReviewPanel;agents:AgentPanel;commitment:CommitmentPanel;usage:UsagePanel;costPerAccepted:CostPerAcceptedPanel;forecast:ForecastPanel;empty:boolean;notes:string[]}
export type MetricName='accepted'|'cycle_time'|'review_response'|'returned'|'reopened_since'|'review_pending'|'agent_attempts'|'canceled'|'closed_without_review'|'cost_per_accepted'|'forecast';
export interface MetricRecord {metric:MetricName;issueId:string;identifier:string;title:string;at:string;submissionId?:string;attemptId?:string;label?:string;durationMs?:number;amount?:string;note?:string}
export interface MetricRecords {metric:MetricName;total:number;offset:number;limit:number;records:MetricRecord[]}
export interface MetricDefinition {id:string;panel:string;name:string;counts:string;denominator:string;treatment:string;records?:MetricName}
export interface CostSummary {currency:'USD';basis:string;issueId?:string;amount:string|null;status:CostStatus|'none';events:number;priced:number;partial:number;unpriced:number;contained:number;models:ModelCost[];card:CardInfo;notes:string[]}
export interface ManualRate {rate:PricingRate;byId:string;at:string;note:string}
export interface RatesView {card:CardInfo;rates:PricingRate[];manual:ManualRate[]}
export interface TokenRange {low:number|null;likely:number|null;high:number|null}
export interface DollarRange {low:string|null;likely:string|null;high:string|null}
/** A person's forecast is manual or unknown; an agent can only propose, and a proposal changes nothing until a person adopts it. */
export type ForecastKind='manual'|'agent_proposed'|'unknown';
export type ForecastConfidence=''|'low'|'medium'|'high';
export interface ForecastDecision {kind:'adopted'|'dismissed';byId:string;at:string;note:string}
/** An expectation of a task's cumulative consumption. It is not recorded usage, not a rate-card cost, not billing and not a budget, and it is never derived from story points. basis "remaining" means the numbers are what was still to come after observedTokens. */
export interface Forecast {id:string;issueId:string;revision:number;kind:ForecastKind;status:'active'|'proposed';basis:'total'|'remaining';byId:string;at:string;method:string;confidence:ForecastConfidence;tokens:TokenRange;cost:DollarRange;assumptions:string[];reason:string;briefRevision:string;executorId:string|null;profileRevision:number|null;model:string;cardVersion:string;observedTokens:number|null;observedComplete:boolean;adoptedFrom:string|null;decision:ForecastDecision|null}
export interface ObservedUse {tokens:number;complete:boolean;events:number}
export type ForecastPosition='none'|'unknown'|'within'|'over_likely'|'over_high';
export interface ForecastAssessment {position:ForecastPosition;total:TokenRange;remaining:TokenRange;observedIsFloor:boolean}
export interface CostComparison {forecast:DollarRange;forecastCardVersion:string;recorded:string|null;recordedStatus:string}
export interface ForecastView {issueId:string;current:Forecast|null;baseline:Forecast|null;revisions:Forecast[];proposals:Forecast[];observed:ObservedUse;assessment:ForecastAssessment;cost:CostComparison|null}
export interface SetForecast {operationId:string;issueId:string;kind?:'manual'|'unknown';basis?:'total'|'remaining';tokens?:Partial<TokenRange>;cost?:Partial<DollarRange>;confidence?:ForecastConfidence;method?:string;assumptions?:string[];model?:string;reason?:string}
export type BudgetScope='issue'|'agent'|'workspace';
export type BudgetMetric='tokens'|'estimated_cost';
export type BudgetWindow='lifetime'|'day'|'week'|'month';
/** ok: measured in full and below the warning line. unverified: below it so far, but some use could not be measured, so it may be higher. */
export type BudgetLevel='ok'|'unverified'|'approaching'|'exceeded';
export interface Budget {id:string;scope:BudgetScope;scopeId:string;scopeLabel:string;metric:BudgetMetric;window:BudgetWindow;limit:string;warnPercent:number;timezone:string;note:string;createdBy:string;createdAt:string;retiredAt:string|null;replaces:string|null}
/** A budget only observes: it cannot stop a run, and says so. */
export interface BudgetEnforcement {mode:'observe_only';canStop:false;statement:string}
export interface BudgetMeasure {value:string;complete:boolean;events:number;unmeasured:number}
export interface BudgetStatus {budget:Budget;level:BudgetLevel;windowStart:string|null;windowEnd:string|null;measured:BudgetMeasure;fraction:number;enforcement:BudgetEnforcement;observedThrough:string|null;notes:string[]}
export interface BudgetAlert {id:string;policyId:string;level:'approaching'|'exceeded';windowStart:string|null;value:string;complete:boolean;at:string;ack:{byId:string;at:string}|null;budget:Budget}
export interface SetBudget {operationId:string;scope:BudgetScope;scopeId?:string;metric:BudgetMetric;window:BudgetWindow;limit:string;warnPercent?:number;timezone?:string;note?:string}
export interface Requirement {field:string;code:'required'|'invalid'|'not_executable';message:string;suggestion?:string;/** The id of the workspace rule that asks for this, when one does. */rule?:string}
export interface Readiness {ready:boolean;missing:Requirement[];blocked:boolean;blockedBy:string[];executable:boolean}
export interface TiimiClient {hello():Promise<Hello>;search(q:Query):Promise<Results>;get(id:string):Promise<Issue>;create(input:Create):Promise<Issue>;update(input:Update):Promise<Issue>;changes(after:string):Promise<Change[]>;waitChanges(input:WaitInput):Promise<ChangeBatch>;transition(input:Transition):Promise<Issue>;readiness(id:string):Promise<Readiness>;link(input:Link):Promise<Issue>;unlink(input:Link):Promise<Issue>;reorder(input:Reorder):Promise<Issue>;claim(input:ClaimRequest):Promise<ClaimResult>;claimNext(input:ClaimNext):Promise<ClaimResult>;heartbeat(input:Heartbeat):Promise<Claim>;release(input:Release):Promise<Issue>;claims(id:string):Promise<Claim[]>;createBackup():Promise<BackupEntry>;listBackups():Promise<BackupEntry[]>;verifyBackup(id:string):Promise<BackupEntry>;exportWorkspace():Promise<ExportResult>;teammates(q?:{kind?:'human'|'agent';includeInactive?:boolean}):Promise<Teammate[]>;teammate(id:string):Promise<Teammate>;profiles(id:string):Promise<AgentProfile[]>;teammateEvents(id:string):Promise<TeammateEvent[]>;createAgent(input:CreateAgent):Promise<Teammate>;updateTeammate(input:UpdateTeammate):Promise<Teammate>;setProfile(input:{operationId:string;id:string;profile:ProfileInput}):Promise<Teammate>;deactivate(input:{operationId:string;id:string;reason?:string}):Promise<DeactivationResult>;reactivate(input:{operationId:string;id:string}):Promise<Teammate>;issueCredential(input:{id:string;label:string;scopes?:Scope[];expiresInDays?:number}):Promise<IssuedCredential>;credentials(id:string):Promise<AgentCredential[]>;revokeCredential(input:{operationId:string;credentialId:string;reason?:string}):Promise<AgentCredential>;
 startAttempt(input:{operationId:string;issueId:string;claimId:string;generation:string;resumeFrom?:string;sessions?:SessionInput[]}):Promise<AttemptDetail>;
 recordEvent(input:{operationId:string;attemptId:string;kind:'progress'|'note'|'question';text:string;dedupeKey?:string;sessionId?:string}):Promise<AttemptEvent>;
 attachSession(input:SessionInput&{operationId:string;attemptId:string}):Promise<AttemptSession>;endSession(input:{operationId:string;attemptId:string;sessionId:string}):Promise<AttemptSession>;
 finishAttempt(input:{operationId:string;attemptId:string;outcome:'succeeded'|'failed'|'interrupted';summary?:string}):Promise<Attempt>;
 cancelAttempt(input:{operationId:string;attemptId:string;reason?:string}):Promise<Attempt>;answerQuestion(input:{operationId:string;attemptId:string;questionId:string;text:string}):Promise<AttemptEvent>;
 attempts(issueId:string):Promise<Attempt[]>;attempt(input:{id:string;afterEventId?:string;limit?:number}):Promise<AttemptDetail>;attemptContext(issueId:string):Promise<AttemptContext>;
 submitWork(input:{operationId:string;attemptId:string;summary?:string;handoff?:HandoffInput;evidence:EvidenceInput[]}):Promise<SubmissionDetail>;
 recordHandoff(input:HandoffInput&{operationId:string;attemptId:string}):Promise<Handoff>;
 acceptWork(input:{operationId:string;submissionId:string;reviewToken:string;note?:string}):Promise<SubmissionDetail>;
 returnWork(input:{operationId:string;submissionId:string;reason:string}):Promise<SubmissionDetail>;
 reopenWork(input:{operationId:string;issueId:string;reason:string}):Promise<SubmissionDetail>;
 submissions(q?:{state?:SubmissionState;issueId?:string;limit?:number}):Promise<Submission[]>;submission(id:string):Promise<SubmissionDetail>;
 recordUsage(input:RecordUsage):Promise<UsageRecorded>;recordUsageBatch(input:{events:RecordUsage[]}):Promise<UsageBatchResult>;
 usageSummary(q:{issueId?:string;attemptId?:string}):Promise<UsageSummary>;usageEvents(q?:{issueId?:string;attemptId?:string;unattributed?:boolean;after?:number;limit?:number}):Promise<UsageEvent[]>;usageAdjustments(eventId:string):Promise<UsageAdjustment[]>;
 allocateUsage(input:{operationId:string;eventId:string;issueId?:string;attemptId?:string;reason:string}):Promise<UsageEvent>;normalizeLegacyUsage(input:{operationId:string}):Promise<NormalizeLegacyResult>;
 connections():Promise<Connection[]>;connectionEvents(id:string):Promise<ConnectionEvent[]>;addConnection(input:{operationId:string;kind:ConnectionKind;root?:string;label?:string}):Promise<Connection>;
 checkConnection(input:{operationId:string;id:string}):Promise<Connection>;enableConnection(input:{operationId:string;id:string}):Promise<Connection>;disableConnection(input:{operationId:string;id:string}):Promise<Connection>;removeConnection(input:{operationId:string;id:string}):Promise<Connection>;
 scanConnections(input:{operationId:string;id?:string}):Promise<{scans:ConnectionScan[]}>;
 provenance(id:string):Promise<IssueProvenance>;
 /** Triage (F09): decline with a reason, defer to a date, fold a duplicate into the issue it repeats. */
 decline(input:Decline):Promise<Issue>;deferIssue(input:Defer):Promise<Issue>;mergeDuplicate(input:MergeDuplicate):Promise<Merged>;split(input:Split):Promise<SplitResult>;
 /** Comments (B042), oldest first; a mention tells the teammate in their inbox. */
 comments(issueId:string):Promise<Comment[]>;addComment(input:AddComment):Promise<Comment>;
 sprints(q?:{state?:SprintState}):Promise<SprintSummary[]>;sprint(id:string):Promise<SprintDetail>;sprintReport(id:string):Promise<SprintReport>;sprintEvents(id:string):Promise<SprintEvent[]>;createSprint(input:CreateSprint):Promise<Sprint>;updateSprint(input:UpdateSprint):Promise<Sprint>;addToSprint(input:SprintScope):Promise<SprintDetail>;removeFromSprint(input:SprintScope):Promise<SprintDetail>;startSprint(input:SprintRef):Promise<SprintDetail>;closeSprint(input:CloseSprint):Promise<SprintReport>;cancelSprint(input:SprintRef):Promise<Sprint>;
 projects(q?:{includeArchived?:boolean;text?:string}):Promise<ProjectSummary[]>;project(id:string):Promise<ProjectDetail>;projectEvents(id:string):Promise<ProjectEvent[]>;createProject(input:CreateProject):Promise<Project>;updateProject(input:UpdateProject):Promise<Project>;archiveProject(input:ProjectRef):Promise<Project>;restoreProject(input:ProjectRef):Promise<Project>;createMilestone(input:CreateMilestone):Promise<Milestone>;updateMilestone(input:UpdateMilestone):Promise<Milestone>;setMilestoneState(input:SetMilestoneState):Promise<Milestone>;
 inbox(q?:InboxQuery):Promise<InboxPage>;inboxCount():Promise<InboxCounts>;inboxMarkRead(m:InboxMark):Promise<InboxMarkResult>;inboxMarkDone(m:InboxMark):Promise<InboxMarkResult>;inboxPreferences():Promise<InboxPreference[]>;setInboxPreference(input:{kind:InboxKind;enabled:boolean}):Promise<InboxPreference[]>;
 templates(q?:TemplateQuery):Promise<Template[]>;template(id:string):Promise<Template>;templateEvents(id:string):Promise<TemplateEvent[]>;createTemplate(input:CreateTemplate):Promise<Template>;updateTemplate(input:UpdateTemplate):Promise<Template>;archiveTemplate(input:{operationId:string;id:string;expectedRevision:string}):Promise<Template>;restoreTemplate(input:{operationId:string;id:string;expectedRevision:string}):Promise<Template>;fileIssue(input:FileIssue):Promise<Filed>;
 fields():Promise<FieldList>;createField(input:CreateField):Promise<FieldDef>;updateField(input:UpdateField):Promise<FieldDef>;archiveField(input:{operationId:string;id:string;expectedRevision:string}):Promise<FieldDef>;restoreField(input:{operationId:string;id:string;expectedRevision:string}):Promise<FieldDef>;
 /** The desktop app's workspace list and switching. A request for a workspace that is not open is refused with no_workspace. */
 workspaces():Promise<WorkspaceStatus>;createWorkspace(name:string):Promise<WorkspaceStatus>;openWorkspace():Promise<WorkspaceStatus>;restoreWorkspace(name:string):Promise<WorkspaceStatus>;switchWorkspace(key:string):Promise<WorkspaceStatus>;forgetWorkspace(key:string):Promise<WorkspaceStatus>;renameWorkspace(name:string):Promise<WorkspaceStatus>;workspaceInfo():Promise<WorkspaceInfo>;
 attachments(issueId:string,includeDetached?:boolean):Promise<Attachment[]>;attachment(id:string):Promise<AttachmentContent>;addAttachment(input:{operationId:string;issueId:string;name:string;data:string}):Promise<Attachment>;detachAttachment(input:{operationId:string;id:string;reason?:string}):Promise<Attachment>;
 draft(key:string):Promise<Draft|null>;putDraft(input:{key:string;baseRevision:string;data:Record<string,unknown>}):Promise<Draft>;discardDraft(key:string):Promise<{discarded:boolean}>;
 /** Opens an https or mailto link in the person's own browser or mail app, never in the window. */
 openExternal(url:string):Promise<unknown>;
 /** Native events from the desktop shell (B020): capture (the system-wide shortcut or the menu), link (a tiimi:// link; data may carry it), palette, shortcuts. Returns an unsubscribe function. */
 subscribe(event:DesktopEvent,cb:(data?:unknown)=>void):()=>void;
 /** A tiimi:// link that arrived before the page was ready, handed over once ("" when none). */
 takeLink():Promise<string>;
 captureStatus():Promise<CaptureStatus>;
 /** The desktop app's own updates: check, download and verify, then restart into the new version. Nothing installs until restartToUpdate. */
 updateStatus():Promise<UpdateStatus>;checkForUpdate():Promise<UpdateStatus>;installUpdate():Promise<UpdateStatus>;restartToUpdate():Promise<UpdateStatus>;setUpdateAutoCheck(on:boolean):Promise<UpdateStatus>;
 /** Puts text on the system clipboard (a copied issue link). */
 copyText(text:string):Promise<void>;
 searchStatus():Promise<IndexStatus>;rebuildSearch():Promise<IndexStatus>;views():Promise<SavedView[]>;createView(input:{operationId:string;name:string;query:ViewQuery}):Promise<SavedView>;updateView(input:{operationId:string;id:string;expectedRevision:string;name?:string;query?:ViewQuery}):Promise<SavedView>;deleteView(input:{operationId:string;id:string;expectedRevision:string}):Promise<SavedView>;
 metrics(q:MetricsQuery):Promise<MetricsReport>;metricRecords(q:MetricsQuery&{metric:MetricName;limit?:number;offset?:number}):Promise<MetricRecords>;metricDefinitions():Promise<MetricDefinition[]>;
 importSources():Promise<ImportSource[]>;previewImport(input:ImportRequest):Promise<ImportPreview>;applyImport(input:ImportRequest&{operationId:string}):Promise<ImportRun>;importRuns():Promise<ImportRun[]>;
 rules(q?:{includeArchived?:boolean}):Promise<Rule[]>;rulePresets():Promise<RulePreset[]>;createRule(input:CreateRule):Promise<RuleResult>;updateRule(input:UpdateRule):Promise<RuleResult>;archiveRule(input:{operationId:string;id:string;expectedRevision:string}):Promise<RuleResult>;restoreRule(input:{operationId:string;id:string;expectedRevision:string}):Promise<RuleResult>;adoptRule(input:{operationId:string;presetId:string;name?:string}):Promise<RuleResult>;
 themes():Promise<ThemeList>;inspectTheme(input:{archive:string}):Promise<ThemeReport>;installTheme(input:{operationId:string;archive:string}):Promise<ThemeItem>;compiledTheme(ref:ThemeRef):Promise<CompiledTheme>;activeTheme():Promise<ThemeActive>;activateTheme(input:{operationId:string;id:string;version:string}):Promise<ThemeActive>;resetTheme(input:{operationId:string}):Promise<ThemeActive>;removeTheme(input:{operationId:string;id:string}):Promise<ThemeActive>;themeEvents():Promise<ThemeEvent[]>;
 t3Status():Promise<T3Status>;t3SetLaunch(input:{operationId:string;enabled:boolean}):Promise<T3Status>;t3Runs(q?:{issueId?:string;openOnly?:boolean;limit?:number}):Promise<T3Run[]>;t3CancelRun(input:{operationId:string;id:string;reason?:string}):Promise<T3Run>;t3Events():Promise<T3Event[]>;t3Check(input:{operationId:string}):Promise<T3Status>;t3Disconnect(input:{operationId:string}):Promise<T3Status>;
 secrets():Promise<ServiceSecret[]>;addSecret(input:{operationId:string;service:SecretService;label:string;declaredScopes?:string[];secret:string}):Promise<ServiceSecret>;replaceSecret(input:{operationId:string;id:string;secret:string}):Promise<ServiceSecret>;removeSecret(input:{operationId:string;id:string}):Promise<ServiceSecret>;
 usageCost(q:{issueId?:string;attemptId?:string}):Promise<CostSummary>;pricingRates():Promise<RatesView>;
 setRate(input:{operationId:string;provider:string;model:string;from?:string;base:Prices;note:string}):Promise<ManualRate>;clearRate(input:{operationId:string;provider:string;model:string;from?:string}):Promise<RatesView>;
 forecast(issueId:string):Promise<ForecastView>;setForecast(input:SetForecast):Promise<Forecast>;adoptForecast(input:{operationId:string;id:string;note?:string}):Promise<Forecast>;dismissForecast(input:{operationId:string;id:string;note?:string}):Promise<Forecast>;
 budgets():Promise<BudgetStatus[]>;budgetAlerts():Promise<BudgetAlert[]>;setBudget(input:SetBudget):Promise<Budget>;retireBudget(input:{operationId:string;id:string}):Promise<Budget>;ackBudgetAlert(input:{operationId:string;id:string}):Promise<BudgetAlert>}
