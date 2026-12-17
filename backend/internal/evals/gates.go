package evals

import (
	"fmt"
	"strings"
)

const (
	GateExecutable = "executable"
	GateFull       = "full"
)

type GateResult struct {
	Mode         string   `json:"mode"`
	OK           bool     `json:"ok"`
	ReleaseReady bool     `json:"releaseReady"`
	Blockers     []string `json:"blockers,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

// EvaluateGate combines executed case results with catalog coverage.
// executable checks only the cases that ran; full requires every release-blocking
// catalog checkpoint to pass. releaseReady is only true when the full condition holds.
func EvaluateGate(report Report, catalog *Catalog, mode string) (GateResult, CoverageReport) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		mode = GateExecutable
	}
	result := GateResult{Mode: mode}
	coverage := EvaluateCoverage(catalog, report.Cases)
	if catalog != nil {
		report.Coverage = &coverage
	}
	executableBlockers := make([]string, 0)
	fullBlockers := make([]string, 0)
	for _, caseResult := range report.Cases {
		status := caseResult.Status
		if status == "" {
			if caseResult.Passed {
				status = "pass"
			} else {
				status = "fail"
			}
		}
		switch status {
		case "pass":
		case "blocked":
			msg := fmt.Sprintf("case %s is blocked", caseResult.ID)
			executableBlockers = append(executableBlockers, msg)
			fullBlockers = append(fullBlockers, msg)
		case "flaky":
			msg := fmt.Sprintf("case %s is flaky (%d/%d trials passed)", caseResult.ID, caseResult.PassedTrials, caseResult.Trials)
			executableBlockers = append(executableBlockers, msg)
			fullBlockers = append(fullBlockers, msg)
		default:
			msg := fmt.Sprintf("case %s failed", caseResult.ID)
			executableBlockers = append(executableBlockers, msg)
			fullBlockers = append(fullBlockers, msg)
		}
		for _, tag := range caseResult.Tags {
			if tag == "blocker" && status != "pass" {
				result.Warnings = append(result.Warnings, fmt.Sprintf("blocker-tagged case %s non-passing", caseResult.ID))
			}
		}
	}
	executableOK := len(executableBlockers) == 0
	fullOK := false
	if catalog == nil {
		fullBlockers = append(fullBlockers, "catalog is required for full gate and releaseReady")
	} else {
		if len(coverage.RequiredOpen) > 0 {
			fullBlockers = append(fullBlockers, fmt.Sprintf("required checkpoints not passing: %s", strings.Join(coverage.RequiredOpen, ", ")))
		}
		fullOK = len(fullBlockers) == 0
	}
	result.ReleaseReady = fullOK
	if mode == GateFull {
		result.OK = fullOK
		result.Blockers = fullBlockers
	} else {
		result.OK = executableOK
		result.Blockers = executableBlockers
		if !fullOK && executableOK {
			result.Warnings = append(result.Warnings, "executable subset passed but releaseReady is false: full catalog coverage is incomplete")
		}
	}
	return result, coverage
}
