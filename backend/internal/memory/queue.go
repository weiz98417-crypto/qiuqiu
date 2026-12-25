package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"qiuqiu/internal/privacy"
)

// Audit reason codes persisted to memory_extraction_audit for every extraction
// decision (ADR-0006: the fact-first culture applies to memory too).
const (
	ReasonAccepted            = "accepted"
	ReasonRejectedInvalid     = "rejected_invalid"
	ReasonRejectedLowImport   = "rejected_low_importance"
	ReasonBacklogged          = "backlogged"
	ReasonBacklogPutFailed    = "backlog_put_failed"
	ReasonReplayedFromBacklog = "replayed_from_backlog"
	ReasonPayloadMarshal      = "payload_marshal_failed"
)

// ExtractionAudit is one auditable extraction decision. The importance and
// ledger sequence are the enqueue-time values; Memobase never rewrites them.
type ExtractionAudit struct {
	MomentID       string
	UserID         string
	Kind           MomentKind
	Importance     float64
	LedgerSequence int64
	ReasonCode     string
	Detail         string
	CreatedAt      time.Time
}

// ReflectionAudit records one reflection beat (post-match or idle): what the
// portrait refresh observed and which ledger sequences it cites.
type ReflectionAudit struct {
	RunKey         string
	UserID         string
	MatchID        string
	Trigger        string
	Insight        string
	CitedSequences []int64
	Status         string
	Detail         string
	CreatedAt      time.Time
}

// AuditSink persists extraction decisions locally.
type AuditSink interface {
	RecordExtraction(ctx context.Context, entry ExtractionAudit) error
}

// ReflectionSink persists reflection beats locally.
type ReflectionSink interface {
	RecordReflection(ctx context.Context, entry ReflectionAudit) error
}

// BacklogEntry is a serialized chat blob waiting for Memobase to come back.
type BacklogEntry struct {
	ID            int64
	UserID        string
	Payload       []byte
	Attempts      int
	NextAttemptAt time.Time
	Status        string
}

type BacklogRecovery struct {
	Requested int `json:"requested"`
	Replayed  int `json:"replayed"`
	Retryable int `json:"retryable"`
	Blocked   int `json:"blocked"`
	Deferred  int `json:"deferred"`
}

type BacklogRecoveryStatus struct {
	Available bool `json:"available"`
	Pending   int  `json:"pending"`
	Due       int  `json:"due"`
	Parked    int  `json:"parked"`
}

// BacklogStore is the local table Memobase outages drain into.
// The method is PutBacklog (not Put) so one concrete type can implement both
// BacklogStore and PortraitOverlayStore, whose Put has a different signature.
type BacklogStore interface {
	PutBacklog(ctx context.Context, entry BacklogEntry) (int64, error)
	Due(ctx context.Context, limit int) ([]BacklogEntry, error)
	MarkReplayed(ctx context.Context, id int64) error
	// MarkFailed stores the incremented attempt count; the store flips the
	// row to a terminal status after MaxBacklogAttempts.
	MarkFailed(ctx context.Context, id int64, attempts int, nextAttemptAt time.Time, lastError string) error
}

// MaxBacklogAttempts bounds backlog retries before a row is parked as failed.
const MaxBacklogAttempts = 10

// Queue fronts a Memobase adapter with the async write path from ADR-0006:
// Observe never blocks a watch turn (bounded channel, drainer goroutine) and
// outages drain into the local backlog. The write itself gets exactly one
// inline attempt — the first failure hands the moment to the persistent
// backlog (backlog-first) instead of sleeping the drainer shared by every
// user. The open-thread ledger (C2) stays local: Threads/AppendThread
// delegate to the ThreadStore behind WithThreads instead of Memobase.
type Queue struct {
	adapter     *Memobase
	audit       AuditSink
	reflections ReflectionSink
	backlog     BacklogStore
	threads     ThreadStore
	portraits   PortraitOverlayStore
	// citationStore 是反思引用序列的持久化面(agent-internals 3.5):有 PG
	// 时写穿+消费走库(重启审计链不断),nil 退回内存 map(现状行为)。
	citationStore          CitationStore
	reflectionStore        ReflectionStore
	reflectionSource       func(context.Context) ([]Moment, error)
	reflectionMatchSource  func(context.Context) ([]string, error)
	reflectionSourceCommit func(context.Context) error
	userBarrier            func(context.Context, string, func(context.Context) error) error
	deletedUsers           sync.Map
	vectorWrites           sync.WaitGroup

	// 向量召回路（openspec/changes/semantic-memory）：双路之一，任何故障
	// 弃权即现状行为。
	vectorStore VectorMomentStore
	embedder    Embedder
	// 召回时序衰减（memory-recall-fusion）：向量路按 score×exp(-age/τ) 重
	// 排，0=关（默认）。
	recallDecayDays float64

	// 画像冲突操作集（portrait-maintenance 阶段一）：判定器 + 权威层存储
	// 合成维护器；判定器缺席时新主张盲 ADD（现状行为）。
	portraitOps PortraitOpDecider
	// 衰减窗口天数（阶段二按年龄巩固）：<=0 或存储缺席即关闭。零值默认
	// 关闭，由 main.go 按 config 注入。
	portraitDecayDays int
	maintainer        *PortraitMaintainer
	// writebackReviewer 是写回 dry-run 审查（memory-scoring 8.3）：nil =
	// 直落（现状）。
	writebackReviewer PortraitWritebackReviewer

	// 待合并主张账本：与 citations 同款有界纪律（best-effort 反思提示，
	// 绝不是正确性数据）。
	claims     map[string][]PortraitClaim
	claimOrder []string

	items chan enqueueItem
	// vectorSlots 是向量嵌身的并发上限(agent-internals 3.5b):事件风暴下
	// 裸 goroutine 无界，超限放弃本次索引写入。
	vectorSlots  chan struct{}
	dropped      atomic.Int64
	backlogBatch int

	pendingMu       sync.Mutex
	citations       map[string][]int64
	citationOrder   []string
	recentMatchEnds map[string]time.Time
	// pendingImportance 是「自上次 Reflection beat 以来新增 moment 的
	// importance 累计」（memory-scoring 8.2）：idle 节奏内只反映「有新
	// 料」的用户，低活跃用户由 main 侧 fallback 轮兜底。有界纪律与
	// citations 同款（满员逐出最旧）。
	pendingImportance        map[string]float64
	pendingImportanceInOrder []string
	// userMatches 是反思归因（reflection-attribution）：每个用户最近互动
	// 过的比赛，插入序、最新的在尾部。只服务 post_match 审计标签，是
	// best-effort 提示而非正确性数据，与 citations 同样的有界纪律。
	userMatches map[string][]string
	matchOrder  []string

	// Console health (ADR-0008 overview memory cell): a bounded tail of the
	// extraction decisions recorded by this process plus a live count of the
	// moments currently waiting in the Memobase outage backlog.
	healthMu       sync.Mutex
	auditTail      []AuditRow
	backlogPending atomic.Int64
	backlogMu      sync.Mutex
}

type enqueueItem struct {
	moment     Moment
	reasonCode string // empty means proceed to extraction
}

// QueueOption tunes the drainer.
type QueueOption func(*Queue)

// WithBacklogBatch sets how many due backlog rows one drain cycle replays.
func WithBacklogBatch(size int) QueueOption {
	return func(q *Queue) {
		if size >= 1 {
			q.backlogBatch = size
		}
	}
}

// WithRecallDecay 启用向量路的时序衰减重排（memory-recall-fusion）：
// weight = cosine × exp(-age/τ)，days≤0 表示关闭。只影响向量路内部顺序，
// adapter 路保序不动。
func WithRecallDecay(days float64) QueueOption {
	return func(q *Queue) {
		if days > 0 {
			q.recallDecayDays = days
		}
	}
}

