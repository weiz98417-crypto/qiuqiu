// Package knowledge 是知识域（第二事实域，ADR-0017）：repo 策展条目的
// 加载与检索。条目原文即答案锚——本包只做「检索命中」，绝不生成事实；
// embedding 缺席时自动退关键词单路（与语义记忆同一降级哲学）。
package knowledge

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// MinConfidence 低于它的条目不出答案——「不知道」好过「不太对」。
const MinConfidence = 0.6

// Embedder 是检索侧嵌入能力接缝（internal/embedding.Client 结构性满足）。
type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

type EmbedderIdentity interface {
	Model() string
	Dimension() int
}

type Entry struct {
	ID          string    `yaml:"id" json:"id"`
	Topics      []string  `yaml:"topics" json:"topics"`
	Answer      string    `yaml:"answer" json:"answer"`
	Source      string    `yaml:"source" json:"source"`
	Confidence  float64   `yaml:"confidence" json:"confidence"`
	EffectiveAt time.Time `yaml:"effective_at" json:"effective_at,omitempty"`
	// Triggers 是事件触发通道（knowledge-event-triggers）：命中即把条目
	// 作为判罚时刻的知识附句素材。仅判罚类事件类型。
	Triggers []string `yaml:"triggers" json:"triggers,omitempty"`
	// Quote 是织写锚：策展短引文，realizer 织写时必须引号原样携带（运行
	// 时 contains 守卫），失败降级确定性附句。带 triggers 的条目必填。
	Quote string `yaml:"quote" json:"quote,omitempty"`

	// 以下五字段是检索后处理参数学（knowledge-worldinfo，只抄 SillyTavern
	// World Info 算法思想，Go 自写）：默认值=现状行为（管道是可选层）。
	// Priority 预算裁剪序（越大越先占预算；全体同优先级时保持候选序，条目
	// 间有差值即按序重排）；InclusionGroup 互斥组（同组多条命中只活一个，
	// 默认空=不互斥）；StickyTurns/CooldownTurns 生命周期状态机（命中后
	// 保位/冷却 N 轮，默认 0=无状态）；Probability 触发概率 ∈(0,1]（默认
	// 1=必中；0 在归一化时视同 1——「禁用条目」请下架而非 p=0）。
	Priority       int     `yaml:"priority" json:"priority,omitempty"`
	InclusionGroup string  `yaml:"inclusion_group" json:"inclusionGroup,omitempty"`
	StickyTurns    int     `yaml:"sticky_turns" json:"stickyTurns,omitempty"`
	CooldownTurns  int     `yaml:"cooldown_turns" json:"cooldownTurns,omitempty"`
	Probability    float64 `yaml:"probability" json:"probability,omitempty"`
}

type Library struct {
	// store 是策展存储接缝（ADR-0017 修订：DB 为事实源）：非 nil 时 Reload
	// 从它换血条目快照；文件直读模式（无库降级）为 nil。
	store Store
	// entriesMu 守护 entries/triggerIdx 的换血（Reload 整体替换，读取方
	// 取快照后锁外迭代——切片只换不改，快照永远自洽）。
	entriesMu     sync.RWMutex
	reloadMu      sync.Mutex
	current       *knowledgeGeneration
	embedder      Embedder
	warmupMu      sync.Mutex
	warmupPending *knowledgeGeneration
	warmupSignal  chan struct{}
	warmupCancel  context.CancelFunc
	warmupStop    chan struct{}
	warmupWG      sync.WaitGroup
	closed        bool

	// cosThresholdOverride 是向量路余弦阈值的 config 覆盖(agent-internals
	// A3:阈值 config 化);nil = 默认 defaultCosThreshold。
	cosThresholdOverride *float64
}

type knowledgeGeneration struct {
	entries         []Entry
	triggerIdx      map[string][]int
	vectors         map[string][]float32
	vectorDimension int
	vectorReady     bool
	ready           chan struct{}
}

// Load 递归读取目录下全部 *.yaml 条目（子目录如 rules/、players/ 仅作
// 组织用途）；embedder 可为 nil（纯关键词检索）。
func Load(dir string, embedder Embedder) (*Library, error) {
	library := newLibrary(embedder)
	entries := make([]Entry, 0)
	err := filepath.WalkDir(dir, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".yaml") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("knowledge read %s: %w", path, err)
		}
		entry, err := parseEntryFile(path, raw)
		if err != nil {
			return err
		}
		entries = append(entries, entry)
		return nil
	})
	if err != nil {
		_ = library.Close()
		return nil, fmt.Errorf("knowledge dir: %w", err)
	}
	library.publishGeneration(entries)
	return library, nil
}

