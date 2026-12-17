package evals

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func loadRepoCatalogAndCases(t *testing.T) (*Catalog, []Case) {
	t.Helper()
	cases, err := LoadCases(filepath.Join("..", "..", "..", "evals", "cases"))
	if err != nil {
		t.Fatalf("LoadCases: %v", err)
	}
	catalog, err := LoadCatalog(filepath.Join("..", "..", "..", "evals", "catalog.json"))
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if err := ValidateCatalogCases(catalog, cases); err != nil {
		t.Fatalf("ValidateCatalogCases: %v", err)
	}
	return catalog, cases
}

func TestCatalogMapsExistingCasesAndFaultCases(t *testing.T) {
	catalog, cases := loadRepoCatalogAndCases(t)
	if len(cases) < 15 {
		t.Fatalf("expected existing plus fault cases, got %d", len(cases))
	}
	report := Run(context.Background(), cases)
	if report.Scorecard.FailedCases != 0 {
		t.Fatalf("all deterministic cases should pass: %+v", report)
	}
	coverage := EvaluateCoverage(catalog, report.Cases)
	byID := map[string]CheckpointCoverage{}
	for _, checkpoint := range coverage.Checkpoints {
		byID[checkpoint.ID] = checkpoint
	}
	faultCheckpoint := byID["fault.realizer-error-fallback"]
	if faultCheckpoint.Status != CoveragePass {
		t.Fatalf("fault checkpoint status = %q, want pass", faultCheckpoint.Status)
	}
	if byID["talkativeness.tier-behavior"].Status != CoveragePass {
		t.Fatalf("talkativeness checkpoint status = %q, want pass", byID["talkativeness.tier-behavior"].Status)
	}
	if byID["streaming-voice.breeze-streaming"].Status != CoveragePass {
		t.Fatalf("streaming-voice checkpoint status = %q, want pass", byID["streaming-voice.breeze-streaming"].Status)
	}
}

func TestExecutableAndFullGatesPassWhenCatalogIsCovered(t *testing.T) {
	catalog, cases := loadRepoCatalogAndCases(t)
	report := Run(context.Background(), cases)
	executable, coverage := EvaluateGate(report, catalog, GateExecutable)
	if !executable.OK || !executable.ReleaseReady {
		t.Fatalf("executable gate should pass with full coverage: gate=%+v open=%+v", executable, coverage.RequiredOpen)
	}
	full, _ := EvaluateGate(report, catalog, GateFull)
	if !full.OK || !full.ReleaseReady || len(full.Blockers) != 0 {
		t.Fatalf("full gate should pass when every required checkpoint is covered: %+v", full)
	}
}

func TestFullGateBlocksWhenRequiredCheckpointIsUncovered(t *testing.T) {
	caseResult := CaseResult{ID: "x.y", Status: "pass", Passed: true, Trials: 1}
	catalog := &Catalog{Version: "test", Checkpoints: []Checkpoint{
		{ID: "truth.ok", Domain: "truth", Title: "ok", Priority: "P0", RequiredForRelease: true, CaseIDs: []string{"x.y"}},
		{ID: "talkativeness.missing", Domain: "talkativeness", Title: "missing", Priority: "P1", RequiredForRelease: true, CaseIDs: []string{}},
	}}
	report := Report{Cases: []CaseResult{caseResult}}
	full, coverage := EvaluateGate(report, catalog, GateFull)
	if full.OK || full.ReleaseReady {
		t.Fatalf("full gate must be blocked by uncovered required checkpoints: %+v", full)
	}
	if len(coverage.RequiredOpen) == 0 || !strings.Contains(strings.Join(full.Blockers, " "), "talkativeness.missing") {
		t.Fatalf("full gate blockers should name uncovered checkpoints: %+v", full.Blockers)
	}
}

