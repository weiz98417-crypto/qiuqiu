package datasource

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed fd-team-map.json
var fdTeamMapRaw []byte

// CompetitionCodes 映射常见中文联赛名到 football-data.org 免费档 12 项赛事代码。
var CompetitionCodes = map[string]string{
	"英超":   "PL",
	"西甲":   "PD",
	"意甲":   "SA",
	"德甲":   "BL1",
	"法甲":   "FL1",
	"欧冠":   "CL",
	"世界杯":  "WC",
	"欧洲杯":  "EC",
	"荷甲":   "DED",
	"葡超":   "PPL",
	"英冠":   "ELC",
	"巴甲":   "BSA",
}

// LiveQueryResult 是跨场次免费实时查询的结构化结果（比分/赛程/积分榜）。
type LiveQueryResult struct {
	Source      string `json:"source"` // "football-data" | "thesportsdb"
	Kind        string `json:"kind"`   // "standings" | "fixtures" | "recent_score"
	Competition string `json:"competition,omitempty"`
	Team        string `json:"team,omitempty"`
	Summary     string `json:"summary"`
	Cached      bool   `json:"cached"`
	Degraded    bool   `json:"degraded,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// ActiveMatchGuard 描述用户当前正在看的比赛，用于防剧透拦截：
// 外部实时查询绝不允许越权播报或剧透当前直播场次。
type ActiveMatchGuard struct {
	MatchID  string
	HomeTeam string
	AwayTeam string
	InPlay   bool
}

type tokenBucket struct {
	mu       sync.Mutex
	maxPerMin int
	stamps   []time.Time
}

func newTokenBucket(maxPerMin int) *tokenBucket {
	return &tokenBucket{maxPerMin: maxPerMin}
}

func (b *tokenBucket) Allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	cutoff := now.Add(-time.Minute)
	kept := b.stamps[:0]
	for _, ts := range b.stamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	b.stamps = kept
	if len(b.stamps) >= b.maxPerMin {
		return false
	}
	b.stamps = append(b.stamps, now)
	return true
}

type cacheEntry struct {
	val       LiveQueryResult
	expiresAt time.Time
}

type LiveFootballQuerier struct {
	fdToken    string
	fdBaseURL  string
	tsdbKey    string
	tsdbBase   string
	httpClient *http.Client
	teamIDs    map[string]int

	fdLimiter   *tokenBucket
	tsdbLimiter *tokenBucket

	cacheMu sync.RWMutex
	cache   map[string]cacheEntry
}

func NewLiveFootballQuerier(fdToken, tsdbKey string) *LiveFootballQuerier {
	if strings.TrimSpace(tsdbKey) == "" {
		tsdbKey = "123"
	}
	teamMap := map[string]int{}
	var parsed struct {
		IDs map[string]int `json:"ids"`
	}
	if json.Unmarshal(fdTeamMapRaw, &parsed) == nil && parsed.IDs != nil {
		teamMap = parsed.IDs
	}
	return &LiveFootballQuerier{
		fdToken:     strings.TrimSpace(fdToken),
		fdBaseURL:   "https://api.football-data.org/v4",
		tsdbKey:     strings.TrimSpace(tsdbKey),
		tsdbBase:    "https://www.thesportsdb.com/api/v1/json",
		httpClient:  &http.Client{Timeout: 8 * time.Second},
		teamIDs:     teamMap,
		fdLimiter:   newTokenBucket(8),
		tsdbLimiter: newTokenBucket(24),
		cache:       map[string]cacheEntry{},
	}
}

func (q *LiveFootballQuerier) Enabled() bool {
	return q != nil && (q.fdToken != "" || q.tsdbKey != "")
}

// IsBlockedByActiveMatch 检查查询目标是否涉及用户当前正在观看的直播场次（防剧透红线）。
func IsBlockedByActiveMatch(query string, guard ActiveMatchGuard) bool {
	if !guard.InPlay || guard.MatchID == "" || guard.MatchID == "lounge" {
		return false
	}
	lower := strings.ToLower(query)
	home := strings.ToLower(strings.TrimSpace(guard.HomeTeam))
	away := strings.ToLower(strings.TrimSpace(guard.AwayTeam))
	matchHome := home != "" && strings.Contains(lower, home)
	matchAway := away != "" && strings.Contains(lower, away)
	// 同时点出主客队，或问“现在几比几/实时比分”且涉及当前比赛任意一队，一律交给 matchstate 事实账本
	if matchHome && matchAway {
		return true
	}
	if (matchHome || matchAway) && (strings.Contains(lower, "几比几") || strings.Contains(lower, "比分") || strings.Contains(lower, "现在") || strings.Contains(lower, "实时")) {
		return true
	}
	return false
}

// DetectCompetitionCode 从自然语言问题识别联赛代码（英超/西甲/意甲/德甲/法甲/欧冠/世界杯/中超等）。
func DetectCompetitionCode(text string) (name, code string) {
	if strings.Contains(text, "中超") {
		return "中超", "CSL"
	}
	for zh, c := range CompetitionCodes {
		if strings.Contains(text, zh) {
			return zh, c
		}
	}
	return "", ""
}

func (q *LiveFootballQuerier) getCache(key string) (LiveQueryResult, bool) {
	q.cacheMu.RLock()
	e, ok := q.cache[key]
	q.cacheMu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return LiveQueryResult{}, false
	}
	cp := e.val
	cp.Cached = true
	return cp, true
}

func (q *LiveFootballQuerier) setCache(key string, val LiveQueryResult, ttl time.Duration) {
	q.cacheMu.Lock()
	q.cache[key] = cacheEntry{val: val, expiresAt: time.Now().Add(ttl)}
	q.cacheMu.Unlock()
}

// QueryStandings 查询指定联赛积分榜（TTL 6 小时；中超走 TheSportsDB，其余 12 赛事走 football-data.org）。
func (q *LiveFootballQuerier) QueryStandings(ctx context.Context, compName, compCode string) (LiveQueryResult, error) {
	key := "standings:" + compCode
	if hit, ok := q.getCache(key); ok {
		return hit, nil
	}
	if compCode == "CSL" {
		return q.queryTSDBCSLStandings(ctx, key)
	}
	if q.fdToken == "" {
		return LiveQueryResult{Source: "football-data", Kind: "standings", Degraded: true, Reason: "token_missing"}, fmt.Errorf("football-data token not configured")
	}
	if !q.fdLimiter.Allow(time.Now()) {
		return LiveQueryResult{Source: "football-data", Kind: "standings", Degraded: true, Reason: "rate_limited"}, fmt.Errorf("football-data rate limit reached")
	}
	url := fmt.Sprintf("%s/competitions/%s/standings", q.fdBaseURL, compCode)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return LiveQueryResult{}, err
	}
	req.Header.Set("X-Auth-Token", q.fdToken)
	resp, err := q.httpClient.Do(req)
	if err != nil {
		return LiveQueryResult{Source: "football-data", Kind: "standings", Degraded: true, Reason: "network_error"}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return LiveQueryResult{Source: "football-data", Kind: "standings", Degraded: true, Reason: fmt.Sprintf("http_%d", resp.StatusCode)}, fmt.Errorf("fd standings http %d", resp.StatusCode)
	}
	var parsed struct {
		Standings []struct {
			Type  string `json:"type"`
			Table []struct {
				Position int `json:"position"`
				Team     struct {
					Name      string `json:"name"`
					ShortName string `json:"shortName"`
				} `json:"team"`
				PlayedGames int `json:"playedGames"`
				Points      int `json:"points"`
				GoalDiff    int `json:"goalDifference"`
			} `json:"table"`
		} `json:"standings"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return LiveQueryResult{}, err
	}
	var lines []string
	for _, st := range parsed.Standings {
		if st.Type != "TOTAL" && len(parsed.Standings) > 1 {
			continue
		}
		limit := len(st.Table)
		if limit > 8 {
			limit = 8
		}
		for i := 0; i < limit; i++ {
			row := st.Table[i]
			name := row.Team.ShortName
			if name == "" {
				name = row.Team.Name
			}
			lines = append(lines, fmt.Sprintf("%d.%s %d分(%d场,净胜%d)", row.Position, name, row.Points, row.PlayedGames, row.GoalDiff))
		}
		break
	}
	if len(lines) == 0 {
		return LiveQueryResult{Source: "football-data", Kind: "standings", Competition: compName, Degraded: true, Reason: "empty_table"}, nil
	}
	res := LiveQueryResult{
		Source:      "football-data",
		Kind:        "standings",
		Competition: compName,
		Summary:     fmt.Sprintf("%s当前积分榜前%d：%s。", compName, len(lines), strings.Join(lines, "；")),
	}
	q.setCache(key, res, 6*time.Hour)
	return res, nil
}