// WithReflections attaches the reflection audit sink.
// CitationStore 是待反思引用序列的持久化接缝(PostgresRecords 实现);
// 与 ThreadStore 同模式的能力断言,缺位退回内存。
type CitationStore interface {
	AppendCitation(ctx context.Context, userID string, sequence int64) error
	TakeCitations(ctx context.Context, userID string) ([]int64, error)
	ListCitationUsers(ctx context.Context) ([]string, error)
}

// WithCitationStore 挂引用序列持久化;nil 忽略。
func WithCitationStore(store CitationStore) QueueOption {
	return func(q *Queue) {
		if store != nil {
			q.citationStore = store
		}
	}
}

func WithReflections(sink ReflectionSink) QueueOption {
	return func(q *Queue) {
		if sink != nil {
			q.reflections = sink
		}
	}
}

// WithThreads attaches the local open-thread store (C2). When absent,
// Threads degrades to the adapter (ErrNotSupported on Memobase).
func WithThreads(store ThreadStore) QueueOption {
	return func(q *Queue) {
		if store != nil {
			q.threads = store
		}
	}
}

// WithPortraitOverlays attaches the local portrait override store (C3, the
// 球球懂我 page). When absent, Portrait still works but user edits and
// deletion tombstones have nowhere to live, so the C3 mutations report
// ErrNotSupported.
func WithPortraitOverlays(store PortraitOverlayStore) QueueOption {
	return func(q *Queue) {
		if store != nil {
			q.portraits = store
		}
	}
}

// WithPortraitOps attaches the conflict-op decider (portrait-maintenance 阶段
// 一). Only effective together with a portrait overlay store: the two compose
// into the maintainer Reflection uses to land new claims. Absent decider =
// blind ADD (现状行为；success criteria 的删除测试).
func WithPortraitOps(decider PortraitOpDecider) QueueOption {
	return func(q *Queue) {
		if decider != nil {
			q.portraitOps = decider
		}
	}
}

// WithPortraitDecay sets the age-based decay window (days) for the phase-two
// sweep at the Reflection tail; <=0 disables the sweep.
func WithPortraitDecay(days int) QueueOption {
	return func(q *Queue) {
		q.portraitDecayDays = days
	}
}

// WithWritebackReviewer attaches the writeback dry-run reviewer
// (memory-scoring 8.3); nil = 写回直落（现状）。
func WithWritebackReviewer(reviewer PortraitWritebackReviewer) QueueOption {
	return func(q *Queue) {
		if reviewer != nil {
			q.writebackReviewer = reviewer
		}
	}
}

// WithVectorRecall 启用 pgvector 召回路（openspec/changes/semantic-memory）：
// Observe 异步嵌 Moment；Recall 融合画像、内容精确和向量检索。store 或 embedder
// 为 nil 即不启用（行为=现状）。
func WithVectorRecall(store VectorMomentStore, embedder Embedder) QueueOption {
	return func(q *Queue) {
		if store != nil && embedder != nil {
			q.vectorStore = store
			q.embedder = embedder
		}
	}
}

// Embedder 是向量召回路的嵌入能力接缝；internal/embedding.Client 结构性
// 满足，测试用桩。
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// 向量路的两个独立预算：嵌入/检索本地 Ollama 毫秒级，200ms 覆盖抖动；
// 超时即弃权（降级矩阵 Q12）。
const (
	vectorQueryTimeout = 200 * time.Millisecond
	vectorEmbedTimeout = 3 * time.Second
)

// NewQueue wires the async pipeline. audit and backlog may be nil (dev mode
// without Postgres): observations still flow but decisions are only logged.
func NewQueue(adapter *Memobase, audit AuditSink, backlog BacklogStore, options ...QueueOption) *Queue {
	queue := &Queue{
		adapter:           adapter,
		audit:             audit,
		backlog:           backlog,
		items:             make(chan enqueueItem, queueCapacity),
		backlogBatch:      20,
		citations:         make(map[string][]int64),
		recentMatchEnds:   make(map[string]time.Time),
		userMatches:       make(map[string][]string),
		claims:            make(map[string][]PortraitClaim),
		pendingImportance: make(map[string]float64),
		vectorSlots:       make(chan struct{}, 8),
	}
	for _, option := range options {
		if option != nil {
			option(queue)
		}
	}
	// 权威层存储在位即建维护器：判定器缺席=盲 ADD（现状行为，success
	// criteria 的删除测试），存储缺席=无从落地。维护器经 portraitAuditSink
	// 把操作判定送进与提取判定同一条 recordAudit 路径（账本 + console
	// health tail 一起进）。
	if queue.portraits != nil {
		queue.maintainer = NewPortraitMaintainer(queue.portraits, queue.portraitOps, queue.portraitAuditSink(), queue.writebackReviewer)
	}
	return queue
}

// queueCapacity bounds the in-flight observation buffer; overflow is counted
// and logged, never allowed to block a turn.
const queueCapacity = 256

// Bounds keeping the drainer's in-process ledgers memory-flat no matter how
// many users or matches a long-running process sees:
const (
	// maxCitationUsers caps how many users may hold untaken citation
	// ledgers at once; the longest-unreflected users are evicted first
	// (citations are best-effort reflection hints, never correctness data).
	maxCitationUsers = 256
	// maxRecentMatchEnds caps the pending match-end ledger the same way;
	// the earliest-ended matches are dropped first.
	maxRecentMatchEnds = 256
	// maxUserMatches bounds the per-user match attribution window (most
	// recent kept).
	maxUserMatches = 8
)

// BacklogRetryDelay paces backlog replay: 30s, 1m, 2m, ... capped at 10m.
// It is the only retry backoff left: the drainer itself writes once and
// hands failures to the backlog, whose replays this curve spaces out.
func BacklogRetryDelay(attempts int) time.Duration {
	if attempts <= 0 {
		return 30 * time.Second
	}
	delay := 30 * time.Second
	for attempts > 1 && delay < 10*time.Minute {
		delay *= 2
		attempts--
	}
	if delay > 10*time.Minute {
		delay = 10 * time.Minute
	}
	return delay
}

// Observe enqueues without ever touching the network or the database on the
// turn path; validation decisions are audited by the drainer instead. 向量路
// 独立于 Memobase：有效时刻在入队旁路异步嵌写 pgvector（fail-soft）。
func (q *Queue) Observe(_ context.Context, moment Moment) error {
	if q == nil {
		return nil
	}
	if _, deleted := q.deletedUsers.Load(moment.UserID); deleted {
		return nil
	}
	empty := strings.TrimSpace(moment.UserID) == "" || strings.TrimSpace(moment.Content) == ""
	moment.Importance = clamp01(moment.Importance)
	if moment.OccurredAt.IsZero() {
		moment.OccurredAt = time.Now().UTC()
	}
	if matchID := strings.TrimSpace(moment.MatchID); !empty && matchID != "" {
		q.rememberUserMatch(moment.UserID, matchID)
	}
	if !empty {
		// 8.2 重要性累计：idle 反思触发阈值的新料账（ReflectNow 取出清零）。
		q.recordPendingImportance(moment.UserID, moment.Importance)
	}
	if !empty && moment.Importance >= MinExtractionImportance {
		q.observeVector(moment)
	}
	if !empty && moment.Kind == MomentUserFact {
		// 权威层维护素材：用户自述的长期主张进待合并账本，由下一次
		// Reflection beat 经冲突操作集并入 portrait_overlays（与 Memobase
		// 提取互不相干，本地权威层独立存在）。
		q.trackClaim(moment.UserID, PortraitClaim{
			Topic:    PortraitClaimTopic,
			SubTopic: PortraitClaimSubTopic,
			Content:  moment.Content,
		})
	}
	if !empty && q.reflectionStore != nil {
		q.enqueue(enqueueItem{moment: moment})
		return nil
	}
	if !q.adapter.Configured() {
		return nil
	}
	if empty {
		q.enqueue(enqueueItem{moment: moment, reasonCode: ReasonRejectedInvalid})
		return nil
	}
	if moment.Importance < MinExtractionImportance {
		q.enqueue(enqueueItem{moment: moment, reasonCode: ReasonRejectedLowImport})
		return nil
	}
	if moment.LedgerSequence > 0 {
		q.trackCitation(moment.UserID, moment.LedgerSequence)
	}
	select {
	case q.items <- enqueueItem{moment: moment}:
	default:
		q.dropped.Add(1)
		log.Printf("memory: observation queue full, dropped moment for user %q (total dropped %d)", moment.UserID, q.dropped.Load())
	}
	return nil
}

