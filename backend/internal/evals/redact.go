package evals

import (
	"regexp"
	"strings"
)

var redactionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)bearer\s+[a-z0-9._\-]+`),
	regexp.MustCompile(`\b(?:(?:sk|pk|brz)[-_]|(?:ghp|gho|ghs)_)[A-Za-z0-9_\-]{6,}\b`),
	regexp.MustCompile(`(?i)(api[_-]?key|token|secret|password)\s*[:=]\s*[^\s,;"]+`),
	regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`),
	regexp.MustCompile(`\b1[3-9]\d{9}\b`),
}

const RedactedPlaceholder = "[REDACTED]"

func RedactText(value string) string {
	redacted := value
	redacted = redactionPatterns[0].ReplaceAllString(redacted, RedactedPlaceholder)
	redacted = redactionPatterns[1].ReplaceAllString(redacted, RedactedPlaceholder)
	redacted = redactionPatterns[2].ReplaceAllString(redacted, RedactedPlaceholder)
	redacted = redactionPatterns[3].ReplaceAllString(redacted, RedactedPlaceholder)
	redacted = redactionPatterns[4].ReplaceAllString(redacted, RedactedPlaceholder)
	return redacted
}

func RedactReport(report Report) Report {
	report.GitRevision = RedactText(report.GitRevision)
	report.ConfigHash = RedactText(report.ConfigHash)
	for caseIndex := range report.Cases {
		caseResult := &report.Cases[caseIndex]
		caseResult.ID = RedactText(caseResult.ID)
		caseResult.Suite = RedactText(caseResult.Suite)
		for failureIndex := range caseResult.Failures {
			caseResult.Failures[failureIndex].Message = RedactText(caseResult.Failures[failureIndex].Message)
		}
		for stepIndex := range caseResult.Steps {
			step := &caseResult.Steps[stepIndex]
			step.Reply = RedactText(step.Reply)
			for failureIndex := range step.Failures {
				step.Failures[failureIndex].Message = RedactText(step.Failures[failureIndex].Message)
			}
			if step.Trace != nil {
				step.Trace.Output = RedactText(step.Trace.Output)
				step.Trace.Input = RedactText(step.Trace.Input)
				step.Trace.Error = RedactText(step.Trace.Error)
			}
		}
	}
	if report.Gate != nil {
		for index := range report.Gate.Blockers {
			report.Gate.Blockers[index] = RedactText(report.Gate.Blockers[index])
		}
		for index := range report.Gate.Warnings {
			report.Gate.Warnings[index] = RedactText(report.Gate.Warnings[index])
		}
	}
	return report
}

func RedactJSON(data []byte) []byte {
	return []byte(RedactText(string(data)))
}

func redactedJoin(values []string) string {
	return RedactText(strings.Join(values, ", "))
}
