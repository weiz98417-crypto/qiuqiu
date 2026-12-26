// Package encyclopedia 实现足球百科 RAG 层（第二知识层）：
// 承载 676 篇已核验足球长文、229 条 Wikidata 实体别名与卡片、72 小时足球 RSS 新闻流。
// 架构口径：
//   - 与 backend/internal/knowledge（121 条判罚策展快知识）分层共存；
//   - 双路召回（2-gram 全文 + pgvector 1024 维余弦）→ RRF 融合 → Qwen3-Reranker 精排；
//   - 向量或精排不可用时平滑降级，绝不中断主对话；
//   - 外部检索结果进入模型前必须经 Spotlighting nonce 包络防注入。
package encyclopedia

import (
	"context"
	"time"
)

const (
	EmbedDim               = 1024
	DefaultRerankThreshold = 0.2
	DefaultTopK            = 4
	NewsFreshWindow        = 72 * time.Hour
	NewsPurgeAge           = 30 * 24 * time.Hour
)

type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

type Doc struct {
	ID          int64     `json:"id"`
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Category    string    `json:"category"`
	DocType     string    `json:"docType"`
	League      string    `json:"league"`
	Tags        []string  `json:"tags"`
	Source      string    `json:"source"`
	Body        string    `json:"body"`
	ContentHash string    `json:"contentHash"`
	Status      string    `json:"status"`
	ChunkCount  int       `json:"chunkCount,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type Chunk struct {
	ID             int64     `json:"id"`
	DocID          int64     `json:"docId"`
	Kind           string    `json:"kind"`
	SourcePath     string    `json:"sourcePath"`
	DocTitle       string    `json:"docTitle"`
	SectionTitle   string    `json:"sectionTitle"`
	TitlePath      string    `json:"titlePath"`
	SectionNo      int       `json:"sectionNo"`
	PartNo         int       `json:"partNo"`
	ChunkNo        int       `json:"chunkNo"`
	CharStart      int       `json:"charStart"`
	CharEnd        int       `json:"charEnd"`
	ContextPrefix  string    `json:"contextPrefix"`
	Body           string    `json:"body"`
	Grams          string    `json:"grams"`
	League         string    `json:"league"`
	Tags           []string  `json:"tags"`
	EntityQID      string    `json:"entityQid,omitempty"`
	ContentHash    string    `json:"contentHash"`
	Embedding      []float32 `json:"-"`
	EmbeddingModel string    `json:"embeddingModel,omitempty"`
}

type Entity struct {
	QID           string         `json:"qid"`
	Kind          string         `json:"kind"`
	CanonicalName string         `json:"canonicalName"`
	Aliases       []string       `json:"aliases"`
	League        string         `json:"league"`
	FDTeamID      int            `json:"fdTeamId,omitempty"`
	TSDBTeamID    string         `json:"tsdbTeamId,omitempty"`
	Properties    map[string]any `json:"properties,omitempty"`
	SummaryCard   string         `json:"summaryCard,omitempty"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

type RSSFeed struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	Enabled       bool       `json:"enabled"`
	LastFetchedAt *time.Time `json:"lastFetchedAt,omitempty"`
	LastStatus    string     `json:"lastStatus"`
	LastError     string     `json:"lastError"`
}

type NewsItem struct {
	ID             int64     `json:"id"`
	SourceFeed     string    `json:"sourceFeed"`
	URL            string    `json:"url"`
	URLHash        string    `json:"urlHash"`
	Title          string    `json:"title"`
	TitleHash      string    `json:"titleHash"`
	SummaryZH      string    `json:"summaryZh"`
	Grams          string    `json:"grams"`
	LeagueTags     []string  `json:"leagueTags"`
	PublishedAt    time.Time `json:"publishedAt"`
	Embedding      []float32 `json:"-"`
	EmbeddingModel string    `json:"embeddingModel,omitempty"`
}

type SearchHit struct {
	SourceKind    string    `json:"sourceKind"` // "encyclopedia" | "entity" | "news"
	ChunkID       int64     `json:"chunkId,omitempty"`
	DocID         int64     `json:"docId,omitempty"`
	SourcePath    string    `json:"sourcePath"`
	TitlePath     string    `json:"titlePath"`
	ContextPrefix string    `json:"contextPrefix,omitempty"`
	Body          string    `json:"body"`
	CharStart     int       `json:"charStart,omitempty"`
	CharEnd       int       `json:"charEnd,omitempty"`
	URL           string    `json:"url,omitempty"`
	PublishedAt   time.Time `json:"publishedAt,omitempty"`
	RRFScore      float64   `json:"rrfScore"`
	RerankScore   float64   `json:"rerankScore"`
	FinalScore    float64   `json:"finalScore"`
}

type CitationRef struct {
	SourceKind string  `json:"sourceKind"`
	SourcePath string  `json:"sourcePath"`
	TitlePath  string  `json:"titlePath"`
	CharStart  int     `json:"charStart,omitempty"`
	CharEnd    int     `json:"charEnd,omitempty"`
	Score      float64 `json:"score"`
}

type SearchResult struct {
	Hits           []SearchHit   `json:"hits"`
	Citations      []CitationRef `json:"citations"`
	ResolvedEntity *Entity       `json:"resolvedEntity,omitempty"`
	Degraded       bool          `json:"degraded"`
	DegradeReason  string        `json:"degradeReason,omitempty"`
	NoMatch        bool          `json:"noMatch"`
	RerankUsed     bool          `json:"rerankUsed"`
}

type EvalRun struct {
	ID          string         `json:"id"`
	Suite       string         `json:"suite"`
	Status      string         `json:"status"`
	Total       int            `json:"total"`
	Passed      int            `json:"passed"`
	HitAt4      float64        `json:"hitAt4"`
	MRR         float64        `json:"mrr"`
	Details     map[string]any `json:"details"`
	TriggeredBy string         `json:"triggeredBy"`
	CreatedAt   time.Time      `json:"createdAt"`
	FinishedAt  *time.Time     `json:"finishedAt,omitempty"`
}