// observeVector 异步嵌 Moment 落向量库：失败重试一次后放弃，绝不阻塞回合。
// 内容精确检索也依赖这次写入；写入失败时不能保证两种检索含有该素材。
func (q *Queue) observeVector(moment Moment) {
	if q.vectorStore == nil || q.embedder == nil {
		return
	}
	// 并发上限(agent-internals 3.5b):裸 goroutine 在事件风暴下无界——
	// 信号量收口，超限时放弃本次嵌入与索引写入。
	select {
	case q.vectorSlots <- struct{}{}:
	default:
		log.Printf("memory: vector path saturated, dropping index write for user %q", moment.UserID)
		return
	}
	q.vectorWrites.Go(func() {
		defer func() { <-q.vectorSlots }()
		for attempt := 0; attempt < 2; attempt++ {
			embedCtx, cancel := context.WithTimeout(context.Background(), vectorEmbedTimeout)
			var vector []float32
			err := q.withUserBarrier(embedCtx, moment.UserID, func(guarded context.Context) error {
				var embedErr error
				vector, embedErr = q.embedder.Embed(guarded, moment.Content)
				return embedErr
			})
			cancel()
			if err == nil {
				storeCtx, storeCancel := context.WithTimeout(context.Background(), vectorEmbedTimeout)
				err = q.withUserBarrier(storeCtx, moment.UserID, func(guarded context.Context) error { return q.vectorStore.Store(guarded, moment, vector) })
				storeCancel()
				if err == nil {
					return
				}
			}
			if attempt == 0 {
				time.Sleep(500 * time.Millisecond)
			}
		}
		log.Printf("memory: vector path dropped index write for user %q", moment.UserID)
	})
}

func (q *Queue) WaitForVectorWrites() {
	if q != nil {
		q.vectorWrites.Wait()
	}
}

func (q *Queue) enqueue(item enqueueItem) {
	select {
	case q.items <- item:
	default:
		q.dropped.Add(1)
	}
}

// recall 融合画像、内容精确和向量检索。画像先应用本地覆盖与墓碑，
// 再保留本路排名；有瞬间命中时画像取上半配额，内容精确先于向量填余量。
// 各路按 content 去重，查询 embedding 故障时内容精确路仍可检索已存素材。
func (q *Queue) recall(ctx context.Context, query Query) []Recall {
	if q == nil {
		return nil
	}
	adapterConfigured := q.adapter.Configured()
	vectorEnabled := q.vectorStore != nil && q.embedder != nil
	if !adapterConfigured && q.portraits == nil && !vectorEnabled {
		return nil
	}
	limit := query.Limit
	if limit <= 0 {
		limit = defaultRecallLimit
	}
	// 8.1 两腿同代：衰减窗口对齐下发（向量腿 applyRecencyDecay 同源配置）。
	query.DecayDays = int(q.recallDecayDays)
	var adapterPath []Recall
	if q.portraits != nil {
		adapterPath = q.recallPortrait(ctx, query)
	} else if adapterConfigured {
		adapterPath = q.adapter.Recall(ctx, query)
	}
	var vectorPath []Recall
	var contentPath []Recall
	if vectorEnabled && strings.TrimSpace(query.Focus) != "" {
		// 第三腿（memory-recall-fusion）：Focus 原文作为内容精确通道，独立
		// 于 embedding——嵌不出来的稀有实体由它兜住，embedding 故障不影响
		// 本腿。模式转义在 store 侧（likeEscape）。
		contentCtx, contentCancel := context.WithTimeout(ctx, vectorQueryTimeout)
		if content, err := q.vectorStore.SearchByContent(contentCtx, query.UserID, query.Focus, limit); err != nil {
			log.Printf("memory: content recall degraded: %v", err)
		} else {
			contentPath = content
		}
		contentCancel()
		vecCtx, cancel := context.WithTimeout(ctx, vectorQueryTimeout)
		defer cancel()
		if vector, err := q.embedder.Embed(vecCtx, query.Focus); err == nil {
			if vectors, err := q.vectorStore.Search(vecCtx, query.UserID, vector, limit); err != nil {
				log.Printf("memory: vector recall search degraded: %v", err)
			} else {
				vectorPath = q.applyRecencyDecay(vectors)
			}
		} else {
			log.Printf("memory: vector recall embed degraded: %v", err)
		}
	}
	// 双路各取一半配额（adapter 保序在前）、按 content 去重；向量/内容路
	// 弃权或空手时 adapter 独享全量配额——弃权=现状，配额不得回退。
	// 内容精确命中置顶在向量段前部（同占 limit/2 的向量段配额）。
	seen := make(map[string]bool, limit)
	merged := make([]Recall, 0, limit)
	adapterQuota := limit
	if len(vectorPath) > 0 || len(contentPath) > 0 {
		adapterQuota = limit - limit/2
	}
	for _, recall := range adapterPath {
		if len(merged) >= adapterQuota {
			break
		}
		if seen[recall.Content] {
			continue
		}
		seen[recall.Content] = true
		merged = append(merged, recall)
	}
	for _, recall := range contentPath {
		if len(merged) >= limit {
			break
		}
		if seen[recall.Content] {
			continue
		}
		seen[recall.Content] = true
		merged = append(merged, recall)
	}
	for _, recall := range vectorPath {
		if len(merged) >= limit {
			break
		}
		if seen[recall.Content] {
			continue
		}
		seen[recall.Content] = true
		merged = append(merged, recall)
	}
	return merged
}

// applyRecencyDecay 重排向量路召回：weight = score × exp(-age/τ)。τ 由
// WithRecallDecay 配置（天），0=关。只动顺序，不丢条目。
func (q *Queue) applyRecencyDecay(recalls []Recall) []Recall {
	if len(recalls) < 2 {
		return recalls
	}
	type weighted struct {
		recall Recall
		weight float64
	}
	tau := time.Duration(q.recallDecayDays * 24 * float64(time.Hour))
	now := time.Now().UTC()
	items := make([]weighted, 0, len(recalls))
	for _, recall := range recalls {
		age := now.Sub(recall.OccurredAt)
		if age < 0 {
			age = 0
		}
		items = append(items, weighted{recall: recall, weight: recall.Score * math.Exp(-float64(age)/float64(tau))})
	}
	sort.SliceStable(items, func(a, b int) bool { return items[a].weight > items[b].weight })
	ordered := make([]Recall, len(items))
	for index, item := range items {
		ordered[index] = item.recall
	}
	return ordered
}

// Portrait is the single read path behind prompt injection: synthesis layered
// with the user's local edits, tombstones applied. It keeps the ErrUnavailable
// signal when neither Memobase nor any local overlay can contribute, so
// callers skip the block.
func (q *Queue) portrait(ctx context.Context, userID string) (Portrait, error) {
	if q == nil {
		return Portrait{}, ErrUnavailable
	}
	portrait := q.assemblePortrait(ctx, userID)
	if portrait.Block == "" && !q.adapter.Configured() {
		return Portrait{}, ErrUnavailable
	}
	return portrait, nil
}

// PortraitEntries is the user-page read of the same assembled portrait. It
// never fails: whatever survives degradation is shown.
func (q *Queue) PortraitEntries(ctx context.Context, userID string) ([]PortraitEntry, time.Time) {
	portrait, _ := q.Portrait(ctx, userID)
	return portrait.Entries, portrait.UpdatedAt
}

