# Tiimi competitive research — 19 November 2026

Status: research and recommendations, not a change to approved release scope. The notebook design and theme marketplace remain approved. This report supplements the [build plan](tiimi-build-plan.md), [product research](tiimi-product-depth.md), and [execution/cost contracts](tiimi-teammates-execution-and-costs.md). Implementation is progressing separately; this is not an audit of Tiimi's current implementation.

## Executive judgment

Tiimi faces substantial overlap. Slack-to-ticket creation, assigning work to agents, multiple coding agents, persistent context, review gates, and spending controls already exist in competing products. Adding Discord does not change that conclusion. The most plausible opening is a convenient, open-source Mac engineering workspace that preserves a trustworthy work record across a developer's existing tools. That is a customer hypothesis, not a demonstrated market gap.

The strongest competitors to test directly are **Linear** for integrated engineering work and **Paperclip** for open-source human/agent coordination. **Claude Tag/Code, Cursor, and GitHub Copilot** reduce the need to buy another coordination tool. **Beads** addresses durable agent work graphs. **Plane** challenges the claim that self-hosting plus agents is unique. **Vibe Kanban** is both a close architectural precedent and a warning about monetization.

Do not position Tiimi as the first tracker with AI teammates, the first local multi-agent board, or the first product with per-agent costs. Position the intended outcome: **keep work, handoffs, evidence, and costs together while using the coding tools you choose.** Prove the reduction in coordination effort before claiming superiority.

## Method and evidence boundaries

Reviewed current official product documentation, official announcements, and selected public source at pinned commits. No competitor account was purchased, no end-to-end competitor workflow was executed, and no repository test suite was run. Product documentation establishes advertised capabilities and explicit constraints, not measured usability, accuracy, or reliability.

Throughout this report:

- **Documented:** a primary source explicitly describes the capability or boundary.
- **Source-observed:** behavior or fields found in the named file at the pinned revision; not proof of every runtime path.
- **Inference:** a product/architecture implication that needs testing.
- **Not established:** the reviewed evidence does not answer the question. This never means the feature is absent.

The prior source research remains useful, but historical feature lists must not be treated as current hosted-service availability. In particular, Vibe Kanban's shutdown notice materially changes the interpretation of its README and older team/cloud docs.

## 1. Linear: the strongest integrated engineering competitor

**What it does.** Linear's native agent can find information, manipulate planning objects, and run event-driven or scheduled workflows. Its separate third-party agent platform supports delegation, agent guidance, scoped access, and agent activity reporting. Human accountability and agent execution are already established concepts. [Linear Agent](https://linear.app/docs/linear-agent), [agent platform](https://linear.app/docs/agents-in-linear)

Slack and email requests can become issues; Slack conversation context and follow-up discussion stay connected. Therefore intake plus a triage queue is already a product category, not Tiimi's invention. [Linear Asks](https://linear.app/docs/linear-asks)

