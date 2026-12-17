package contextasm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
)

var ErrContextOverflow = errors.New("context exceeds hard token budget")

const (
	DefaultTargetTokens = 2500
	DefaultHardTokens   = 4000
)

type Block struct {
	Name      string `json:"name"`
	Role      string `json:"role,omitempty"` // system or user
	Content   string `json:"content"`
	Protected bool   `json:"protected,omitempty"`
	Version   string `json:"version,omitempty"`
}

type Provenance struct {
	Version string `json:"version,omitempty"`
	Hash    string `json:"hash,omitempty"`
	Source  string `json:"source,omitempty"`
}

type Policy struct {
	TargetTokens int `json:"targetTokens"`
	HardTokens   int `json:"hardTokens"`
}

type SnapshotBlock struct {
	Name      string `json:"name"`
	Role      string `json:"role,omitempty"`
	Hash      string `json:"hash"`
	Tokens    int    `json:"tokens"`
	Protected bool   `json:"protected,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Version   string `json:"version,omitempty"`
}

type Snapshot struct {
	Hash          string          `json:"hash"`
	Blocks        []SnapshotBlock `json:"blocks"`
	TotalTokens   int             `json:"totalTokens"`
	TargetTokens  int             `json:"targetTokens"`
	HardTokens    int             `json:"hardTokens"`
	Trimmed       bool            `json:"trimmed,omitempty"`
	PromptBundle  Provenance      `json:"promptBundle,omitempty"`
}

type Result struct {
	Blocks      []Block  `json:"blocks"`
	SystemText  string   `json:"systemText"`
	UserText    string   `json:"userText"`
	Snapshot    Snapshot `json:"snapshot"`
	OverflowErr error    `json:"-"`
}

// EstimateTokens uses a conservative heuristic for mixed Chinese/English text.
func EstimateTokens(text string) int {
	score := 0.0
	for _, r := range text {
		if unicode.Is(unicode.Han, r) || r >= 0x2E80 {
			score += 1.5
		} else {
			score += 0.25
		}
	}
	return int(math.Ceil(score))
}

func normalizePolicy(policy Policy) Policy {
	if policy.TargetTokens <= 0 {
		policy.TargetTokens = DefaultTargetTokens
	}
	if policy.HardTokens <= 0 {
		policy.HardTokens = DefaultHardTokens
	}
	if policy.HardTokens < policy.TargetTokens {
		policy.HardTokens = policy.TargetTokens
	}
	return policy
}

// Assemble renders named context blocks under a token budget. Protected blocks
// are never trimmed. Non-protected blocks are trimmed in a fixed order
// (recent_turns, memories, relationship, affect) until under target; if the
// protected content alone exceeds the hard cap, ErrContextOverflow is returned.
func Assemble(blocks []Block, policy Policy, provenance Provenance) (Result, error) {
	policy = normalizePolicy(policy)
	working := make([]Block, len(blocks))
	copy(working, blocks)
	truncated := make([]bool, len(working))
	total := 0
	for _, block := range working {
		total += EstimateTokens(block.Content)
	}
	trimOrder := []string{"recent_turns", "memories", "relationship", "affect"}
	trimmed := false
	for _, name := range trimOrder {
		if total <= policy.TargetTokens {
			break
		}
		for index := range working {
			if total <= policy.TargetTokens {
				break
			}
			if working[index].Name != name || working[index].Protected {
				continue
			}
			original := working[index].Content
			runes := []rune(original)
			for total > policy.TargetTokens && len(runes) > 0 {
				runes = runes[:len(runes)/2]
				working[index].Content = strings.TrimSpace(string(runes))
				total = recountTokens(working)
				truncated[index] = true
				trimmed = true
			}
			if len(runes) == 0 && original != "" {
				working[index].Content = ""
				total = recountTokens(working)
				truncated[index] = true
				trimmed = true
			}
		}
	}
	// If still over target, clamp remaining non-protected blocks in order.
	if total > policy.TargetTokens {
		for index := range working {
			if total <= policy.TargetTokens {
				break
			}
			if working[index].Protected {
				continue
			}
			runes := []rune(working[index].Content)
			for total > policy.TargetTokens && len(runes) > 0 {
				runes = runes[:len(runes)/2]
				working[index].Content = strings.TrimSpace(string(runes))
				total = recountTokens(working)
				truncated[index] = true
				trimmed = true
			}
			if len(runes) == 0 && working[index].Content != "" {
				working[index].Content = ""
				total = recountTokens(working)
				truncated[index] = true
				trimmed = true
			}
		}
	}
	if total > policy.HardTokens {
		return Result{
			Blocks:      working,
			Snapshot:    buildSnapshot(working, truncated, total, policy, trimmed, provenance),
			OverflowErr: ErrContextOverflow,
		}, ErrContextOverflow
	}
	// If trimming non-protected blocks could not reach target but hard cap is
	// satisfied, protected content wins and overflow remains within hard cap.
	result := Result{
		Blocks:   working,
		Snapshot: buildSnapshot(working, truncated, total, policy, trimmed, provenance),
	}
	result.SystemText = renderRole(working, "system")
	result.UserText = renderRole(working, "user")
	return result, nil
}

func recountTokens(blocks []Block) int {
	total := 0
	for _, block := range blocks {
		total += EstimateTokens(block.Content)
	}
	return total
}

func renderRole(blocks []Block, role string) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		blockRole := block.Role
		if blockRole == "" {
			blockRole = "system"
		}
		if blockRole != role {
			continue
		}
		if strings.TrimSpace(block.Content) == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("[%s]\n%s", block.Name, block.Content))
	}
	return strings.Join(parts, "\n\n")
}

func buildSnapshot(blocks []Block, truncated []bool, total int, policy Policy, trimmed bool, provenance Provenance) Snapshot {
	snapshot := Snapshot{
		TotalTokens:  total,
		TargetTokens: policy.TargetTokens,
		HardTokens:   policy.HardTokens,
		Trimmed:      trimmed,
		PromptBundle: provenance,
	}
	for index, block := range blocks {
		sum := sha256.Sum256([]byte(block.Content))
		snapshot.Blocks = append(snapshot.Blocks, SnapshotBlock{
			Name:      block.Name,
			Role:      block.Role,
			Hash:      hex.EncodeToString(sum[:]),
			Tokens:    EstimateTokens(block.Content),
			Protected: block.Protected,
			Truncated: index < len(truncated) && truncated[index],
			Version:   block.Version,
		})
	}
	canonical, _ := json.Marshal(struct {
		Blocks       []SnapshotBlock `json:"blocks"`
		TotalTokens  int             `json:"totalTokens"`
		TargetTokens int             `json:"targetTokens"`
		HardTokens   int             `json:"hardTokens"`
		PromptBundle Provenance      `json:"promptBundle"`
	}{snapshot.Blocks, snapshot.TotalTokens, snapshot.TargetTokens, snapshot.HardTokens, snapshot.PromptBundle})
	sum := sha256.Sum256(canonical)
	snapshot.Hash = hex.EncodeToString(sum[:])
	return snapshot
}