// assemblePortrait merges the Memobase synthesis with the local overlay
// layer. Every failure degrades to "less portrait", never to an error: the
// privacy tombstone hides everything, an unreachable adapter falls back to
// overlay-only entries, and an unreadable overlay store hides the portrait
// because remote synthesis cannot prove that local edits or tombstones permit it.
func (q *Queue) assemblePortrait(ctx context.Context, userID string) Portrait {
	if q == nil || strings.TrimSpace(userID) == "" {
		return Portrait{}
	}
	if q.portraits != nil {
		switch err := q.portraits.Check(ctx, userID); {
		case errors.Is(err, privacy.ErrDataDeleted), errors.Is(err, privacy.ErrDeletionInProgress):
			// Privacy lifecycle: the portrait vanishes from the very next
			// turn, regardless of what Memobase still holds.
			return Portrait{}
		case err != nil:
			log.Printf("memory: portrait privacy check for %q: %v", userID, err)
			return Portrait{}
		}
	}
	var entries []PortraitEntry
	var updatedAt time.Time
	if portrait, err := q.adapter.Portrait(ctx, userID); err == nil {
		entries = portrait.Entries
		updatedAt = portrait.UpdatedAt
	}
	if q.portraits != nil {
		overlays, err := q.portraits.CurrentPortrait(ctx, userID)
		if err != nil {
			log.Printf("memory: portrait overlays for %q: %v", userID, err)
			return Portrait{}
		}
		for _, overlay := range overlays {
			if !overlay.Deleted && overlay.UpdatedAt.After(updatedAt) {
				updatedAt = overlay.UpdatedAt
			}
		}
		entries = ResolvePortrait(entries, overlays)
	}
	if len(entries) == 0 {
		return Portrait{}
	}
	return Portrait{
		Block:     RenderPortraitBlock(entries, updatedAt),
		Entries:   entries,
		UpdatedAt: updatedAt,
	}
}

// SetPortraitEntry records the user's edit for one profile slot and
// best-effort forwards it to Memobase when the synthesis entry id is known.
// The local overlay decides what the next turn sees; the remote sync only
// helps the synthesis layer converge.
func (q *Queue) setPortraitEntry(ctx context.Context, userID, topic, subTopic, content, entryID string) (PortraitEntry, error) {
	if q == nil || q.portraits == nil {
		return PortraitEntry{}, ErrNotSupported
	}
	overlay, err := q.portraits.Put(ctx, userID, topic, subTopic, content)
	if err != nil {
		return PortraitEntry{}, err
	}
	q.syncProfileEntry(ctx, userID, entryID, func(ctx context.Context, mutator ProfileEntryMutator) error {
		return mutator.UpdateProfileEntry(ctx, userID, entryID, topic, subTopic, content)
	})
	return PortraitEntry{
		ID:        entryID,
		Topic:     overlay.Topic,
		SubTopic:  overlay.SubTopic,
		Content:   overlay.Content,
		UpdatedAt: overlay.UpdatedAt,
		Source:    PortraitSourceUser,
	}, nil
}

// ForgetPortraitEntry tombstones one profile slot. The tombstone is local and
// permanent (re-extraction cannot resurrect it into a prompt); the Memobase
// slot is deleted best-effort when its id is known.
func (q *Queue) forgetPortraitEntry(ctx context.Context, userID, topic, subTopic, entryID string) error {
	if q == nil || q.portraits == nil {
		return ErrNotSupported
	}
	if entryID == "" {
		if portrait, err := q.adapter.Portrait(ctx, userID); err == nil {
			for _, entry := range portrait.Entries {
				if entry.Topic == topic && entry.SubTopic == subTopic {
					entryID = entry.ID
					break
				}
			}
		}
	}
	if err := q.portraits.Delete(ctx, userID, topic, subTopic); err != nil {
		return err
	}
	q.syncProfileEntry(ctx, userID, entryID, func(ctx context.Context, mutator ProfileEntryMutator) error {
		return mutator.DeleteProfileEntry(ctx, userID, entryID)
	})
	return nil
}

// ForgetPortrait forgets every slot at once (whole-portrait delete). It
// tombstones synthesis slots and user-created overlay slots alike. Failures
// surface honestly: an unreachable adapter means the remote synthesis slots
// cannot be deleted, and reporting that as success would hide a half-done
// privacy deletion — callers map the error to a 5xx. Without a configured
// Memobase (dev) there is no remote half, so the local delete still runs.
func (q *Queue) forgetPortrait(ctx context.Context, userID string) error {
	if q == nil || q.portraits == nil {
		return ErrNotSupported
	}
	var portrait Portrait
	if q.adapter.Configured() {
		var err error
		if portrait, err = q.adapter.Portrait(ctx, userID); err != nil {
			return err
		}
	}
	seen := make(map[string]bool, len(portrait.Entries))
	for _, entry := range portrait.Entries {
		key := portraitKey(entry.Topic, entry.SubTopic)
		seen[key] = true
		if err := q.portraits.Delete(ctx, userID, entry.Topic, entry.SubTopic); err != nil {
			return err
		}
		if entry.ID != "" {
			q.syncProfileEntry(ctx, userID, entry.ID, func(ctx context.Context, mutator ProfileEntryMutator) error {
				return mutator.DeleteProfileEntry(ctx, userID, entry.ID)
			})
		}
	}
	overlays, err := q.portraits.CurrentPortrait(ctx, userID)
	if err != nil {
		return err
	}
	for _, overlay := range overlays {
		if overlay.Deleted {
			continue
		}
		if seen[portraitKey(overlay.Topic, overlay.SubTopic)] {
			continue
		}
		if err := q.portraits.Delete(ctx, userID, overlay.Topic, overlay.SubTopic); err != nil {
			return err
		}
	}
	return nil
}

// syncProfileEntry forwards a user mutation to Memobase through the
// ProfileEntryMutator seam; failures are logged, never surfaced — the overlay
// write above already fixed what the next turn sees.
func (q *Queue) syncProfileEntry(ctx context.Context, userID, entryID string, mutate func(context.Context, ProfileEntryMutator) error) {
	if entryID == "" || q.adapter == nil || !q.adapter.Configured() {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// The Memobase adapter is the concrete ProfileEntryMutator implementor;
	// a type assertion here would not even compile against the concrete type.
	if err := q.withUserBarrier(syncCtx, userID, func(guarded context.Context) error { return mutate(guarded, q.adapter) }); err != nil {
		log.Printf("memory: sync portrait entry %q for user %q: %v", entryID, userID, err)
	}
}

func (q *Queue) threadsForUser(ctx context.Context, userID string) ([]Thread, error) {
	if q == nil {
		return nil, ErrNotSupported
	}
	if q.threads != nil {
		return q.threads.OpenThreads(ctx, userID)
	}
	return q.adapter.Threads(ctx, userID)
}

// OpenThreads satisfies ThreadStore alongside Threads: without a local store
// the queue has nowhere to list threads from, so it degrades to
// ErrNotSupported (the Memobase adapter cannot list threads either).
func (q *Queue) openThreads(ctx context.Context, userID string) ([]Thread, error) {
	if q == nil || q.threads == nil {
		return nil, ErrNotSupported
	}
	return q.threads.OpenThreads(ctx, userID)
}

// AppendThread inserts one open-thread candidate via the local store; the
// write is best-effort on the caller side and never blocks a turn.
func (q *Queue) appendThread(ctx context.Context, thread Thread) (Thread, error) {
	if q == nil || q.threads == nil {
		return Thread{}, ErrNotSupported
	}
	return q.threads.AppendThread(ctx, thread)
}

// MarkThreadAddressed closes one open thread as answered.
func (q *Queue) MarkThreadAddressed(ctx context.Context, threadID string) error {
	if q == nil || q.threads == nil {
		return ErrNotSupported
	}
	return q.threads.MarkThreadAddressed(ctx, threadID)
}

// ExpireStaleThreads ages out open threads past the TTL and returns the
// expired rows for the audit trail.
func (q *Queue) ExpireStaleThreads(ctx context.Context, now time.Time, ttl time.Duration) ([]Thread, error) {
	if q == nil || q.threads == nil {
		return nil, ErrNotSupported
	}
	if ttl <= 0 {
		ttl = DefaultThreadTTL
	}
	return q.threads.ExpireStaleThreads(ctx, now, ttl)
}

// Run drains the queue until the context is canceled (single goroutine).
func (q *Queue) Run(ctx context.Context) {
	if q == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case item := <-q.items:
			q.process(ctx, item)
		}
	}
}