Linear also runs Claude Code or Codex in cloud coding environments, presents diffs and verification artifacts, and supports provider billing connections. The documented environment boundary is one repository per environment, with repositories supplied through the GitHub integration. Provider-billed inference still incurs Linear sandbox charges. These limits concern the built-in cloud path, not every third-party integration. [Cloud coding agent](https://linear.app/docs/linear-cloud-coding-agent)

**What we can honestly identify as a boundary.** The inspected cloud execution path does not replace a developer's existing local environment. A locally authoritative SQLite workspace with no service account requirement was not established in the reviewed documentation. Do not broaden that into “Linear cannot work with local coding tools”: its assignment docs explicitly include terminal-tool workflows. [Assignment and delegation](https://linear.app/docs/assigning-issues)

**Implication for Tiimi.** “Agents plus issues plus review” is not enough. Test whether developers strongly prefer keeping their own work records locally and attaching ongoing sessions instead of adopting another managed execution surface. If users already get satisfactory continuity and reporting in Linear, Tiimi may add administrative work rather than remove it.

**Hands-on questions still open:** existing-session attachment across independent harnesses; accounting for a failed attempt followed by a different provider's retry; export of acceptance evidence and usage provenance; reconnect behavior; the actual effort of matching Tiimi's intended workflow through Linear integrations.

## 2. Claude Tag and Claude Code: an agent already inside conversations

**Yes, Claude joins Slack.** Anthropic's current help identifies Claude Tag as the replacement for the older Slack experience from 3 August 2026, available in beta on Team and Enterprise. Shared channel work uses configured organizational identity and tools, while private interactions have different account context. [Current Claude Tag help](https://support.claude.com/en/articles/15594475-what-is-claude-tag)

The official launch describes shared interaction, channel memory, asynchronous tasks, and proactive follow-up. Consequently, neither persistent context nor “an agent that behaves like a teammate” is an exclusive Tiimi claim. [Claude Tag announcement](https://www.anthropic.com/news/introducing-claude-tag)

**Discord already exists here too.** Claude Code Channels supports Discord among its research-preview integrations, using a plugin to deliver events into a running session and return replies. The documented runtime must remain open for events to arrive. This is distinct from Claude Tag's hosted Slack experience. [Claude Code Channels](https://code.claude.com/docs/en/channels)

**Boundary.** These products execute and coordinate Claude work. The reviewed sources do not establish an independent, user-owned engineering issue database spanning arbitrary harnesses. However, Claude can use connected trackers, so “it cannot create or track tickets” would be false. A Claude-plus-Linear or Claude-plus-Beads combination is a real competing solution.

**Implication.** Integrate where possible. An authorized Claude session could use Tiimi's search/create/update tools. Do not assume Claude Tag can access a Mac's localhost MCP server: a supported reachable endpoint, authentication, and access model would be needed. Also, the Tag administration API manages settings; it is not proof of a general external task-dispatch API. [Claude Tag API](https://platform.claude.com/docs/en/manage-claude/claude-tag-api)

## 3. Jira, Rovo, and Jira Service Management

**What they do.** Jira supports first-party, custom, and third-party agents, invocation from work items and workflow transitions, and agent access controls. Rovo in Slack can create Jira work items. JSM has a documented conversation-to-request workflow. These are distinct products/surfaces and should not be bundled into a single universally available feature. [Jira agent collaboration](https://support.atlassian.com/jira-software-cloud/docs/collaborate-on-work-items-with-ai-agents/), [Rovo in Slack](https://support.atlassian.com/rovo/docs/using-the-atlassian-rovo-slack-app/), [Slack/JSM synchronization](https://support.atlassian.com/rovo/docs/use-a-rovo-agent-to-sync-conversations-between-slack-and-jsm/)

**Documented boundaries.** Jira's collaboration page says direct interaction is restricted to the person who invokes the agent, while work-item viewers can see that it was triggered and outputs can be shared. Verify the exact agent and rollout when testing. The agent-management page restricts field-level autonomy controls to the Jira Triage Agent. Neither limitation means Jira lacks collaboration or governance generally. [Agent management](https://support.atlassian.com/jira-software-cloud/docs/view-and-manage-agents-in-your-jira-space/)

**Implication.** Tiimi can try to make everyday setup and handoff easier for small teams, but “Jira is old and human-only” is indefensible. Administrative burden is a usability hypothesis to measure, not a fact established by counting settings. The reviewed Rovo paths are Cloud documentation; do not infer parity with Jira Data Center or describe all Jira deployments as cloud-only.

## 4. Cursor: execution and automation where developers already work

**What it does.** Slack mentions can launch cloud agents, continue work, and return PR results. Automations support scheduled and event-driven work, including Slack, source-control events, and Linear. These capabilities already cover much of the proposed automatic intake-and-execute loop. [Slack integration](https://cursor.com/docs/integrations/slack), [Automations](https://prod.cursor.com/help/ai-features/automations)

**Documented boundary.** In the Slack integration, switching repository starts a new agent on the new target's default branch; the earlier agent's changes do not carry over. This is a specific UI behavior, not proof that Cursor cannot handle multiple repositories. Its cloud-agent docs explicitly describe coordinated work across a workspace. [Cloud agents](https://cursor.com/docs/cloud-agent)

**Implication.** A satisfied Cursor user may need little extra orchestration. Tiimi's hypothesis is useful continuity when work moves outside Cursor, with independent ownership/review records. “Multiple models” is not differentiation; a meaningful test is switching between independently operated harnesses without reconstructing the task.

## 5. GitHub Copilot, Issues, and third-party coding agents

**What it does.** GitHub combines repository context, issue/PR workflows, planning, implementation, and review. Current docs describe session continuity across its web, mobile, desktop, IDE, and CLI surfaces. Third-party coding agents include Anthropic Claude and OpenAI Codex; the documented feature remains in public preview and uses GitHub's billing and policy framework. [Copilot on GitHub](https://docs.github.com/en/copilot/concepts/copilot-surfaces/copilot-on-github), [third-party agents](https://docs.github.com/en/enterprise-cloud%40latest/copilot/concepts/agent-capabilities/about-agents/about-third-party-coding-agents)

**Boundary.** The cited cross-client continuity is within the Copilot ecosystem. It does not establish arbitrary handoff between unrelated standalone harnesses. Conversely, it would be wrong to say GitHub has no local execution: the Copilot app documents local repositories, worktrees, and cloud environments. [Copilot app sessions](https://docs.github.com/en/enterprise-cloud%40latest/copilot/how-tos/github-copilot-app/agent-sessions)

**Implication.** GitHub is a strong substitute for users whose work already lives in Issues and PRs. Tiimi must make non-GitHub/local engineering work meaningfully easier or integrate into the existing issue authority. Multiple providers, session history, and PR review are already covered here.

## 6. Paperclip: the closest open-source coordination competitor

**What it does.** Paperclip describes a locally deployable Node/React system for human and agent tasks, multiple runtimes, organizational responsibilities, reviews, routines, connections, and costs. Its positioning is broader autonomous organizations, but that does not mean it lacks human engineering workflows. [Repository overview](https://github.com/paperclipai/paperclip/blob/7eaf38130beb8460e40e8a8120da3311e1ef0461/README.md)

**Source-observed overlap.** The issue schema includes human and agent assignees, a responsible human, creator identities, review policy, origin information, execution references, source trust, and workspace bindings. These overlap directly with Tiimi's proposed model. Budget service code contains company/agent/project policy evaluation, reservations, admission checks, and cancellation hooks; budget enforcement is more than a dashboard feature. This targeted read does not establish every adapter's interruption guarantees. [Issue schema](https://github.com/paperclipai/paperclip/blob/7eaf38130beb8460e40e8a8120da3311e1ef0461/packages/db/src/schema/issues.ts), [budget service](https://github.com/paperclipai/paperclip/blob/7eaf38130beb8460e40e8a8120da3311e1ef0461/server/src/services/budgets.ts)

**Documented connector boundaries.** Chat connectors are experimental and off by default. Its Slack chat route requires public HTTPS ingress and does not use Socket Mode; an agent is permanently selected for that connection. Its Discord route maps one server and one agent per connection, continues a task through thread replies, and relies on Discord channel permissions rather than a Paperclip channel picker. [Slack connector](https://docs.paperclip.ing/connectors/slack/), [Discord connector](https://docs.paperclip.ing/connectors/discord/)

**Implication.** Paperclip substantially weakens “open source + many agents + budgets + chat” as a differentiator. Tiimi could offer a more focused Mac engineering experience, attach developer-owned sessions with less setup, and support a different intake-routing model. Those are workflow advantages to demonstrate, not a claim that Paperclip cannot be extended. Compare against its existing capabilities before building a second org-chart/automation platform.

## 7. Vibe Kanban: close precedent, changed commercial status

**What exists in the project.** Its README describes kanban planning, isolated workspaces, numerous coding agents, diff feedback, previews, and PR workflows. That closely overlaps with an agent-first board. [Pinned README](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/README.md)

**Critical correction to our older research.** The official announcement dated 10 April 2026 says bloop was shutting down and Vibe Kanban would continue as community-maintained open source. The founders report many free users and difficulty finding an attractive business model. The announcement describes retiring remote services after a transition period while preserving local workspaces. This report has not independently tested the availability of former hosted endpoints. [Shutdown announcement](https://www.vibekanban.com/blog/shutdown)

**Source-observed boundary.** At the inspected revision, the follow-up-message service is an in-memory map with one replaceable entry per session. That service is not a durable dispatch queue; it does not establish the durability of every other part of Vibe Kanban. [Follow-up queue](https://github.com/BloopAI/vibe-kanban/blob/3f095f0186f6e68d67143d38b02da2238f6524d8/crates/services/src/services/queued_message.rs)

**Implication.** Continuing a useful open-source product and sustaining a commercial company are different outcomes. This is evidence to investigate payment demand, not proof the category is impossible or that every user would switch to Tiimi. No claim about acquisition, user numbers, revenue, or a current replacement vendor is inferred.

## 8. Beads: durable agent work without a new hosted tracker

**What it does.** Beads offers a dependency-aware issue graph, machine-readable operations, readiness, claims, and durable project context. Current documentation uses Dolt, with embedded and server modes; it also lists community interfaces. It is inaccurate to describe current Beads as merely a markdown todo list, SQLite-only, or incapable of having a GUI. [Pinned overview](https://github.com/gastownhall/beads/blob/2549ece6e05e1a880d24ad6c22614e0925ce8319/README.md)

**Source-observed strength.** Its claim-next operation claims and hydrates the result within the supplied transaction, rejecting unsuitable pagination/projection inputs. Hydration failures return errors rather than inventing zero relationships. Tiimi's agent contracts must meet this level of care. [Claim-next implementation](https://github.com/gastownhall/beads/blob/2549ece6e05e1a880d24ad6c22614e0925ce8319/internal/storage/issueops/claim_next.go)

**Boundary.** The core is an agent-oriented work graph and CLI. This review did not establish a first-party integrated Mac experience covering human sprint planning, cross-harness cost reconciliation, and evidence review. That is not a claim about all community extensions. Its README also documents explicit differences in the experimental HTTP backend; machine interfaces should not be assumed identical without checking the chosen operation.

**Implication.** The competitor can be “Beads plus my existing agent,” not another commercial web app. Tiimi needs to justify the human-facing layer and its maintenance overhead.

## 9. Plane, with Huly as an adjacent alternative

**Plane is not just an open-source Jira clone without agents.** Plane documents agent capabilities, self-hosted deployment, and an MCP interface for work resources. The MCP service can use local stdio against a self-hosted instance; it does not itself need an additional model call or Plane AI credit for each tool operation. [Plane AI](https://plane.so/ai), [MCP documentation](https://developers.plane.so/dev-tools/mcp-server)

**Documented boundaries.** Edition and deployment method matter: commercial AI/integration add-ons are distinguished from Community features. OAuth application registration is not equivalent across editions. Its deployment guide also makes the infrastructure footprint explicit: application services and datastores need operation. A self-hosted server is not the same adoption experience as a single-user Mac application. [Self-hosted deployment](https://developers.plane.so/self-hosting/methods/deploy-with-claude)

**Implication.** Self-hosting plus MCP is already available. Tiimi's possible advantage is substantially simpler personal adoption and execution continuity, not ownership as a unique capability. Do not use Plane's competitor marketing as independent proof of Linear's deficiencies.

Huly's typed custom attributes and engineering model were source-reviewed in the [earlier product study](tiimi-product-depth.md). This round did not refresh its current AI/connector offerings, so no new absence claims are made. Huly should remain in a later hands-on comparison if users ask for broad collaborative workspaces rather than agent execution coordination.

## 10. Discord: feasible integration, little standalone differentiation

Recommended first interaction: a message context-menu action such as **Create Tiimi issue**, plus a slash command for structured capture. A context-menu interaction supplies the selected message. That is a deliberate capture flow, not ambient reading of the server. [Discord interactions](https://docs.discord.com/developers/interactions/receiving-and-responding)

For local operation, an installed Discord application/bot can connect outbound through the Gateway WebSocket. No public webhook endpoint is required for that transport. A public hosted integration should keep credentials server-side; do not distribute the shared bot token to every Mac. A user-managed bot can be a private pilot option. [Discord Gateway](https://github.com/discord/discord-api-docs/blob/main/developers/events/gateway.mdx)

Broad reading of ordinary messages is subject to the privileged Message Content intent and applicable approval requirements. Selected-message commands, mentions, and DMs have documented exceptions. Start with explicit commands; do not request broad message access merely to implement a “turn this into a ticket” action. [Intent exceptions](https://github.com/discord/discord-api-docs/blob/main/developers/events/gateway.mdx)

Acknowledge or defer interactions promptly; Discord requires the initial response within three seconds. Long agent runs should use a saved issue/thread association and separately authorized posting rather than assuming the short-lived interaction token is permanent. A sleeping Mac cannot provide immediate interaction handling. [Interaction response lifecycle](https://docs.discord.com/developers/interactions/receiving-and-responding)

Proposed connector contract: source workspace/server, channel, root thread/message, event ID, requester mapping, selected content, source URL, rule revision, and resulting Tiimi issue. Deduplicate retries, link subsequent replies, and keep a public requester's ability to submit separate from permission to dispatch agents. Source content cannot expand repository access or budget authority. One request may link several existing issues; several reports may link one issue.

Claude Code and Paperclip already provide Discord routes. Tiimi should add Discord because its chosen users work there, not because it creates an uncontested market. Discord-first open-source maintainers are a plausible pilot segment; Slack-first engineering teams are a separate segment with different adoption expectations. Neither preference has been validated with customers here.

## 11. The differentiation that remains worth testing

### A. Continuity across independently chosen tools

One issue retains the brief, decisions, repository/branch references, attempts, evidence, reviewer, and usage when execution changes harness. A handoff package summarizes what was tried, what failed, what is approved, and what to do next. This is durable work continuity, not a promise that arbitrary private model conversation state can be transplanted between providers.

**Proof:** move a real task from one independently operated harness to another, then to a human reviewer, with less re-explanation than the user's current setup. Existing session continuity within Copilot or Claude is a serious baseline, and Paperclip's multi-adapter model is a direct baseline.

### B. Reliable cost and evidence at the accepted-work level

Count failed attempts and retries; attribute child work without double counting; distinguish observed usage, estimated price, actual bill, and unknown coverage. Put those records beside acceptance decisions. Generic spend dashboards are already common. “This accepted fix involved these attempts and this known cost” is the experience to validate.

**Proof:** reconcile a task observed by both tk and a harness, with a provider change and a rejected first attempt. Do not claim universal budget enforcement when an adapter cannot stop execution. Local ownership also does not make model calls free or private by default.

### C. Low-friction human engineering work on the Mac

Retain the approved notebook aesthetic, keyboard-first dense views, typed fields, explicit ownership, optional sprints, and review states. The theme marketplace remains part of the agreed release; it can support identity and adoption, but it is not evidence of business demand or durable competitive protection.

**Proof:** ordinary capture, search, planning, reassignment, and review remain easy with hundreds of issues and with no model connected. A developer must benefit even before turning on automation.

No single exclusive feature has been established. The defensible asset, if one develops, would be the accumulated quality of integrations, trusted records, workflow fit, and user adoption—not the label “agent-first.”

### Tiimi's own tradeoffs

The planned Mac-first release excludes teammates who need other desktop platforms and initially lacks the hosted collaboration users already receive from established trackers. Local ownership brings backup and availability responsibilities; a laptop is not an always-on receiver. Observing arbitrary external agents can leave incomplete usage coverage or provide weaker launch/cancellation controls. A new tracker also asks users to move habits, links, and history, while a companion approach can introduce synchronization complexity. Maintaining runtime adapters and a theme ecosystem consumes engineering time. These are costs of our chosen direction, not problems solved merely by choosing SQLite or open source.

The competitor baseline must include integrations and reasonable configuration. Comparing Tiimi's planned complete workflow with a competitor's unconfigured default screen would exaggerate the opportunity.

## 12. Recommended building and commercial decisions

1. Continue the approved core. Search/create/update tools, stable issue identity, attempts, provenance, and review are prerequisites for every intake source.
2. Define a shared intake contract before adding connectors. Prove one complete source-to-accepted-result workflow. Keep source capture separate from automatic dispatch.
3. Pick one connector based on pilot users. Do not simultaneously build Slack, Gmail, Discord, and a new orchestration runtime. Agent-mediated capture can establish demand before native background connectors.
4. Preserve integration with external trackers where already supported. For teams with Jira/Linear, a companion workflow may face less migration resistance. Never maintain two competing authoritative status records without an explicit sync policy.
5. Treat managed always-on intake, team coordination, hosted sync, and operational support as monetization hypotheses. Do not assume developers will pay merely for another local board or raw token totals. No prices or revenue forecasts are validated by this research.
6. Avoid a universal feature-parity project. Native Gmail verification, Slack distribution, reliable Discord delivery, cloud runners, and enterprise governance each introduce operating responsibilities beyond the local app.

## 13. Validation plan before expanding scope

Proposed study, not completed research: recruit roughly 8–12 developers across small mixed-agent teams, Discord-based maintainers, and existing Linear/Paperclip users. Ask them to show a recent interrupted or handed-off task, not simply whether the proposed app sounds appealing.

Observe real work over a short pilot. Compare against each user's actual setup, including already-paid tools. Record setup time, repeated context entry, orphaned work, duplicate execution, review preparation time, unknown cost coverage, and continued voluntary use. Do not compare a beginner's competitor setup against an expertly configured Tiimi workflow.

The strongest signal is people continuing to use Tiimi for recurring work and naming a specific paid team capability they will fund. A waitlist, star count, attractive mockup, or willingness to try a free app is a weaker signal. If customers are satisfied with Linear plus their agent, narrow the initial audience or focus on integration rather than assuming a wholesale tracker replacement.

## 14. Source inspection ledger and remaining unknowns

New source reads in this round:

| Repository | Revision | Files inspected |
|---|---|---|
| Paperclip | `7eaf38130beb8460e40e8a8120da3311e1ef0461` | README, issue schema, selected budget-service sections |
| Beads | `2549ece6e05e1a880d24ad6c22614e0925ce8319` | README, claim-next implementation |
| Vibe Kanban | `3f095f0186f6e68d67143d38b02da2238f6524d8` | README, follow-up queue |

These are source snapshots, not claims that a released binary or hosted edition contains every inspected line. The earlier study's Plane/Huly/T3 source findings were not re-audited here. No competitor source was copied into Tiimi.

Still unresolved: true user switching costs; edition-specific availability in pilot accounts; fidelity of external-session attachment and cost export; reliability under laptop sleep/reconnect; whether existing integrations already meet the proposed handoff workflow; and willingness to pay for hosted teams. Those require hands-on trials and customer evidence, not more speculative feature checklists.
