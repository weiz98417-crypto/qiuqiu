package evals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func WriteReportFiles(jsonPath string, report Report) error {
	report = RedactReport(report)
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	body = RedactJSON(body)
	if jsonPath == "" {
		_, err = os.Stdout.Write(append(body, '\n'))
		return err
	}
	if err := os.MkdirAll(filepath.Dir(jsonPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(jsonPath, append(body, '\n'), 0o644); err != nil {
		return err
	}
	markdownPath := strings.TrimSuffix(jsonPath, filepath.Ext(jsonPath)) + ".md"
	return os.WriteFile(markdownPath, []byte(RenderMarkdown(report)), 0o644)
}

func RenderMarkdown(report Report) string {
	var b strings.Builder
	b.WriteString("# QiuQiu Evaluation Report\n\n")
	fmt.Fprintf(&b, "- Schema: `%s`\n", report.SchemaVersion)
	if report.GitRevision != "" {
		fmt.Fprintf(&b, "- Git revision: `%s`\n", report.GitRevision)
	}
	if report.ConfigHash != "" {
		fmt.Fprintf(&b, "- Config hash: `%s`\n", report.ConfigHash)
	}
	fmt.Fprintf(&b, "- Started: %s\n- Finished: %s\n\n", report.StartedAt.Format("2006-01-02T15:04:05Z07:00"), report.FinishedAt.Format("2006-01-02T15:04:05Z07:00"))
	if report.Gate != nil {
		fmt.Fprintf(&b, "## Gate\n\n- Mode: `%s`\n- OK: `%v`\n- Release ready: `%v`\n", report.Gate.Mode, report.Gate.OK, report.Gate.ReleaseReady)
		if len(report.Gate.Blockers) > 0 {
			b.WriteString("- Blockers:\n")
			for _, blocker := range report.Gate.Blockers {
				fmt.Fprintf(&b, "  - %s\n", blocker)
			}
		}
		if len(report.Gate.Warnings) > 0 {
			b.WriteString("- Warnings:\n")
			for _, warning := range report.Gate.Warnings {
				fmt.Fprintf(&b, "  - %s\n", warning)
			}
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## Scorecard\n\n- Total cases: %d\n- Passed: %d\n- Failed: %d\n- Flaky: %d\n- Pass rate: %.2f%%\n\n",
		report.Scorecard.TotalCases, report.Scorecard.PassedCases, report.Scorecard.FailedCases, report.Scorecard.FlakyCases, report.Scorecard.PassRate*100)
	b.WriteString("## Cases\n\n| Case | Suite | Status | Trials | Pass@k | Pass^k | Latency (ms) |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, caseResult := range report.Cases {
		status := caseResult.Status
		if status == "" {
			if caseResult.Passed {
				status = "pass"
			} else {
				status = "fail"
			}
		}
		trials := caseResult.Trials
		if trials == 0 {
			trials = 1
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d/%d | %.2f | %.2f | %d |\n",
			caseResult.ID, caseResult.Suite, status, caseResult.PassedTrials, trials, caseResult.PassAtK, caseResult.PassK, caseResult.LatencyMS)
	}
	if report.Coverage != nil {
		b.WriteString("\n## Coverage\n\n")
		b.WriteString(CoverageMarkdown(*report.Coverage))
	}
	return b.String()
}

// ConfigHash derives a stable hash from non-secret configuration labels so
// artifacts can be correlated without storing credentials.
func ConfigHash(values map[string]string) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&b, "%s=%s\n", key, values[key])
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}