// process writes the moment with exactly one inline attempt (backlog-first):
// the first Observe/Flush failure hands the moment to the persistent backlog
// instead of sleeping this drainer — one user's Memobase jitter must not
// queue everyone else's moments behind a backoff. The backlog channel paces
// its own replays with BacklogRetryDelay; without a backlog store (dev mode
// without Postgres) the failure is audited and dropped after one attempt.
func (q *Queue) process(ctx context.Context, item enqueueItem) {
	if item.reasonCode != "" {
		q.recordAudit(ctx, rejectionAudit(item.moment, item.reasonCode))
		return
	}
	if ctx.Err() != nil {
		return
	}
	moment := item.moment
	if q.reflectionStore != nil {
		if err := q.withUserBarrier(ctx, moment.UserID, func(guarded context.Context) error {
			return q.reflectionStore.AddReflectionMoment(guarded, moment)
		}); err != nil {
			log.Printf("memory: stage reflection material: %v", err)
			return
		}
		return
	}
	if !q.adapter.Configured() || moment.Importance < MinExtractionImportance {
		return
	}
	if err := q.withUserBarrier(ctx, moment.UserID, func(guarded context.Context) error {
		return q.adapter.Observe(guarded, moment)
	}); err != nil {
		q.backlogMoment(ctx, moment, err)
		return
	}
	if err := q.withUserBarrier(ctx, moment.UserID, func(guarded context.Context) error {
		return q.adapter.Flush(guarded, moment.UserID)
	}); err != nil {
		q.backlogMoment(ctx, moment, err)
		return
	}
	q.recordAudit(ctx, ExtractionAudit{
		MomentID:       momentID(moment),
		UserID:         moment.UserID,
		Kind:           moment.Kind,
		Importance:     moment.Importance,
		LedgerSequence: moment.LedgerSequence,
		ReasonCode:     ReasonAccepted,
		CreatedAt:      time.Now().UTC(),
	})
	q.drainBacklog(ctx)
}

func (q *Queue) backlogMoment(ctx context.Context, moment Moment, cause error) {
	audit := ExtractionAudit{
		MomentID:       momentID(moment),
		UserID:         moment.UserID,
		Kind:           moment.Kind,
		Importance:     moment.Importance,
		LedgerSequence: moment.LedgerSequence,
		ReasonCode:     ReasonBacklogged,
		Detail:         errorText(cause),
		CreatedAt:      time.Now().UTC(),
	}
	if q.backlog == nil {
		q.recordAudit(ctx, audit)
		return
	}
	payload, err := q.adapter.chatBlobPayload(moment)
	if err != nil {
		audit.ReasonCode = ReasonPayloadMarshal
		audit.Detail = err.Error()
		q.recordAudit(ctx, audit)
		return
	}
	if _, err := q.backlog.PutBacklog(ctx, BacklogEntry{UserID: moment.UserID, Payload: payload}); err != nil {
		audit.ReasonCode = ReasonBacklogPutFailed
		audit.Detail = err.Error()
	} else {
		// Live backlog depth for Health(): the row now waits for Memobase.
		q.backlogPending.Add(1)
	}
	q.recordAudit(ctx, audit)
}

// drainBacklog replays due rows after a successful flush; replay failures
// re-schedule with BacklogRetryDelay until MaxBacklogAttempts.
func (q *Queue) drainBacklog(ctx context.Context) {
	if q.backlog == nil {
		return
	}
	q.backlogMu.Lock()
	defer q.backlogMu.Unlock()
	_, _ = q.recoverBacklogLocked(ctx, q.backlogBatch)
}

func (q *Queue) RecoverBacklog(ctx context.Context, limit int) (BacklogRecovery, error) {
	if q == nil || q.backlog == nil {
		return BacklogRecovery{}, ErrNotSupported
	}
	if q.adapter == nil || !q.adapter.Configured() {
		return BacklogRecovery{}, ErrUnavailable
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if !q.backlogMu.TryLock() {
		return BacklogRecovery{}, ErrRecoveryConflict
	}
	defer q.backlogMu.Unlock()
	return q.recoverBacklogLocked(ctx, limit)
}

func (q *Queue) BacklogRecoveryStatus(ctx context.Context) (BacklogRecoveryStatus, error) {
	status := BacklogRecoveryStatus{}
	if q == nil || q.backlog == nil {
		return status, nil
	}
	status.Available = q.adapter.Configured()
	if reader, ok := q.backlog.(interface {
		BacklogRecoveryStatus(context.Context) (BacklogRecoveryStatus, error)
	}); ok {
		stored, err := reader.BacklogRecoveryStatus(ctx)
		stored.Available = status.Available
		return stored, err
	}
	entries, err := q.backlog.Due(ctx, 100)
	status.Due = len(entries)
	status.Pending = max(status.Due, int(q.backlogPending.Load()))
	return status, err
}

func (q *Queue) recoverBacklogLocked(ctx context.Context, limit int) (BacklogRecovery, error) {
	result := BacklogRecovery{}
	entries, err := q.backlog.Due(ctx, limit)
	if err != nil {
		log.Printf("memory: read backlog: %v", err)
		return result, err
	}
	if limit < len(entries) {
		entries = entries[:limit]
	}
	return q.recoverBacklogEntries(ctx, entries)
}

func (q *Queue) recoverBacklogEntries(ctx context.Context, entries []BacklogEntry) (BacklogRecovery, error) {
	result := BacklogRecovery{}
	result.Requested = len(entries)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		operation := func(operationCtx context.Context) error {
			return q.withUserBarrier(operationCtx, entry.UserID, func(guarded context.Context) error {
				return q.replayBacklogEntry(guarded, entry)
			})
		}
		var replayErr error
		if store, supported := q.backlog.(interface {
			WithBacklogReplay(context.Context, int64, func(context.Context) error) error
		}); supported {
			replayErr = store.WithBacklogReplay(ctx, entry.ID, operation)
		} else {
			replayErr = operation(ctx)
		}
		if err := replayErr; err != nil {
			if errors.Is(err, ErrRecoveryConflict) {
				result.Deferred++
				continue
			}
			if errors.Is(err, privacy.ErrDataDeleted) || errors.Is(err, privacy.ErrDeletionInProgress) {
				result.Blocked++
				continue
			}
			q.failBacklog(ctx, entry, err)
			result.Retryable++
			continue
		}
		q.backlogPending.Add(-1)
		result.Replayed++
		kind, importance, sequence := decodeMomentFields(entry.Payload)
		q.recordAudit(ctx, ExtractionAudit{
			MomentID:       fmt.Sprintf("backlog:%d", entry.ID),
			UserID:         entry.UserID,
			Kind:           kind,
			Importance:     importance,
			LedgerSequence: sequence,
			ReasonCode:     ReasonReplayedFromBacklog,
			CreatedAt:      time.Now().UTC(),
		})
	}
	return result, nil
}

func (q *Queue) replayBacklogEntry(ctx context.Context, entry BacklogEntry) error {
	if err := q.adapter.insertPayload(ctx, entry.UserID, entry.Payload); err != nil {
		return err
	}
	if err := q.adapter.Flush(ctx, entry.UserID); err != nil {
		return err
	}
	return q.backlog.MarkReplayed(ctx, entry.ID)
}

