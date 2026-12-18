package evals

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"qiuqiu/internal/relationship"
)

var caseIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*\.[a-z0-9-]+$`)

var allowedSuites = map[string]bool{
	"baseline":   true,
	"boundary":   true,
	"regression": true,
	"fault":      true,
	"recovery":   true,
	"contract":   true,
}

func LoadCases(root string) ([]Case, error) {
	var cases []Case
	seen := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var evalCase Case
		if err := json.Unmarshal(body, &evalCase); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if err := evalCase.Validate(); err != nil {
			return fmt.Errorf("validate %s: %w", path, err)
		}
		if previous, exists := seen[evalCase.ID]; exists {
			return fmt.Errorf("duplicate eval case id %q in %s and %s", evalCase.ID, previous, path)
		}
		seen[evalCase.ID] = path
		cases = append(cases, evalCase)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	return cases, nil
}

func (evalCase Case) Validate() error {
	if evalCase.Version != SchemaVersion && evalCase.Version != LegacySchemaVersion {
		return fmt.Errorf("version must be %q or legacy %q", SchemaVersion, LegacySchemaVersion)
	}
	if !caseIDPattern.MatchString(strings.TrimSpace(evalCase.ID)) {
		return fmt.Errorf("id must be a kebab-case suite.name identifier")
	}
	if !allowedSuites[evalCase.Suite] {
		return fmt.Errorf("suite must be one of baseline, boundary, regression, fault, recovery, contract")
	}
	if priority := strings.TrimSpace(evalCase.Priority); priority != "" && priority != "P0" && priority != "P1" && priority != "P2" {
		return fmt.Errorf("priority must be P0, P1, or P2")
	}
	if evalCase.Trials < 0 || evalCase.Trials > 3 {
		return fmt.Errorf("trials must be between 1 and 3 (0 means default 1)")
	}
	if strings.TrimSpace(evalCase.Config.HomeTeam) == "" || strings.TrimSpace(evalCase.Config.AwayTeam) == "" {
		return fmt.Errorf("config homeTeam and awayTeam are required")
	}
	eventKeys := map[string]bool{}
	for _, step := range evalCase.Events {
		if strings.TrimSpace(step.Key) == "" {
			return fmt.Errorf("event key is required")
		}
		if eventKeys[step.Key] {
			return fmt.Errorf("duplicate event key %q", step.Key)
		}
		eventKeys[step.Key] = true
		if step.Corrects != "" && !eventKeys[step.Corrects] {
			return fmt.Errorf("event %q corrects unknown prior key %q", step.Key, step.Corrects)
		}
		if step.Revoke != "" && !eventKeys[step.Revoke] {
			return fmt.Errorf("event %q revokes unknown prior key %q", step.Key, step.Revoke)
		}
		if step.Cancel != "" && !eventKeys[step.Cancel] {
			return fmt.Errorf("event %q cancels unknown prior key %q", step.Key, step.Cancel)
		}
		if !step.ExpectError && step.Revoke == "" && step.Corrects == "" && step.Cancel == "" && strings.TrimSpace(step.Event.EventType) == "" {
			return fmt.Errorf("event %q eventType is required", step.Key)
		}
	}
	if evalCase.Stage != nil {
		for index, step := range evalCase.Stage.Steps {
			kind := strings.TrimSpace(step.Kind)
			if kind != string(relationship.SignalSessionOpened) && kind != string(relationship.SignalUserTurn) {
				return fmt.Errorf("stage step %d kind must be session_opened or user_turn", index)
			}
		}
	}
	if evalCase.Preferences != nil {
		level := strings.TrimSpace(evalCase.Preferences.Talkativeness)
		if level != "quiet" && level != "normal" && level != "active" {
			return fmt.Errorf("preferences.talkativeness must be quiet, normal, or active")
		}
	}
	if evalCase.VoiceStreaming != nil {
		switch evalCase.VoiceStreaming.Scenario {
		case "ordered", "tts_fallback", "interrupted":
		default:
			return fmt.Errorf("voiceStreaming.scenario must be ordered, tts_fallback, or interrupted")
		}
		if strings.TrimSpace(evalCase.VoiceStreaming.Reply) == "" {
			return fmt.Errorf("voiceStreaming.reply is required")
		}
	}
	turns := map[string]bool{}
	for _, turn := range evalCase.Turns {
		if strings.TrimSpace(turn.ID) == "" || strings.TrimSpace(turn.UserID) == "" {
			return fmt.Errorf("turn id and userId are required")
		}
		if turns[turn.ID] {
			return fmt.Errorf("duplicate turn id %q", turn.ID)
		}
		turns[turn.ID] = true
	}
	return nil
}

func FilterCases(cases []Case, suite string) []Case {
	suite = strings.TrimSpace(suite)
	if suite == "" || suite == "all" {
		return append([]Case(nil), cases...)
	}
	requested := map[string]bool{}
	for _, value := range strings.Split(suite, ",") {
		requested[strings.TrimSpace(value)] = true
	}
	var filtered []Case
	for _, evalCase := range cases {
		if requested[evalCase.Suite] {
			filtered = append(filtered, evalCase)
		}
	}
	return filtered
}