func (q *LiveFootballQuerier) queryTSDBCSLStandings(ctx context.Context, cacheKey string) (LiveQueryResult, error) {
	if !q.tsdbLimiter.Allow(time.Now()) {
		return LiveQueryResult{Source: "thesportsdb", Kind: "standings", Competition: "中超", Degraded: true, Reason: "rate_limited"}, fmt.Errorf("tsdb rate limited")
	}
	// TheSportsDB 中超 league id = 4359
	url := fmt.Sprintf("%s/%s/lookuptable.php?l=4359", q.tsdbBase, q.tsdbKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return LiveQueryResult{}, err
	}
	resp, err := q.httpClient.Do(req)
	if err != nil {
		return LiveQueryResult{Source: "thesportsdb", Kind: "standings", Competition: "中超", Degraded: true, Reason: "network_error"}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	var parsed struct {
		Table []struct {
			Rank   string `json:"intRank"`
			Team   string `json:"strTeam"`
			Played string `json:"intPlayed"`
			Points string `json:"intPoints"`
		} `json:"table"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Table) == 0 {
		return LiveQueryResult{Source: "thesportsdb", Kind: "standings", Competition: "中超", Degraded: true, Reason: "empty_table"}, nil
	}
	var lines []string
	for i, row := range parsed.Table {
		if i >= 5 {
			break
		}
		lines = append(lines, fmt.Sprintf("%s.%s %s分(%s场)", row.Rank, row.Team, row.Points, row.Played))
	}
	res := LiveQueryResult{
		Source:      "thesportsdb",
		Kind:        "standings",
		Competition: "中超",
		Summary:     fmt.Sprintf("中超积分榜前%d（免费源口径）：%s。", len(lines), strings.Join(lines, "；")),
	}
	q.setCache(cacheKey, res, 6*time.Hour)
	return res, nil
}

// QueryCompetitionMatches 查询联赛近期完赛比分或未来赛程（只走 /competitions/{code}/matches 避开 /teams/{id}/matches 错乱坑）。
func (q *LiveFootballQuerier) QueryCompetitionMatches(ctx context.Context, compName, compCode, status string, teamFilter string) (LiveQueryResult, error) {
	kind := "fixtures"
	ttl := 30 * time.Minute
	if status == "FINISHED" {
		kind = "recent_score"
		ttl = 5 * time.Minute
	}
	key := fmt.Sprintf("matches:%s:%s:%s", compCode, status, strings.ToLower(teamFilter))
	if hit, ok := q.getCache(key); ok {
		return hit, nil
	}
	if q.fdToken == "" || compCode == "" || compCode == "CSL" {
		return LiveQueryResult{Source: "football-data", Kind: kind, Degraded: true, Reason: "unsupported_or_no_token"}, fmt.Errorf("competition %s not available on football-data", compCode)
	}
	if !q.fdLimiter.Allow(time.Now()) {
		return LiveQueryResult{Source: "football-data", Kind: kind, Degraded: true, Reason: "rate_limited"}, fmt.Errorf("football-data rate limit reached")
	}
	url := fmt.Sprintf("%s/competitions/%s/matches?status=%s", q.fdBaseURL, compCode, status)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return LiveQueryResult{}, err
	}
	req.Header.Set("X-Auth-Token", q.fdToken)
	resp, err := q.httpClient.Do(req)
	if err != nil {
		return LiveQueryResult{Source: "football-data", Kind: kind, Degraded: true, Reason: "network_error"}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode != http.StatusOK {
		return LiveQueryResult{Source: "football-data", Kind: kind, Degraded: true, Reason: fmt.Sprintf("http_%d", resp.StatusCode)}, fmt.Errorf("fd matches http %d", resp.StatusCode)
	}
	var parsed struct {
		Matches []struct {
			UTCDate  string `json:"utcDate"`
			HomeTeam struct {
				ID        int    `json:"id"`
				Name      string `json:"name"`
				ShortName string `json:"shortName"`
			} `json:"homeTeam"`
			AwayTeam struct {
				ID        int    `json:"id"`
				Name      string `json:"name"`
				ShortName string `json:"shortName"`
			} `json:"awayTeam"`
			Score struct {
				FullTime struct {
					Home *int `json:"home"`
					Away *int `json:"away"`
				} `json:"fullTime"`
			} `json:"score"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return LiveQueryResult{}, err
	}
	targetID := q.teamIDs[teamFilter]
	filterLower := strings.ToLower(strings.TrimSpace(teamFilter))

	var matched []string
	for _, m := range parsed.Matches {
		if targetID > 0 {
			if m.HomeTeam.ID != targetID && m.AwayTeam.ID != targetID {
				continue
			}
		} else if filterLower != "" {
			h := strings.ToLower(m.HomeTeam.Name + " " + m.HomeTeam.ShortName)
			a := strings.ToLower(m.AwayTeam.Name + " " + m.AwayTeam.ShortName)
			if !strings.Contains(h, filterLower) && !strings.Contains(a, filterLower) {
				continue
			}
		}
		hName := m.HomeTeam.ShortName
		if hName == "" {
			hName = m.HomeTeam.Name
		}
		aName := m.AwayTeam.ShortName
		if aName == "" {
			aName = m.AwayTeam.Name
		}
		dateStr := m.UTCDate
		if len(dateStr) >= 10 {
			dateStr = dateStr[:10]
		}
		if status == "FINISHED" && m.Score.FullTime.Home != nil && m.Score.FullTime.Away != nil {
			matched = append(matched, fmt.Sprintf("%s %s %d-%d %s", dateStr, hName, *m.Score.FullTime.Home, *m.Score.FullTime.Away, aName))
		} else {
			matched = append(matched, fmt.Sprintf("%s %s vs %s", dateStr, hName, aName))
		}
	}
	if len(matched) == 0 {
		return LiveQueryResult{Source: "football-data", Kind: kind, Competition: compName, Team: teamFilter, Degraded: true, Reason: "no_matches"}, nil
	}
	// FINISHED 取最近 5 场，SCHEDULED 取接下来 5 场
	if status == "FINISHED" && len(matched) > 5 {
		matched = matched[len(matched)-5:]
	} else if len(matched) > 5 {
		matched = matched[:5]
	}
	prefix := fmt.Sprintf("%s近期赛程", compName)
	if status == "FINISHED" {
		prefix = fmt.Sprintf("%s最近完赛比分", compName)
	}
	res := LiveQueryResult{
		Source:      "football-data",
		Kind:        kind,
		Competition: compName,
		Team:        teamFilter,
		Summary:     fmt.Sprintf("%s：%s。", prefix, strings.Join(matched, "；")),
	}
	q.setCache(key, res, ttl)
	return res, nil
}