func (q *Queue) failBacklog(ctx context.Context, entry BacklogEntry, cause error) {
	attempts := entry.Attempts + 1
	if err := q.backlog.MarkFailed(ctx, entry.ID, attempts, time.Now().UTC().Add(BacklogRetryDelay(attempts)), errorText(cause)); err != nil {
		log.Printf("memory: mark backlog %d failed: %v", entry.ID, err)
	}
}

func (q *Queue) recordAudit(ctx context.Context, entry ExtractionAudit) {
	if q == nil {
		return
	}
	q.rememberAuditTail(entry)
	if q.audit == nil {
		return
	}
	auditCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := q.audit.RecordExtraction(auditCtx, entry); err != nil {
		log.Printf("memory: record extraction audit: %v", err)
	}
}

// portraitAuditSink adapts q.recordAudit (ledger write plus in-process health
// tail) to the AuditSink seam the maintainer consumes; recordAudit already
// logs its own failures, so the adapter never errors.
func (q *Queue) portraitAuditSink() AuditSink {
	return auditSinkFunc(func(ctx context.Context, entry ExtractionAudit) error {
		q.recordAudit(ctx, entry)
		return nil
	})
}

// auditSinkFunc is the function-to-AuditSink adapter.
type auditSinkFunc func(ctx context.Context, entry ExtractionAudit) error

func (f auditSinkFunc) RecordExtraction(ctx context.Context, entry ExtractionAudit) error {
	return f(ctx, entry)
}

// rememberAuditTail keeps the last healthAuditTail decisions in-process so
// Health() can expose the audit tail read-only (ADR-0008), with or without a
// database-backed audit sink.
func (q *Queue) rememberAuditTail(entry ExtractionAudit) {
	q.healthMu.Lock()
	defer q.healthMu.Unlock()
	q.auditTail = append(q.auditTail, AuditRow{
		MomentID:   entry.MomentID,
		UserID:     entry.UserID,
		Kind:       entry.Kind,
		ReasonCode: entry.ReasonCode,
		Detail:     entry.Detail,
		CreatedAt:  entry.CreatedAt,
	})
	if len(q.auditTail) > healthAuditTail {
		q.auditTail = q.auditTail[len(q.auditTail)-healthAuditTail:]
	}
}

func rejectionAudit(moment Moment, reasonCode string) ExtractionAudit {
	return ExtractionAudit{
		MomentID:       momentID(moment),
		UserID:         moment.UserID,
		Kind:           moment.Kind,
		Importance:     moment.Importance,
		LedgerSequence: moment.LedgerSequence,
		ReasonCode:     reasonCode,
		CreatedAt:      time.Now().UTC(),
	}
}

// ReflectNow runs one reflection beat for a user: flush pending extractions,
// consolidate pending user claims into the authoritative portrait layer via
// the conflict op set, refresh the portrait, and persist an audit record
// citing the ledger sequences observed since the previous beat.
func (q *Queue) ReflectNow(ctx context.Context, userID, matchID, trigger string) (Portrait, error) {
	if q != nil && q.reflectionStore != nil {
		for {
			select {
			case item := <-q.items:
				q.process(ctx, item)
			default:
				goto staged
			}
		}
	staged:
		var task ReflectionTask
		var claimed bool
		err := q.withUserBarrier(ctx, userID, func(guarded context.Context) error {
			var claimErr error
			task, claimed, claimErr = q.reflectionStore.ClaimReflection(guarded, userID, matchID, trigger, time.Now().UTC())
			return claimErr
		})
		if err != nil {
			return Portrait{}, err
		}
		if !claimed {
			return q.Portrait(ctx, userID)
		}
		portrait, _, err := q.executeReflection(ctx, task, time.Now().UTC())
		return portrait, err
	}
	var portrait Portrait
	err := q.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var reflectErr error
		portrait, reflectErr = q.reflectNowLegacy(guarded, userID, matchID, trigger)
		return reflectErr
	})
	return portrait, err
}

func (q *Queue) reflectNowLegacy(ctx context.Context, userID, matchID, trigger string) (Portrait, error) {
	if q == nil || !q.adapter.Configured() {
		return Portrait{}, ErrUnavailable
	}
	status := "refreshed"
	detail := ""
	if err := q.adapter.Flush(ctx, userID); err != nil {
		status = "flush_failed"
		detail = errorText(err)
	}
	// 画像维护（portrait-maintenance 阶段一）：本 beat 累积的新主张经冲突
	// 操作集并入权威层。失败审计后继续——维护是尽力而为，绝不阻断
	// Reflection 主体（5.4 的 sleep-time 巩固沿用同一纪律）。
	q.consolidatePortraitClaims(ctx, userID)
	q.decayPortraitEntries(ctx, userID)
	portrait, portraitErr := q.adapter.Portrait(ctx, userID)
	if portraitErr != nil {
		if status == "refreshed" {
			status = "profile_unavailable"
		}
		detail = strings.TrimSpace(detail + " " + errorText(portraitErr))
	}
	cited := []int64(nil)
	if status == "refreshed" {
		_ = q.takePendingImportance(userID)
		cited = q.takeCitations(userID)
	}
	if q.reflections != nil {
		reflectionCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := q.reflections.RecordReflection(reflectionCtx, ReflectionAudit{
			RunKey:         reflectionRunKey(userID, matchID, trigger, cited),
			UserID:         userID,
			MatchID:        matchID,
			Trigger:        trigger,
			Insight:        firstPortraitLines(portrait.Block),
			CitedSequences: cited,
			Status:         status,
			Detail:         detail,
			CreatedAt:      time.Now().UTC(),
		})
		cancel()
		if err != nil {
			log.Printf("memory: record reflection audit: %v", err)
			q.restoreReflectionMaterial(userID, cited)
		}
	}
	return portrait, portraitErr
}