func newLibrary(embedder Embedder) *Library {
	library := &Library{embedder: embedder, warmupSignal: make(chan struct{}, 1), warmupStop: make(chan struct{})}
	if embedder == nil {
		return library
	}
	library.warmupWG.Add(1)
	go library.warmupLoop()
	return library
}

// NewStoreLibrary 从策展存储装载条目快照（DB 为事实源的运行时读）。
func NewStoreLibrary(ctx context.Context, store Store, embedder Embedder) (*Library, error) {
	if store == nil {
		return nil, fmt.Errorf("knowledge library: nil store")
	}
	library := newLibrary(embedder)
	library.store = store
	if err := library.Reload(ctx); err != nil {
		_ = library.Close()
		return nil, err
	}
	return library, nil
}

// Reload 从 store 重取条目并整体换血：运营台保存后调用，编辑即刻进入
// 运行时检索（关键词/向量双路与触发索引全部按新快照重建，语义不变）。
func (l *Library) Reload(ctx context.Context) error {
	if l == nil || l.store == nil {
		return fmt.Errorf("knowledge library: reload requires a store-backed library")
	}
	l.reloadMu.Lock()
	defer l.reloadMu.Unlock()
	records, err := l.store.List(ctx)
	if err != nil {
		return fmt.Errorf("knowledge reload: %w", err)
	}
	entries := make([]Entry, len(records))
	for i, record := range records {
		entries[i] = record.Entry
	}
	l.publishGeneration(entries)
	return nil
}

func (l *Library) publishGeneration(entries []Entry) {
	entries = cloneEntries(entries)
	generation := &knowledgeGeneration{
		entries:    entries,
		triggerIdx: buildTriggerIndex(entries),
		ready:      make(chan struct{}),
	}
	l.entriesMu.Lock()
	l.current = generation
	l.entriesMu.Unlock()
	if l.embedder == nil {
		close(generation.ready)
		return
	}
	l.requestWarmup(generation)
}

func cloneEntries(entries []Entry) []Entry {
	cloned := make([]Entry, len(entries))
	for i, entry := range entries {
		cloned[i] = cloneEntry(entry)
	}
	return cloned
}

func cloneEntry(entry Entry) Entry {
	entry.Topics = append([]string(nil), entry.Topics...)
	entry.Triggers = append([]string(nil), entry.Triggers...)
	return entry
}

func (l *Library) requestWarmup(generation *knowledgeGeneration) {
	l.warmupMu.Lock()
	if l.closed {
		l.warmupMu.Unlock()
		return
	}
	l.warmupPending = generation
	if l.warmupCancel != nil {
		l.warmupCancel()
	}
	l.warmupMu.Unlock()
	select {
	case l.warmupSignal <- struct{}{}:
	default:
	}
}

func (l *Library) warmupLoop() {
	defer l.warmupWG.Done()
	for {
		select {
		case <-l.warmupSignal:
			l.warmupMu.Lock()
			generation := l.warmupPending
			l.warmupPending = nil
			if generation == nil || l.closed {
				l.warmupMu.Unlock()
				continue
			}
			ctx, cancel := context.WithCancel(context.Background())
			l.warmupCancel = cancel
			l.warmupMu.Unlock()
			l.warmupGeneration(ctx, generation)
			cancel()
			l.warmupMu.Lock()
			l.warmupCancel = nil
			pending := l.warmupPending != nil && !l.closed
			l.warmupMu.Unlock()
			if pending {
				select {
				case l.warmupSignal <- struct{}{}:
				default:
				}
			}
		case <-l.warmupStop:
			return
		}
	}
}

func (l *Library) warmupGeneration(ctx context.Context, generation *knowledgeGeneration) {
	if len(generation.entries) == 0 || l.embedder == nil {
		close(generation.ready)
		return
	}
	const maxWorkers = 4
	workerCount := len(generation.entries)
	if workerCount > maxWorkers {
		workerCount = maxWorkers
	}
	type result struct {
		entry  Entry
		vector []float32
		err    error
	}
	warmCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan Entry)
	results := make(chan result, len(generation.entries))
	var workers sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				select {
				case <-warmCtx.Done():
					return
				case entry, ok := <-jobs:
					if !ok {
						return
					}
					itemCtx, itemCancel := context.WithTimeout(warmCtx, 3*time.Second)
					vector, err := l.embedder.Embed(itemCtx, strings.Join(entry.Topics, " "))
					itemCancel()
					results <- result{entry: entry, vector: vector, err: err}
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, entry := range generation.entries {
			select {
			case jobs <- entry:
			case <-warmCtx.Done():
				return
			}
		}
	}()
	go func() {
		workers.Wait()
		close(results)
	}()

	cache := make(map[string][]float32, len(generation.entries))
	dimension := 0
	completed := 0
	failed := false
	for item := range results {
		completed++
		if item.err != nil || len(item.vector) == 0 {
			failed = true
			cancel()
			continue
		}
		if dimension == 0 {
			dimension = len(item.vector)
		}
		if len(item.vector) != dimension {
			failed = true
			cancel()
			continue
		}
		cache[embeddingCacheKey(item.entry, l.embedder, len(item.vector))] = append([]float32(nil), item.vector...)
	}
	if !failed && completed == len(generation.entries) && warmCtx.Err() == nil {
		generation.vectors = cache
		generation.vectorDimension = dimension
		generation.vectorReady = true
	}
	close(generation.ready)
}

