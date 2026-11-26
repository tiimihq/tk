package localapi

import (
	"strings"
	"testing"

	"github.com/tiimihq/tk/internal/domain"
)

func TestMetricsOverTheWireAreReadableByAnyReaderAndRefuseWhatTheyCannotAnswer(t *testing.T) {
	h := newHarness(t)
	reader := h.credential(h.newAgent("Reader"), `,"scopes":["issues:read"]`).Secret
	q := `{"from":"2026-01-01T00:00:00Z","to":"2026-12-31T00:00:00Z"}`

	var asPerson, asAgent domain.MetricsReport
	if err := h.asPerson("metrics.query", q, &asPerson); err != nil {
		t.Fatal(err)
	}
	if err := h.asAgent(reader, "metrics.query", q, &asAgent); err != nil {
		t.Fatal(err)
	}
	if !asPerson.Empty || asPerson.Version != domain.MetricsVersion || asAgent.Window != asPerson.Window || asAgent.Delivery.Accepted != asPerson.Delivery.Accepted {
		t.Fatalf("a person and an agent read the same figures: %+v %+v", asPerson, asAgent)
	}
	var recs domain.MetricRecords
	if err := h.asAgent(reader, "metrics.records", `{"from":"2026-01-01T00:00:00Z","to":"2026-12-31T00:00:00Z","metric":"accepted"}`, &recs); err != nil || recs.Total != 0 || recs.Records == nil || recs.Limit != 50 {
		t.Fatalf("%+v %v", recs, err)
	}
	var defs []domain.MetricDefinition
	if err := h.asAgent(reader, "metrics.definitions", `{}`, &defs); err != nil || len(defs) != len(domain.MetricDefinitions()) {
		t.Fatalf("%d %v", len(defs), err)
	}
	// An unknown key is refused, not ignored: there is no hidden option such as a ranking.
	if err := h.asPerson("metrics.query", `{"from":"2026-01-01T00:00:00Z","to":"2026-12-31T00:00:00Z","rankBy":"agent"}`, nil); err == nil {
		t.Fatal("an unknown key was accepted")
	}
	if err := h.asPerson("metrics.query", `{"from":"2026-01-01T00:00:00Z","to":"2029-01-01T00:00:00Z"}`, nil); errCode(err) != "validation_failed" || !strings.Contains(err.Error(), "366") {
		t.Fatalf("%v", err)
	}
	var sc domain.Schema
	if err := h.asAgent(reader, "schema.describe", `{}`, &sc); err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, m := range sc.Methods {
		if strings.HasPrefix(m, "metrics.") {
			found++
		}
	}
	if found != 3 {
		t.Fatalf("a reader is shown the metrics methods: %v", sc.Methods)
	}
}
