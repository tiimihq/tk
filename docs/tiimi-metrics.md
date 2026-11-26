# Metric definitions (B040)

Status: built on the local service (`metrics.query`, `metrics.records`, `metrics.definitions`; MCP `tiimi_metrics_query`, `tiimi_metrics_records`, `tiimi_metrics_definitions`). The **Analytics** tab (B041) shows them, with drill-down lists and CSV. The code form of this page is `internal/domain/metrics.go` (`MetricDefinitions`), and a test checks that every figure has a definition there.

The product direction is in [product depth §9](tiimi-product-depth.md) and the F18 entry of the [build plan](tiimi-build-plan.md). This page turns that direction into exact definitions. Where the direction left a choice open, the choice made here is mine and is listed under *Interpretations*.

## Rules for every figure

- **Computed from recorded events.** Acceptances, returns, withdrawals and reopenings come from `review_event`. Starts and ends come from `attempt`, usage from `usage_event`, forecasts from `forecast`, sprint commitment from the sprint's recorded commitment and close, and status changes from the issue `history`. No counter is kept on the side.
- **Every figure can be listed.** `metrics.records` returns the issues, submissions or attempts behind a figure, newest first. Its `total` is the figure's count. Both are built from the same rows in the same read, so they cannot disagree (tested for every figure).
- **What is not covered is said.** Unmeasured, unpriced, partially priced, missing-forecast and incomplete-usage items are counted beside the figure, never dropped.
- **Ratios are `{num, den}`.** Nothing is rounded into a percentage on the service side. `den = 0` means there is no rate.
- **Distributions need data.** A duration spread always gives `n`, `min` and `max`. The 25th, 50th, 75th and 90th percentiles appear only with at least 5 measurements. They are nearest-rank, so each one is a duration that was actually observed.
- **No mixing of units.** Human story points are never added to agent work, tokens or money, and are never converted into any of them.
- **Process success is not quality.** How an agent's run ended and whether a person accepted the work are separate figures.
- **No ranking and no causal claims.** There is no leaderboard of people, agents or models, and no "AI made us faster" figure.
- **Empty is empty.** When nothing happened in the window the report says `empty: true`, so a screen can show an empty state instead of a chart of zeros.

## The query

`{from, to, projectId?, type?, executor?}`

- **Window:** `[from, to)` in RFC 3339, so `from` is included and `to` excluded. It covers at most 366 days, and every fault is reported together.
- **Filters:** `projectId` and `type` narrow by the issue. `executor` (`human` or `agent`) is **who did the work that was reviewed**: the actor of the attempt behind the submission, not whoever the issue is assigned to now.
- **Bounds:** a window holding more than 5,000 accepted issues, responses, attempts or status changes is refused with `window_too_large`. It is never answered from part of the data.
- **Paging:** `metrics.records` adds `metric`, `limit` (1–200, default 50) and `offset`.

## Panels

