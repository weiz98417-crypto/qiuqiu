package evals

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

const (
	CoveragePass      = "pass"
	CoverageFail      = "fail"
	CoverageFlaky     = "flaky"
	CoverageBlocked   = "blocked"
	CoverageNotTested = "not_tested"
)

type Catalog struct {
	Version     string       `json:"version"`
	Checkpoints []Checkpoint `json:"checkpoints"`
}

type Checkpoint struct {
	ID                 string   `json:"id"`
	Domain             string   `json:"domain"`
	Title              string   `json:"title"`
	Priority           string   `json:"priority"`
	RequiredForRelease bool     `json:"requiredForRelease"`
	CaseIDs            []string `json:"caseIds"`
}

type CheckpointCoverage struct {
	ID                 string   `json:"id"`
	Domain             string   `json:"domain"`
	Title              string   `json:"title"`
	Priority           string   `json:"priority"`
	RequiredForRelease bool     `json:"requiredForRelease"`
	Status             string   `json:"status"`
	CaseIDs            []string `json:"caseIds,omitempty"`
	MissingCaseIDs     []string `json:"missingCaseIds,omitempty"`
	NonPassingCaseIDs  []string `json:"nonPassingCaseIds,omitempty"`
}

type CoverageReport struct {
	CatalogVersion  string                    `json:"catalogVersion"`
	Checkpoints     []CheckpointCoverage      `json:"checkpoints"`
	DomainSummary   map[string]map[string]int `json:"domainSummary"`
	RequiredOpen    []string                  `json:"requiredOpen,omitempty"`
	AllRequiredPass bool                      `json:"allRequiredPass"`
}

func LoadCatalog(path string) (*Catalog, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var catalog Catalog
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, fmt.Errorf("decode catalog: %w", err)
	}
	if err := catalog.Validate(); err != nil {
		return nil, err
	}
	return &catalog, nil
}

func (catalog *Catalog) Validate() error {
	if catalog == nil {
		return fmt.Errorf("catalog is required")
	}
	if strings.TrimSpace(catalog.Version) == "" {
		return fmt.Errorf("catalog version is required")
	}
	seen := map[string]bool{}
	for _, checkpoint := range catalog.Checkpoints {
		if !caseIDPattern.MatchString(strings.TrimSpace(checkpoint.ID)) {
			return fmt.Errorf("checkpoint id %q must be a kebab-case domain.name", checkpoint.ID)
		}
		if seen[checkpoint.ID] {
			return fmt.Errorf("duplicate checkpoint id %q", checkpoint.ID)
		}
		seen[checkpoint.ID] = true
		if strings.TrimSpace(checkpoint.Domain) == "" || strings.TrimSpace(checkpoint.Title) == "" {
			return fmt.Errorf("checkpoint %q requires domain and title", checkpoint.ID)
		}
		if checkpoint.Priority != "P0" && checkpoint.Priority != "P1" && checkpoint.Priority != "P2" {
			return fmt.Errorf("checkpoint %q priority must be P0, P1, or P2", checkpoint.ID)
		}
		caseSeen := map[string]bool{}
		for _, caseID := range checkpoint.CaseIDs {
			if strings.TrimSpace(caseID) == "" {
				return fmt.Errorf("checkpoint %q has empty case id", checkpoint.ID)
			}
			if caseSeen[caseID] {
				return fmt.Errorf("checkpoint %q has duplicate case id %q", checkpoint.ID, caseID)
			}
			caseSeen[caseID] = true
		}
	}
	return nil
}

func ValidateCatalogCases(catalog *Catalog, cases []Case) error {
	if catalog == nil {
		return fmt.Errorf("catalog is required")
	}
	known := make(map[string]bool, len(cases))
	for _, evalCase := range cases {
		known[evalCase.ID] = true
	}
	mapped := make(map[string]bool)
	for _, checkpoint := range catalog.Checkpoints {
		for _, caseID := range checkpoint.CaseIDs {
			if !known[caseID] {
				return fmt.Errorf("checkpoint %q references unknown case %q", checkpoint.ID, caseID)
			}
			mapped[caseID] = true
		}
	}
	for _, evalCase := range cases {
		if !mapped[evalCase.ID] {
			return fmt.Errorf("case %q is not mapped to any catalog checkpoint", evalCase.ID)
		}
	}
	return nil
}

func EvaluateCoverage(catalog *Catalog, results []CaseResult) CoverageReport {
	report := CoverageReport{CatalogVersion: "", DomainSummary: map[string]map[string]int{}}
	if catalog == nil {
		return report
	}
	report.CatalogVersion = catalog.Version
	byID := make(map[string]CaseResult, len(results))
	for _, result := range results {
		byID[result.ID] = result
	}
	allRequiredPass := true
	for _, checkpoint := range catalog.Checkpoints {
		coverage := CheckpointCoverage{
			ID: checkpoint.ID, Domain: checkpoint.Domain, Title: checkpoint.Title,
			Priority: checkpoint.Priority, RequiredForRelease: checkpoint.RequiredForRelease,
			CaseIDs: append([]string(nil), checkpoint.CaseIDs...),
		}
		status := CoveragePass
		if len(checkpoint.CaseIDs) == 0 {
			status = CoverageNotTested
		} else {
			hasFail, hasFlaky, hasBlocked, hasMissing := false, false, false, false
			for _, caseID := range checkpoint.CaseIDs {
				result, ok := byID[caseID]
				if !ok {
					hasMissing = true
					coverage.MissingCaseIDs = append(coverage.MissingCaseIDs, caseID)
					continue
				}
				effectiveStatus := result.Status
				if effectiveStatus == "" {
					if result.Passed {
						effectiveStatus = "pass"
					} else {
						effectiveStatus = "fail"
					}
				}
				switch effectiveStatus {
				case "pass":
				case "blocked":
					hasBlocked = true
					coverage.NonPassingCaseIDs = append(coverage.NonPassingCaseIDs, caseID)
				case "flaky":
					hasFlaky = true
					coverage.NonPassingCaseIDs = append(coverage.NonPassingCaseIDs, caseID)
				default:
					hasFail = true
					coverage.NonPassingCaseIDs = append(coverage.NonPassingCaseIDs, caseID)
				}
			}
			switch {
			case hasFail:
				status = CoverageFail
			case hasFlaky:
				status = CoverageFlaky
			case hasBlocked:
				status = CoverageBlocked
			case hasMissing:
				status = CoverageNotTested
			default:
				status = CoveragePass
			}
		}
		coverage.Status = status
		report.Checkpoints = append(report.Checkpoints, coverage)
		if report.DomainSummary[checkpoint.Domain] == nil {
			report.DomainSummary[checkpoint.Domain] = map[string]int{}
		}
		report.DomainSummary[checkpoint.Domain][status]++
		if checkpoint.RequiredForRelease && status != CoveragePass {
			allRequiredPass = false
			report.RequiredOpen = append(report.RequiredOpen, checkpoint.ID)
		}
	}
	sort.Strings(report.RequiredOpen)
	report.AllRequiredPass = allRequiredPass
	return report
}

func CoverageMarkdown(report CoverageReport) string {
	var b strings.Builder
	b.WriteString("| 考点 | 领域 | 优先级 | 阻断 | 状态 | 关联用例 |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, checkpoint := range report.Checkpoints {
		required := "否"
		if checkpoint.RequiredForRelease {
			required = "是"
		}
		cases := strings.Join(checkpoint.CaseIDs, ", ")
		if cases == "" {
			cases = "—"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", checkpoint.ID, checkpoint.Domain, checkpoint.Priority, required, checkpoint.Status, cases)
	}
	return b.String()
}