func embeddingCacheKey(entry Entry, embedder Embedder, dimensions ...int) string {
	model := fmt.Sprintf("%T", embedder)
	dimension := 0
	if identity, ok := embedder.(EmbedderIdentity); ok {
		model = identity.Model()
		dimension = identity.Dimension()
	}
	if len(dimensions) > 0 {
		dimension = dimensions[0]
	}
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%d\x00%s", model, dimension, strings.Join(entry.Topics, "\x00"))))
	return fmt.Sprintf("%x", hash[:])
}

func (l *Library) Close() error {
	if l == nil {
		return nil
	}
	l.warmupMu.Lock()
	if !l.closed {
		l.closed = true
		if l.warmupCancel != nil {
			l.warmupCancel()
		}
		close(l.warmupStop)
	}
	l.warmupMu.Unlock()
	l.warmupWG.Wait()
	return nil
}

// Put 经 store 落一条策展编辑并立即 Reload——「保存即生效」的库内收口。
func (l *Library) Put(ctx context.Context, entry Entry, operator string) (Record, error) {
	if l == nil || l.store == nil {
		return Record{}, fmt.Errorf("knowledge library: put requires a store-backed library")
	}
	record, err := l.store.Put(ctx, entry, operator)
	if err != nil {
		return Record{}, err
	}
	if err := l.Reload(ctx); err != nil {
		return record, err
	}
	return record, nil
}

// PutIfAbsent 仅当 id 不存在时插入（seed 导入与运营台「新建条目」共用），
// 已存在即原样不动并返回 false——消掉先查后插窗口里同 id 竞态覆盖的口子。
// 校验口径同 Put；插入成功后快照换血，运行时检索立刻可见。
func (l *Library) PutIfAbsent(ctx context.Context, entry Entry, operator string) (Record, bool, error) {
	if l == nil || l.store == nil {
		return Record{}, false, fmt.Errorf("knowledge library: put requires a store-backed library")
	}
	inserted, err := l.store.PutIfAbsent(ctx, entry, operator)
	if err != nil {
		return Record{}, false, err
	}
	if !inserted {
		return Record{}, false, nil
	}
	record, err := l.store.Get(ctx, entry.ID)
	if err != nil {
		return record, true, err
	}
	if err := l.Reload(ctx); err != nil {
		return record, true, err
	}
	return record, true, nil
}

// Store 返回底层策展存储；文件直读模式返回 nil。
func (l *Library) Store() Store {
	if l == nil {
		return nil
	}
	return l.store
}

// snapshotGeneration 绑定一次请求使用的完整代际。Reload 只替换指针，
// 因而请求在锁外继续使用旧条目、触发索引和向量缓存时仍然自洽。
func (l *Library) snapshotGeneration() *knowledgeGeneration {
	l.entriesMu.RLock()
	generation := l.current
	l.entriesMu.RUnlock()
	return generation
}

// snapshot 保留给容量查询等调用方使用；返回的切片属于不可变 generation。
func (l *Library) snapshot() []Entry {
	if generation := l.snapshotGeneration(); generation != nil {
		return generation.entries
	}
	return nil
}

// buildTriggerIndex 建事件类型索引，同类型按 confidence 降序——TriggerLookup
// 取最高确信条目。索引在 generation 发布前构造，发布后永不修改。
func buildTriggerIndex(entries []Entry) map[string][]int {
	triggerIdx := map[string][]int{}
	for i, entry := range entries {
		for _, trigger := range entry.Triggers {
			trigger = strings.TrimSpace(trigger)
			if trigger == "" {
				continue
			}
			triggerIdx[trigger] = append(triggerIdx[trigger], i)
		}
	}
	for trigger, indexes := range triggerIdx {
		sort.SliceStable(indexes, func(a, b int) bool {
			return entries[indexes[a]].Confidence > entries[indexes[b]].Confidence
		})
		triggerIdx[trigger] = indexes
	}
	return triggerIdx
}