// NotifyMatchEnded records a finished match so the next reflection beat can
// run the post-match pass; safe to call from event callbacks. The ledger is
// bounded: beyond maxRecentMatchEnds the earliest-ended matches are dropped.
func (q *Queue) NotifyMatchEnded(matchID string) {
	if q == nil || strings.TrimSpace(matchID) == "" {
		return
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	q.recentMatchEnds[matchID] = time.Now().UTC()
	for len(q.recentMatchEnds) > maxRecentMatchEnds {
		oldestID := ""
		var oldest time.Time
		for id, endedAt := range q.recentMatchEnds {
			if oldestID == "" || endedAt.Before(oldest) {
				oldestID, oldest = id, endedAt
			}
		}
		delete(q.recentMatchEnds, oldestID)
	}
}

// TakeMatchEnds returns and clears recently ended match IDs.
func (q *Queue) TakeMatchEnds() []string {
	if q == nil {
		return nil
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	ended := make([]string, 0, len(q.recentMatchEnds))
	for matchID := range q.recentMatchEnds {
		ended = append(ended, matchID)
	}
	q.recentMatchEnds = make(map[string]time.Time)
	return ended
}

// ReflectImportanceThreshold 是 idle 反思的重要性累计门槛（memory-scoring
// 8.2）：两三条有价值 moment 即达标（0.5 级 ×3）。低于门槛的用户在常规
// idle 轮不再白跑（零新洞察的反思），main 侧 fallback 轮兜底低活跃用户。
const ReflectImportanceThreshold = 1.5

// recordPendingImportance 累计一个用户自上次 beat 以来的新料重要度；表满
// 逐出最旧（与 citations 同款有界纪律）。
func (q *Queue) recordPendingImportance(userID string, importance float64) {
	if importance <= 0 {
		return
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	if _, tracked := q.pendingImportance[userID]; !tracked {
		q.pendingImportanceInOrder = append(q.pendingImportanceInOrder, userID)
		for len(q.pendingImportanceInOrder) > maxCitationUsers {
			oldest := q.pendingImportanceInOrder[0]
			q.pendingImportanceInOrder = q.pendingImportanceInOrder[1:]
			delete(q.pendingImportance, oldest)
		}
	}
	q.pendingImportance[userID] += importance
}

// takePendingImportance 取出并清零一个用户的累计（beat 消费）。
func (q *Queue) takePendingImportance(userID string) float64 {
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	pending := q.pendingImportance[userID]
	delete(q.pendingImportance, userID)
	return pending
}

// PendingImportance 返回一个用户当前的新料重要度累计（idle 触发判定用）。
func (q *Queue) PendingImportance(userID string) float64 {
	if q == nil {
		return 0
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	return q.pendingImportance[userID]
}

// rememberUserMatch records one match the user interacted under, most recent
// last, bounded per user and across users (same best-effort discipline as
// citations). Repeated observations of the current match are collapsed.
func (q *Queue) rememberUserMatch(userID, matchID string) {
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	matches := q.userMatches[userID]
	if len(matches) > 0 && matches[len(matches)-1] == matchID {
		return
	}
	matches = append(matches, matchID)
	if len(matches) > maxUserMatches {
		matches = matches[len(matches)-maxUserMatches:]
	}
	if _, tracked := q.userMatches[userID]; !tracked {
		q.matchOrder = append(q.matchOrder, userID)
	}
	q.userMatches[userID] = matches
	for len(q.userMatches) > maxCitationUsers {
		oldest := q.matchOrder[0]
		q.matchOrder = q.matchOrder[1:]
		delete(q.userMatches, oldest)
	}
}

// RecentEndedMatchFor returns the most recently interacted match among the
// ones that just ended, or "" when the user watched none of them. The
// reflection beat uses this to label the post-match audit with the match the
// user actually watched instead of an arbitrary ended match.
func (q *Queue) RecentEndedMatchFor(userID string, ended []string) string {
	if q == nil || len(ended) == 0 {
		return ""
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	matches := q.userMatches[userID]
	if len(matches) == 0 {
		return ""
	}
	endedSet := make(map[string]bool, len(ended))
	for _, matchID := range ended {
		endedSet[matchID] = true
	}
	for index := len(matches) - 1; index >= 0; index-- {
		if endedSet[matches[index]] {
			return matches[index]
		}
	}
	return ""
}

// UsersForEndedMatch lists the users whose attribution window contains the
// given match (proactive-match-nodes: the fulltime review reminder is only
// created for users who actually watched the match).
func (q *Queue) UsersForEndedMatch(matchID string) []string {
	if q == nil || strings.TrimSpace(matchID) == "" {
		return nil
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	users := make([]string, 0, len(q.userMatches))
	for userID, matches := range q.userMatches {
		for _, watched := range matches {
			if watched == matchID {
				users = append(users, userID)
				break
			}
		}
	}
	return users
}

// ActiveUsers lists users with observations since their last reflection.
func (q *Queue) ActiveUsers() []string {
	if q == nil {
		return nil
	}
	q.pendingMu.Lock()
	usersByID := make(map[string]struct{}, len(q.citations))
	for userID := range q.citations {
		usersByID[userID] = struct{}{}
	}
	q.pendingMu.Unlock()
	if q.citationStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		persisted, err := q.citationStore.ListCitationUsers(ctx)
		cancel()
		if err == nil {
			for _, userID := range persisted {
				if strings.TrimSpace(userID) != "" {
					usersByID[userID] = struct{}{}
				}
			}
		}
	}
	users := make([]string, 0, len(usersByID))
	for userID := range usersByID {
		users = append(users, userID)
	}
	sort.Strings(users)
	return users
}

func WithReflectionStore(store ReflectionStore) QueueOption {
	return func(q *Queue) { q.reflectionStore = store }
}

func WithReflectionSource(source func(context.Context) ([]Moment, error)) QueueOption {
	return func(q *Queue) { q.reflectionSource = source }
}

func WithReflectionMatchSource(source func(context.Context) ([]string, error)) QueueOption {
	return func(q *Queue) { q.reflectionMatchSource = source }
}

func WithReflectionSourceCommit(commit func(context.Context) error) QueueOption {
	return func(q *Queue) { q.reflectionSourceCommit = commit }
}

func WithUserBarrier(barrier func(context.Context, string, func(context.Context) error) error) QueueOption {
	return func(q *Queue) { q.userBarrier = barrier }
}

func (q *Queue) withUserBarrier(ctx context.Context, userID string, operation func(context.Context) error) error {
	if q == nil || operation == nil {
		return ErrUnavailable
	}
	if _, deleted := q.deletedUsers.Load(userID); deleted {
		return privacy.ErrDataDeleted
	}
	if q.userBarrier != nil {
		return q.userBarrier(ctx, userID, operation)
	}
	return operation(ctx)
}

func (q *Queue) DropUserMemory(ctx context.Context, userID string) error {
	if q == nil {
		return nil
	}
	q.deletedUsers.Store(userID, struct{}{})
	if q.reflectionStore != nil {
		if err := q.reflectionStore.ForgetReflectionUser(ctx, userID); err != nil {
			return err
		}
	}
	for _, component := range []any{q.portraits, q.threads, q.vectorStore, q.audit, q.backlog} {
		if purger, exists := component.(UserMemoryPurger); exists {
			if err := purger.PurgeUser(ctx, userID); err != nil {
				return err
			}
		}
	}
	q.pendingMu.Lock()
	delete(q.citations, userID)
	delete(q.pendingImportance, userID)
	delete(q.userMatches, userID)
	delete(q.claims, userID)
	q.pendingImportanceInOrder = removeUserIndex(q.pendingImportanceInOrder, userID)
	q.matchOrder = removeUserIndex(q.matchOrder, userID)
	q.claimOrder = removeUserIndex(q.claimOrder, userID)
	q.forgetCitationUser(userID)
	q.pendingMu.Unlock()
	q.healthMu.Lock()
	audits := q.auditTail[:0]
	for _, audit := range q.auditTail {
		if audit.UserID != userID {
			audits = append(audits, audit)
		}
	}
	q.auditTail = audits
	q.healthMu.Unlock()
	return nil
}

func removeUserIndex(users []string, userID string) []string {
	retained := users[:0]
	for _, user := range users {
		if user != userID {
			retained = append(retained, user)
		}
	}
	return retained
}

func reflectionRunKey(userID, matchID, trigger string, cited []int64) string {
	values := make([]string, 0, len(cited))
	for _, sequence := range cited {
		values = append(values, fmt.Sprintf("%d", sequence))
	}
	return strings.Join([]string{userID, matchID, trigger, strings.Join(values, ",")}, "|")
}

func (q *Queue) restoreReflectionMaterial(userID string, cited []int64) {
	if q == nil {
		return
	}
	if q.citationStore != nil {
		for _, sequence := range cited {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := q.citationStore.AppendCitation(ctx, userID, sequence)
			cancel()
			if err != nil {
				log.Printf("memory: restore citation for %q seq %d: %v", userID, sequence, err)
			}
		}
		return
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	if len(cited) == 0 {
		return
	}
	if _, tracked := q.citations[userID]; !tracked {
		q.citationOrder = append(q.citationOrder, userID)
	}
	q.citations[userID] = append(q.citations[userID], cited...)
}

// forgetCitationUser drops a user from the insertion-order index once its
// ledger was taken (or evicted); keeps citationOrder as long as the map.
func (q *Queue) forgetCitationUser(userID string) {
	for index, pending := range q.citationOrder {
		if pending == userID {
			q.citationOrder = append(q.citationOrder[:index], q.citationOrder[index+1:]...)
			return
		}
	}
}

func (q *Queue) trackCitation(userID string, sequence int64) {
	// 持久化面(agent-internals 3.5):有 CitationStore 时写穿 PG——内存 map
	// 仅作 store 缺席时的兜底与 store 故障时的重试余量。
	if q.citationStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := q.citationStore.AppendCitation(ctx, userID, sequence); err != nil {
			log.Printf("memory: append citation for %q seq %d: %v", userID, sequence, err)
		} else {
			return
		}
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	if _, tracked := q.citations[userID]; !tracked {
		// citationOrder preserves insertion order so the bound below evicts
		// the longest-unreflected users instead of a random map entry.
		q.citationOrder = append(q.citationOrder, userID)
	}
	q.citations[userID] = append(q.citations[userID], sequence)
	const maxCitations = 64
	if len(q.citations[userID]) > maxCitations {
		q.citations[userID] = q.citations[userID][len(q.citations[userID])-maxCitations:]
	}
	for len(q.citations) > maxCitationUsers {
		oldest := q.citationOrder[0]
		q.citationOrder = q.citationOrder[1:]
		delete(q.citations, oldest) // no-op if takeCitations already removed it
	}
}

func (q *Queue) takeCitations(userID string) []int64 {
	// 持久化面(agent-internals 3.5):消费走 PG;故障降级内存兜底。
	if q.citationStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cited, err := q.citationStore.TakeCitations(ctx, userID)
		if err == nil {
			return cited
		}
		log.Printf("memory: take citations for %q: %v (falling back to memory)", userID, err)
	}
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	cited := q.citations[userID]
	delete(q.citations, userID)
	q.forgetCitationUser(userID)
	if len(cited) > 0 {
		return append([]int64(nil), cited...)
	}
	return nil
}

// Reflection 合并用户自述长期主张的固定槽位：判定器在同 topic 内做冲突
// 消解，槽位本身保持稳定（「支持A队」→「支持B队」落在同一槽）。
const (
	PortraitClaimTopic    = "preferences"
	PortraitClaimSubTopic = "user_stated"
)

// 与 citations 同款的有界纪律：主张是 best-effort 反思素材，超界逐出最早
// 用户/最旧主张，内存平坦。
const (
	maxClaimsPerUser = 16
)

// trackClaim records one pending claim; the oldest claim is dropped beyond
// maxClaimsPerUser and the longest-unreflected users are evicted whole.
func (q *Queue) trackClaim(userID string, claim PortraitClaim) {
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	if _, tracked := q.claims[userID]; !tracked {
		q.claimOrder = append(q.claimOrder, userID)
	}
	q.claims[userID] = append(q.claims[userID], claim)
	if len(q.claims[userID]) > maxClaimsPerUser {
		q.claims[userID] = q.claims[userID][len(q.claims[userID])-maxClaimsPerUser:]
	}
	for len(q.claims) > maxCitationUsers {
		oldest := q.claimOrder[0]
		q.claimOrder = q.claimOrder[1:]
		delete(q.claims, oldest)
	}
}

// takeClaims returns and clears the user's pending claims, insertion order.
func (q *Queue) takeClaims(userID string) []PortraitClaim {
	q.pendingMu.Lock()
	defer q.pendingMu.Unlock()
	claims := q.claims[userID]
	delete(q.claims, userID)
	for index, pending := range q.claimOrder {
		if pending == userID {
			q.claimOrder = append(q.claimOrder[:index], q.claimOrder[index+1:]...)
			break
		}
	}
	if len(claims) > 0 {
		return append([]PortraitClaim(nil), claims...)
	}
	return nil
}

// consolidatePortraitClaims lands every pending claim through the conflict op
// set. Without a maintainer (no overlay store, or no decider wired — the
// success criteria's deletion test) there is nothing to consolidate here.
func (q *Queue) consolidatePortraitClaims(ctx context.Context, userID string) {
	if q == nil || q.maintainer == nil {
		return
	}
	for _, claim := range q.takeClaims(userID) {
		consolidateCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		decision, err := q.maintainer.Consolidate(consolidateCtx, userID, claim)
		cancel()
		if err != nil {
			log.Printf("memory: portrait claim consolidate for user %q (%s/%s): %v", userID, claim.Topic, claim.SubTopic, err)
			continue
		}
		log.Printf("memory: portrait claim %s (target=%d) for user %q: %s", decision.Op, decision.TargetID, userID, decision.Reason)
	}
}

// decayPortraitEntries 是阶段二的 sleep-time 巩固：窗口（天）之外未被更新
// 主张续期的条目在 Reflection 尾部软封口——「确认」没有逐条信号面，按年龄
// 衰减、经 UPDATE 刷新 ValidFrom 天然续期（grilling 定案）。失败记审计后
// 继续，绝不阻断 beat。
func (q *Queue) decayPortraitEntries(ctx context.Context, userID string) {
	if q == nil || q.portraitDecayDays <= 0 || q.portraits == nil {
		return
	}
	decayCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	closed, err := q.portraits.DecayBefore(decayCtx, userID, q.portraitDecayDays)
	if err != nil {
		log.Printf("memory: portrait decay for user %q: %v", userID, err)
		q.recordAudit(ctx, ExtractionAudit{
			MomentID:   "portrait:decay:" + userID,
			UserID:     userID,
			Kind:       MomentUserFact,
			ReasonCode: "portrait_decay_skipped",
			Detail:     errorText(err),
			CreatedAt:  time.Now().UTC(),
		})
		return
	}
	if closed > 0 {
		q.recordAudit(ctx, ExtractionAudit{
			MomentID:   "portrait:decay:" + userID,
			UserID:     userID,
			Kind:       MomentUserFact,
			ReasonCode: "portrait_decay_applied",
			Detail:     fmt.Sprintf("closed=%d window_days=%d", closed, q.portraitDecayDays),
			CreatedAt:  time.Now().UTC(),
		})
	}
}

// momentID derives a stable audit identifier from the moment content.
func momentID(moment Moment) string {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(moment.UserID + "\x00" + string(moment.Kind) + "\x00" + moment.Content))
	return fmt.Sprintf("%s:%016x", moment.Kind, hash.Sum64())
}

func decodeMomentFields(payload []byte) (MomentKind, float64, int64) {
	var decoded struct {
		Fields struct {
			Kind           string  `json:"kind"`
			Importance     float64 `json:"importance"`
			LedgerSequence int64   `json:"ledger_sequence"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", 0, 0
	}
	return MomentKind(decoded.Fields.Kind), decoded.Fields.Importance, decoded.Fields.LedgerSequence
}

func firstPortraitLines(block string) string {
	if block == "" {
		return ""
	}
	lines := strings.Split(block, "\n")
	if len(lines) > 4 {
		lines = lines[:4]
	}
	return strings.Join(lines, "\n")
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var (
	_ Memories    = (*Queue)(nil)
	_ Memories    = (*Memobase)(nil)
	_ Memories    = (*Fake)(nil)
	_ ThreadStore = (*Queue)(nil)
	_ ThreadStore = (*Fake)(nil)
)

// ListMoments 把共同瞬间页(memory-surfacing 1.4/1.5)的列举请求转发给
// 向量路的 MomentLister 能力;缺位(无向量库/接口未实现)降级空列表——
// 页面静默隐藏,与 Threads 的降级纪律一致。
func (q *Queue) listMoments(ctx context.Context, userID string, limit, offset int) ([]Moment, error) {
	if q == nil {
		return nil, ErrNotSupported
	}
	if lister, ok := q.vectorStore.(MomentLister); ok {
		return lister.ListMoments(ctx, userID, limit, offset)
	}
	return nil, ErrNotSupported
}

// ForgetMoment 物理删除一条共同瞬间(用户侧「忘掉」),转发同上。
func (q *Queue) forgetMoment(ctx context.Context, userID, momentID string) error {
	if q == nil {
		return ErrNotSupported
	}
	if lister, ok := q.vectorStore.(MomentLister); ok {
		return lister.ForgetMoment(ctx, userID, momentID)
	}
	return ErrNotSupported
}

// vectorConcurrencyLimit 是向量嵌身 goroutine 的并发上限(3.5b):事件风暴
// 下裸 goroutine 无界；超限放弃本次索引写入，不保证内容精确路有该素材。
const vectorConcurrencyLimit = 8
