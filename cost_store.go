package main

import (
	"github.com/tiimihq/tk/internal/tkstore"
)

// The cost store keeps cost events on this machine for backends that have no
// place for them (Linear, Jira, GitHub). The file logic lives in internal/tkstore
// so other front ends can reuse it; these are the CLI's names for it.

type costTotals = tkstore.CostTotals

func costStorePath(key string) string { return tkstore.CostPath(key) }

func withCostFile(key string, write bool, fn func(*[]map[string]any) error) error {
	return tkstore.WithCostFile(key, write, fn)
}

func costStoreAdd(key string, event map[string]any) error { return tkstore.CostAdd(key, event) }

func costStoreTotals(key string) (costTotals, error) { return tkstore.CostStoreTotals(key) }

func sumCostEvents(events []map[string]any) costTotals { return tkstore.SumCostEvents(events) }

// costStoreSummaryLine is the cost line added to handoff and done comments.
func costStoreSummaryLine(key string) string {
	t, err := costStoreTotals(key)
	if err != nil || t.Events == 0 {
		return ""
	}
	return "tk cost so far: " + t.String()
}

// costReporter is implemented by backends that keep cost on this machine.
type costReporter interface {
	costSummary(key string) (costTotals, error)
}
