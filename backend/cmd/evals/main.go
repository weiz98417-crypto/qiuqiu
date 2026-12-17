package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"qiuqiu/internal/evals"
)

func main() {
	casesDir := flag.String("cases", findCasesDir(), "directory containing versioned eval cases")
	suite := flag.String("suite", "all", "baseline, boundary, regression, fault, recovery, contract, a comma-separated list, or all")
	out := flag.String("out", "", "optional JSON report path (a sibling .md summary is written too)")
	catalogPath := flag.String("catalog", findCatalogPath(), "path to evals/catalog.json")
	gateMode := flag.String("gate", evals.GateExecutable, "gate mode: executable or full")
	flag.Parse()

	allCases, err := evals.LoadCases(*casesDir)
	if err != nil {
		fail(err)
	}
	catalog, err := evals.LoadCatalog(*catalogPath)
	if err != nil {
		fail(fmt.Errorf("load catalog %s: %w", *catalogPath, err))
	}
	if err := evals.ValidateCatalogCases(catalog, allCases); err != nil {
		fail(fmt.Errorf("validate catalog: %w", err))
	}
	cases := evals.FilterCases(allCases, *suite)
	if len(cases) == 0 {
		fail(fmt.Errorf("no cases selected for suite %q", *suite))
	}

	report := evals.Run(context.Background(), cases)
	report.GitRevision = gitRevision()
	report.ConfigHash = evalConfigHash()
	gate, coverage := evals.EvaluateGate(report, catalog, strings.TrimSpace(*gateMode))
	report.Gate = &gate
	report.Coverage = &coverage
	if err := evals.WriteReportFiles(*out, report); err != nil {
		fail(err)
	}
	if !gate.OK {
		os.Exit(1)
	}
}

func findCasesDir() string {
	for _, path := range []string{
		filepath.Join("evals", "cases"),
		filepath.Join("..", "evals", "cases"),
	} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
	}
	return filepath.Join("evals", "cases")
}

func findCatalogPath() string {
	for _, path := range []string{
		filepath.Join("evals", "catalog.json"),
		filepath.Join("..", "evals", "catalog.json"),
	} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return filepath.Join("evals", "catalog.json")
}

func evalConfigHash() string {
	keys := []string{"MIMO_API_KEY", "BREEZE_API_KEY", "DATABASE_URL", "QIUQIU_EVAL_REAL_PROVIDER", "QIUQIU_RUNTIME_TTS"}
	values := map[string]string{
		"goos":   os.Getenv("GOOS"),
		"goarch": os.Getenv("GOARCH"),
	}
	for _, key := range keys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			values[key] = "set"
		} else {
			values[key] = "unset"
		}
	}
	return evals.ConfigHash(values)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "evals:", err)
	os.Exit(2)
}

func gitRevision() string {
	output, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return string(output[:len(output)-1])
}