// TriggerLookup 返回该事件类型的知识附句条目（confidence 最高的命中），
// 无命中 ok=false。走与 Search 相同的确信度阈值。nil 库安全（companion
// 未挂知识库时照常降级为无附句）。entries 与 triggerIdx 必须同一次读锁
// 内取——两次加锁之间夹进 Reload 会让新索引下标套在旧快照上（错条目/
// 越界），快照自洽不变量靠单锁维持。
func (l *Library) TriggerLookup(eventType string) (Entry, bool) {
	if l == nil {
		return Entry{}, false
	}
	generation := l.snapshotGeneration()
	if generation == nil {
		return Entry{}, false
	}
	entries := generation.entries
	indexes := generation.triggerIdx[strings.TrimSpace(eventType)]
	for _, index := range indexes {
		if entry, ok := l.guard(entries[index]); ok {
			return cloneEntry(entry), true
		}
	}
	return Entry{}, false
}

func (l *Library) Size() int {
	if l == nil {
		return 0
	}
	return len(l.snapshot())
}

// Search 返回最匹配的条目(agent-internals A3:双路评分融合)。关键词路与
// 向量路并行计分后融合——条目总分 = max(关键词分, 余弦分)取最高;并列时
// 声明序优先。关键词分 = Topics 命中数/条目 Topics 数(双向 contains,避免
// 多 topic 条目天然占优)+ Answer/Quote 命中 0.5(检索面扩展)。余弦 ≥
// cosThreshold(默认 0.55,config 可调)才计分。confidence < MinConfidence
// 视同无命中。nil 库安全。
//
// 语义=SearchTopN(n=1) 的首元素加确信度门——两入口共用同一评分核心
// （scoreCandidates），并列消歧与融合口径永远一致。
func (l *Library) Search(ctx context.Context, query string) (Entry, bool) {
	if l == nil {
		return Entry{}, false
	}
	top := l.SearchTopN(ctx, query, 1)
	if len(top) == 0 {
		return Entry{}, false
	}
	entry, ok := l.guard(top[0].Entry)
	if !ok {
		return Entry{}, false
	}
	return cloneEntry(entry), true
}

// SearchTopN 返回按融合分降序的前 n 个候选（并列保持声明序；零分不入），
// 不做确信度门——门由消费口执行（Search 对冠军执行，管道消费者对最终
// 入选者执行）。后处理参数学（pipeline.Select）以本方法为候选源。
func (l *Library) SearchTopN(ctx context.Context, query string, n int) []Scored {
	if l == nil || n <= 0 {
		return nil
	}
	ctx = contextOrBackground(ctx)
	budgetCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	generation := l.snapshotGeneration()
	if generation == nil || len(generation.entries) == 0 {
		return nil
	}
	entries := generation.entries
	normalized := strings.ToLower(strings.TrimSpace(query))
	if normalized == "" {
		return nil
	}

	keywordScore, vectorScore := l.scoreCandidates(budgetCtx, generation, normalized)

	// 融合:双路取最高(任一路强信号即入选);全零 = 无命中。稳定排序
	// 保持声明序——与 Search 历史的「严格大于取首」并列消歧逐字节一致。
	ranked := make([]Scored, 0, len(entries))
	for i := range entries {
		total := keywordScore[i]
		if vectorScore[i] > total {
			total = vectorScore[i]
		}
		if total > 0 {
			ranked = append(ranked, Scored{Entry: cloneEntry(entries[i]), Score: total})
		}
	}
	return rankCandidates(budgetCtx, ranked, n)
}