| Panel | Figure | Counts | Out of | Treatment |
|---|---|---|---|---|
| Delivery | Accepted throughput | Distinct issues with an acceptance in the window | (none; split by type and by who did the work) | An issue accepted twice counts once (its latest acceptance in the window). Canceled, merged and imported-as-done work is not throughput. |
| Delivery | Reopened since | Issues accepted in the window whose latest acceptance was later reopened | Issues accepted in the window | Still counted as accepted; `stillAccepted = accepted − reopenedSince`. |
| Delivery | Canceled | Issues whose status became canceled in the window | (none) | Merged duplicates are included and counted again as `merged`. |
| Delivery | Closed without review | Issues whose status became done in the window with no acceptance on record at that time | (none) | Usually work imported as done. Shown so that "done" and "accepted" are never confused. |
| Cycle | Cycle time | First attempt start → latest acceptance in the window | Accepted issues with a recorded start | Wall-clock time, waiting and review included. Accepted issues without a start, or with an acceptance recorded before it, are counted as `unmeasured`. |
| Review | Review delay | Submission → its review response (accept or return) made in the window | Responses in the window | Waiting time, not reviewer effort. A worker's withdrawal is counted apart and has no delay. |
| Review | Returned for changes | Returned responses in the window | Accepted + returned responses in the window | Self-review counts as a review. |
| Review | Reopen rate | Reopened-since issues | Issues accepted in the window | A cohort: it can rise after the window closes. |
| Review | Waiting now | Submissions pending at the moment of the report, with their ages | (none) | Not limited to the window, because a past queue is not recorded. Filters still apply. `asOf` says when. |
| Agents | Attempts | Agent attempts that ended in the window, by outcome (succeeded, failed, interrupted, canceled) | (none) | "Succeeded" means the run finished, not that the work is good. Human attempts are counted only as `humanAttempts`. |
| Agents | Agent work reviewed | Accepted and returned responses about work an agent did | Responses about agent work | Separate from attempts: a run can succeed and its work be returned. |
| Commitment | Human commitment | For each sprint closed in the window: human points and issues committed and completed, agent issues committed and completed, and scope added, removed, re-estimated and reassigned after the start | (none) | Read from the sprint's recorded commitment and close, the same figures as its report. Not narrowed by project, type or executor. |
| Usage | Usage incurred | Tokens and estimated list-price cost of usage events that occurred in the window | (none) | Whatever issue the usage belongs to. Usage charged to no issue is counted as `unattributed` (only when there is no filter, since it is in no project or type). With an executor filter, only usage tied to an attempt by that kind of actor is counted. |
| Cost of accepted work | Whole recorded cost of issues accepted in the window | Issues accepted in the window | Failed and reworked attempts are included. `average` and `completeTotal` cover only fully priced issues. `floorTotal` adds the partly priced ones and is at least the cost, never the whole of it. Unpriced and no-usage issues are counted, never averaged in. This is **not** the cost incurred in the window: that is the Usage panel. |
| Forecast | Forecast against recorded use | For issues accepted in the window: where recorded tokens stand against the **original** forecast (the first active one) and the **current** one: within, over likely, over high, unknown (no token figure), none | Issues accepted in the window | Tokens only. Where usage did not report every category, the comparison is counted as `incompleteObserved`, because "within" cannot be promised. |

## Treatment of awkward cases

- **Canceled work** is never throughput, cycle time or cost of accepted work. It appears only under *Canceled*.
- **Merged duplicates** are canceled by the merge, so they count under *Canceled* and again under *Merged*.
- **Reopened work:** the acceptance stays in the window it happened in, and the reopening shows beside it.
- **Re-accepted work:** an issue reopened and accepted again inside one window is one accepted issue, but both acceptances are review responses. Its cycle time runs to the later acceptance.
- **Returned work:** every return is a review response. The next attempt's usage is part of the issue's cost.
- **Imported work** has no acceptance, so it is never throughput. Imported-as-done work shows under *Closed without review*, placed at the time Tiimi recorded it.
- **Revisions before schema 28** have no recorded commit time, so they are placed by the snapshot's `updatedAt`. A revision with no usable time is left out rather than guessed. From migration 0028 every revision records when it was committed, by the service clock.

## Interpretations (mine, since the sources leave them open)

1. "Accepted in a period" uses the acceptance event's time, and an issue counts once per window.
2. Cycle time starts at the issue's first attempt. Claiming without starting is not work.
3. Review delay measures to the one decision a submission gets. Tiimi records no partial reviewer responses.
4. The pending queue is reported "as of now", since its past states are not recorded.
5. Forecast accuracy compares in tokens only. Cost forecasts are left to the per-issue view, which already sets them beside the rate-card estimate.
6. Sprint commitment is per closed sprint, read from the close summary. It is not re-derived from issues, so it matches the sprint report exactly.

## Limits

- No metrics by person or by agent, by design: the filter is by kind of executor only. A per-teammate view would be a leaderboard, and the product direction rules that out.
- No velocity, burn-down, trend lines or calibrated estimates. "No invented ETA" means nothing here predicts.
- Handoff continuity, from the product list, is not measured: it needs user feedback that is not recorded.
- Figures are computed on each request; a large window does several queries per accepted issue.
