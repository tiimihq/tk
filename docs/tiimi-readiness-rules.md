# Readiness rules and rule templates (B028) — specification

Status: written 24 November 2026, when it was built. The product docs said only "conditional requirements use a small declarative predicate set; no scripts; the same rules in desktop, CLI and agent writes; structured missing-field errors". This document turns that into a concrete, bounded design. Where it makes a choice the docs did not, it says so.

## What a rule is

A **readiness rule** is a person-defined, named requirement that a workspace adds on top of the built-in readiness rules. Work cannot enter Ready until every built-in requirement and every matching rule is met.

- **A rule can only add requirements.** The built-in rules (outcome, priority, accountable person, acceptance, an executor, estimate for a person, context and validation plan and a supported policy for an agent, repository and base revision for coding work) cannot be removed or relaxed by any rule.
- **A rule never grants anything.** It says "this must be filled in". A field called "approved" cannot become permission, because a rule has no effect except to withhold Ready.
- **No scripts, no formulas.** A rule is data: a name, a *when* and a *requires* list, and an optional message.

### When (the predicate)

Five optional clauses. Clauses are **and**-ed; the values inside a clause are **or**-ed; an empty clause matches anything; an empty *when* matches every executable issue.

| Clause | Values |
|---|---|
| `issueTypes` | the workspace's issue types |
| `executorKinds` | `human`, `agent` (a rule limited to a kind does not apply until an executor is chosen) |
| `workKinds` | `coding`, `other` |
| `priorities` | `urgent`, `high`, `medium`, `low` |
| `projectIds` | up to 20 projects |

Containers (epics, and issues with children) are ready through their children and carry no executor requirements; rules apply to executable issues only.

### Requires

One to ten targets, each either a built-in field (`description`, `acceptance`, `context`, `validationPlan`, `repository`, `baseRef`, `storyPoints`, `projectId`, `milestoneId`, `reviewerId`) or a custom field (`customFields.<id>`, which must exist and be active when the rule is saved).

A rule that requires something the built-in rules already require adds nothing: the built-in requirement stands and is not repeated. Two rules requiring the same thing report it once, from the first by name.

### What a person sees and what an agent gets

Every unmet rule requirement is a structured entry in the readiness result, named by the same stable field id as any other, with the rule's id: `{"field":"reviewerId","code":"required","rule":"rule_…","message":"Rule \"Agent work names a reviewer\" requires Reviewer: …"}`. Because readiness is computed in one shared function from one set of facts, **the desktop, the CLI, MCP and the claim check give identical answers**. Agents read the active rules in `schema.describe` and through `rules.list`, and cannot define or change any.

### Safety of changing a rule

Readiness is checked when work enters Ready and when a Ready issue is edited (the existing rule). So a new or tightened rule does not demote issues that are already Ready, but they are re-checked when anyone tries to claim them, and a claim is refused for a Ready issue that no longer passes. To make that visible **before** it surprises anyone, creating or changing a rule returns its *impact*: how many Ready issues would no longer pass, with up to five examples. The rule is saved either way; the person decides.

### Lifecycle

Rules are archived and restored, never deleted; every change is an append-only event with the revision it produced; edits are revision-checked; names are unique among active rules (case-insensitive); at most 100 rules per workspace including archived ones. A rule that requires a custom field that was later archived keeps working for the rest of its targets and is reported as *stale* until edited.

## Rule templates (presets)

A **rule template** is a ready-made rule definition shipped with the app. Adopting one creates an ordinary, independent rule the person can edit, archive or rename; the new rule records which preset and version it came from and is otherwise unlinked: a later app version changing a preset never changes a rule already adopted.

Presets use built-in fields only, so adopting one can never fail for a field the workspace does not have. Version 1 has six:

| Preset | When | Requires |
|---|---|---|
| Estimate agent work too | agent executes | story points |
| Agent work names a reviewer | agent executes | reviewer |
| Bugs say how to reproduce | type bug | context |
| Work belongs to a project | any executable issue | project |
| A person's coding work names its repository | person executes, coding | repository, base revision |
| Urgent work has a plan | priority urgent | context, validation plan |

Only a person lists-and-adopts; adopting is `rules.adopt` with the preset id (and optionally another name, if the preset's own name is already taken by an active rule).

## What this does not do

- No rules about transitions other than entering Ready (no rule for review, done or sprint commitment).
- No conditions on custom field values, dates, labels, text or other issues; no "if field A is X then B is required".
- No rule that forbids something; rules only require.
- No rule on containers; no rule per project beyond the `projectIds` clause.
- No automatic action: a rule never moves, assigns or edits an issue.
- Presets do not cover custom fields (they differ per workspace); a person writes those rules by hand, or uses the per-field "required when entering Ready" that already exists.

## Implementation notes (24 November 2026)

Built as specified, with these concrete choices: the predicate is `when` with five clauses (`issueTypes`, `executorKinds`, `workKinds`, `priorities`, `projectIds`); a rule requires up to ten of `description`, `acceptance`, `context`, `validationPlan`, `repository`, `baseRef`, `storyPoints`, `projectId`, `milestoneId`, `reviewerId` or `customFields.<id>`; the methods are `rules.list|get|events|presets` (read) and `rules.create|update|archive|restore|adopt` (person only); the readiness result gains a `rule` id on each requirement a rule adds. The screen is a section of the Fields page. Impact is computed by evaluating the first 2,000 Ready issues with the rules as they now are.