// scoreCandidates 是关键词路+向量路的评分核心（SearchTopN 专用）：
// 关键词路 Topics 双向 contains 每命中计 1 归一到条目 Topics 数，
// Answer/Quote 正文命中加 0.5（检索面扩展）；向量路 query 嵌入对 topic
// 向量余弦，过阈值才计分，嵌入失败该路弃权。
func (l *Library) scoreCandidates(ctx context.Context, generation *knowledgeGeneration, normalized string) ([]float64, []float64) {
	ctx = contextOrBackground(ctx)
	entries := generation.entries
	keywordScore := make([]float64, len(entries))
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return keywordScore, make([]float64, len(entries))
		}
		score := 0.0
		topicCount := 0
		for _, topic := range entry.Topics {
			topic = strings.ToLower(strings.TrimSpace(topic))
			if topic == "" {
				continue
			}
			topicCount++
			if strings.Contains(normalized, topic) || strings.Contains(topic, normalized) {
				score++
			}
		}
		if topicCount == 0 {
			topicCount = 1
		}
		if body := strings.ToLower(entry.Answer + " " + entry.Quote); strings.Contains(body, normalized) {
			score += 0.5
		}
		keywordScore[i] = score / float64(topicCount)
	}

	vectorScore := make([]float64, len(entries))
	if l.embedder != nil && l.awaitWarmup(ctx, generation) && generation.vectorReady {
		queryCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		if queryVector, err := l.embedder.Embed(queryCtx, normalized); err == nil {
			for i, entry := range entries {
				if err := ctx.Err(); err != nil {
					break
				}
				vector, ok := generation.vectors[embeddingCacheKey(entry, l.embedder, generation.vectorDimension)]
				if !ok {
					continue
				}
				if cos := cosine(queryVector, vector); cos >= l.cosThreshold() {
					vectorScore[i] = cos
				}
			}
		}
	}
	return keywordScore, vectorScore
}

func rankCandidates(ctx context.Context, candidates []Scored, n int) []Scored {
	if n <= 0 {
		return nil
	}
	limit := n
	if limit > len(candidates) {
		limit = len(candidates)
	}
	ranked := make([]Scored, 0, limit)
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			break
		}
		position := len(ranked)
		for i, current := range ranked {
			if candidate.Score > current.Score {
				position = i
				break
			}
		}
		if position >= limit {
			continue
		}
		ranked = append(ranked, Scored{})
		copy(ranked[position+1:], ranked[position:])
		ranked[position] = candidate
		if len(ranked) > limit {
			ranked = ranked[:limit]
		}
	}
	return ranked
}

func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

const warmupWaitBudget = 100 * time.Millisecond

// awaitWarmup gives an in-flight generation a small, deterministic budget. A
// slow or failed embedder therefore degrades to keyword retrieval instead of
// making a foreground request wait for one embedding call per entry.
func (l *Library) awaitWarmup(ctx context.Context, generation *knowledgeGeneration) bool {
	if generation == nil {
		return false
	}
	ctx = contextOrBackground(ctx)
	timer := time.NewTimer(warmupWaitBudget)
	defer timer.Stop()
	select {
	case <-generation.ready:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

// guard 应用确信度阈值：低确信条目视同不知道。
func (l *Library) guard(entry Entry) (Entry, bool) {
	if entry.Confidence < MinConfidence {
		return Entry{}, false
	}
	return entry, true
}

func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		normA += float64(a[i]) * float64(a[i])
		normB += float64(b[i]) * float64(b[i])
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// Open 是 main 的知识库装配口（ADR-0017 修订）：有 DATABASE_URL 走 DB 存储
// ——repo YAML 降级 seed（幂等导入，已存在条目一律跳过）、运行时读 DB；
// 无库维持 repo YAML 直读（裸跑/测试降级，行为与修订前一致）。返回库与
// 库的底层 store（无库时 store 为 nil，运营台编辑面据此降级 501）。
func Open(ctx context.Context, dir, databaseURL string, embedder Embedder, logf func(format string, args ...any)) (*Library, Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		library, err := Load(dir, embedder)
		if err != nil {
			return nil, nil, err
		}
		return library, nil, nil
	}
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("knowledge store: %w", err)
	}
	if strings.TrimSpace(dir) != "" {
		seeded, err := SeedDir(ctx, store, dir)
		if err != nil {
			store.Close()
			return nil, nil, err
		}
		if seeded > 0 && logf != nil {
			logf("knowledge seed: imported %d entries from %s (existing entries untouched)", seeded, dir)
		}
	}
	library, err := NewStoreLibrary(ctx, store, embedder)
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	return library, store, nil
}

// defaultCosThreshold 是向量路融合的默认余弦阈值(与硬编码时代一致)。
const defaultCosThreshold = 0.55

// SetCosThreshold 覆盖向量路余弦阈值(A3:阈值 config 化,main 从 env 装配);
// nil 恢复默认。运行时只影响下一次 Search。
func (l *Library) SetCosThreshold(threshold float64) {
	if l == nil {
		return
	}
	l.cosThresholdOverride = &threshold
}

// cosThreshold 返回向量路余弦阈值(config 覆盖优先,默认 defaultCosThreshold)。
func (l *Library) cosThreshold() float64 {
	if l == nil {
		return defaultCosThreshold
	}
	if l.cosThresholdOverride != nil {
		return *l.cosThresholdOverride
	}
	return defaultCosThreshold
}