func TestTrialsAggregateAndDetectFlaky(t *testing.T) {
	caseResult := CaseResult{ID: "x.y", Status: "pass", Passed: true, Trials: 1}
	flaky := CaseResult{ID: "flaky.case", Status: "flaky", Passed: false, Trials: 3, PassedTrials: 2, PassAtK: 1, PassK: 2.0 / 3.0}
	summary := summarize([]CaseResult{caseResult, flaky})
	if summary.PassedCases != 1 || summary.FlakyCases != 1 || summary.FailedCases != 1 {
		t.Fatalf("unexpected scorecard: %+v", summary)
	}
	catalog := &Catalog{Version: "test", Checkpoints: []Checkpoint{
		{ID: "truth.ok", Domain: "truth", Title: "ok", Priority: "P0", RequiredForRelease: true, CaseIDs: []string{"x.y"}},
		{ID: "truth.flaky", Domain: "truth", Title: "flaky", Priority: "P1", RequiredForRelease: true, CaseIDs: []string{"flaky.case"}},
	}}
	report := Report{Cases: []CaseResult{caseResult, flaky}}
	gate, coverage := EvaluateGate(report, catalog, GateFull)
	if gate.OK || gate.ReleaseReady {
		t.Fatalf("flaky required checkpoint must block full gate: %+v", gate)
	}
	statuses := map[string]string{}
	for _, checkpoint := range coverage.Checkpoints {
		statuses[checkpoint.ID] = checkpoint.Status
	}
	if statuses["truth.flaky"] != CoverageFlaky {
		t.Fatalf("flaky checkpoint status = %q", statuses["truth.flaky"])
	}
}

func TestCatalogValidationRejectsDuplicatesAndDanglingCases(t *testing.T) {
	_, cases := loadRepoCatalogAndCases(t)
	catalog := &Catalog{Version: "test", Checkpoints: []Checkpoint{
		{ID: "truth.dup", Domain: "truth", Title: "one", Priority: "P0", RequiredForRelease: true, CaseIDs: []string{"missing.case"}},
	}}
	if err := ValidateCatalogCases(catalog, cases); err == nil {
		t.Fatal("expected unknown case reference error")
	}
	duplicate := &Catalog{Version: "test", Checkpoints: []Checkpoint{
		{ID: "truth.dup", Domain: "truth", Title: "one", Priority: "P0"},
		{ID: "truth.dup", Domain: "truth", Title: "two", Priority: "P1"},
	}}
	if err := duplicate.Validate(); err == nil {
		t.Fatal("expected duplicate checkpoint error")
	}
}

func TestRedactionAndReportRendering(t *testing.T) {
	input := "api_key=sk-abcdef123456 Authorization: Bearer abc.def-123 user@example.com 13800138000 brz_secretvalue123"
	redacted := RedactText(input)
	for _, leaked := range []string{"sk-abcdef123456", "abc.def-123", "user@example.com", "13800138000", "brz_secretvalue123"} {
		if strings.Contains(redacted, leaked) {
			t.Fatalf("redaction leaked %q in %q", leaked, redacted)
		}
	}
	report := Report{SchemaVersion: SchemaVersion, Cases: []CaseResult{{ID: "fault.x", Suite: "fault", Status: "fail", Passed: false, Trials: 1, Failures: []Failure{{Category: "truth", Message: "leaked key sk-abcdef123456"}}}}, Gate: &GateResult{Mode: GateExecutable, OK: false, Blockers: []string{"token=supersecret"}}}
	redactedReport := RedactReport(report)
	if strings.Contains(redactedReport.Cases[0].Failures[0].Message, "sk-abcdef123456") {
		t.Fatal("RedactReport did not sanitize failure message")
	}
	markdown := RenderMarkdown(RedactReport(Report{SchemaVersion: SchemaVersion, Cases: []CaseResult{{ID: "fault.x", Suite: "fault", Status: "pass", Passed: true, Trials: 1}}, Gate: &GateResult{Mode: GateExecutable, OK: true}}))
	if !strings.Contains(markdown, "fault.x") || !strings.Contains(markdown, "Gate") {
		t.Fatalf("markdown missing expected sections: %s", markdown)
	}
}
