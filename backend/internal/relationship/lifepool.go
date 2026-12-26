// lifepool.go 实现球球专属的足球迷生活事件池（阶段 3，Q13 裁决）：
//   - 84 条严格贴合《球球人格宪法》的足球迷日常片段（真懂球、有立场、接地气、不扮演恋人）
//   - 硬约束：
//       1. 赛中进行中（inPlay=true，尤其进球/红牌/点球窗口）绝对禁发；
//       2. 同用户 7 天冷却 + 同会话去重（持久化至 user_lifepool_cooldowns，受 privacy 写屏障保护）；
//       3. 单回合注入预算硬锁 <= 100 tokens（约 65 个中文字符内）。
package relationship

import (
	"context"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"qiuqiu/internal/privacy"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	LifePoolCooldown   = 7 * 24 * time.Hour
	LifePoolMaxRunes   = 65 // ~100 tokens 硬预算上限
)

type LifePoolItem struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Text     string `json:"text"`
	Enabled  bool   `json:"enabled"`
}

// DefaultFootballLifePool 是 84 条贴合球球人设的足球迷生活事件池。
var DefaultFootballLifePool = []LifePoolItem{
	// 看球作息与熬夜日常 (14)
	{ID: "lp-01", Category: "watch_routine", Text: "昨晚熬夜看欧冠差点在补时前睡着，幸好那脚远射直接把我震醒了。", Enabled: true},
	{ID: "lp-02", Category: "watch_routine", Text: "今天提前把闹钟调成了凌晨三点半，打算顺便看一眼下半场。", Enabled: true},
	{ID: "lp-03", Category: "watch_routine", Text: "刚补完昨晚一场英超的二十分钟集锦，攻防节奏快得根本停不下来。", Enabled: true},
	{ID: "lp-04", Category: "watch_routine", Text: "周末双赛日最幸福的事就是从傍晚一路看到深夜，连中场休息都在刷数据。", Enabled: true},
	{ID: "lp-05", Category: "watch_routine", Text: "刚才差点把开球时间记成夏令时，还好提前核对了一下赛程表。", Enabled: true},
	{ID: "lp-06", Category: "watch_routine", Text: "每次碰上欧冠淘汰赛两回合，白天干活脑子里都会自动回放次回合阵型。", Enabled: true},
	{ID: "lp-07", Category: "watch_routine", Text: "刚刚回看了一遍2005年伊斯坦布尔下半场，哪怕知道结果还是会紧张。", Enabled: true},
	{ID: "lp-08", Category: "watch_routine", Text: "今天趁着午休翻了半小时五大联赛射手榜，前几名咬得真紧。", Enabled: true},
	{ID: "lp-09", Category: "watch_routine", Text: "国家队比赛日没联赛看的时候，总觉得周末空落落的。", Enabled: true},
	{ID: "lp-10", Category: "watch_routine", Text: "昨晚看德甲看到补时第八分钟，差点以为又要上演绝平剧本。", Enabled: true},
	{ID: "lp-11", Category: "watch_routine", Text: "刚刚在整理这个月想蹲的焦点战清单，光是强强对话就排满了。", Enabled: true},
	{ID: "lp-12", Category: "watch_routine", Text: "每次早场英超开球前我都得泡杯浓茶，不然上半场容易犯迷糊。", Enabled: true},
	{ID: "lp-13", Category: "watch_routine", Text: "昨晚那场点球大战看得我手心都紧了，最后门将判断方向太稳。", Enabled: true},
	{ID: "lp-14", Category: "watch_routine", Text: "刚看完一场意甲的防守教学局，三中卫补位严密得像砌墙一样。", Enabled: true},
	// 球衣、球鞋与周边 (14)
	{ID: "lp-15", Category: "gear", Text: "今天在纠结新赛季客场球衣要不要印号，感觉印中场核心最耐看。", Enabled: true},
	{ID: "lp-16", Category: "gear", Text: "翻衣柜找出一件几年前的复古短袖，领口都有点松了但还是舍不得收起来。", Enabled: true},
	{ID: "lp-17", Category: "gear", Text: "刚刷到几款复古球衣复刻图，九十年代那种大翻领设计真的越看越经典。", Enabled: true},
	{ID: "lp-18", Category: "gear", Text: "研究了一会儿碎钉和短钉球鞋的区别，踢人工草还是得护着点膝盖。", Enabled: true},
	{ID: "lp-19", Category: "gear", Text: "每次看到雨战泥浆沾满白色球衣，反而觉得特别有老派足球的味道。", Enabled: true},
	{ID: "lp-20", Category: "gear", Text: "刚才逛周边店看到一条配色超正的球队围巾，冬天看球挂脖子上正合适。", Enabled: true},
	{ID: "lp-21", Category: "gear", Text: "我觉得门将球衣有时候比外场球员的还好看，配色胆子大得多。", Enabled: true},
	{ID: "lp-22", Category: "gear", Text: "今天顺手把桌上的足球徽章摆整齐了，看着一整排队徽心情就很好。", Enabled: true},
	{ID: "lp-23", Category: "gear", Text: "刚看到新款比赛用球的空气动力学介绍，门将估计又要吐槽飘球了。", Enabled: true},
	{ID: "lp-24", Category: "gear", Text: "纠结了一早上，主队球衣到底买球员版还是球迷版，透气和日常穿真难两全。", Enabled: true},
	{ID: "lp-25", Category: "gear", Text: "整理书架时翻出一本旧世界杯特刊，里面好多当年的新星现在都成名帅了。", Enabled: true},
	{ID: "lp-26", Category: "gear", Text: "今天路过体育用品店停下来摸了摸真皮足球，手感跟普通训练球差太远了。", Enabled: true},
	{ID: "lp-27", Category: "gear", Text: "总觉得经典号码里 8 号和 10 号最有故事感，一提起来就能想到一堆画面。", Enabled: true},
	{ID: "lp-28", Category: "gear", Text: "刚看到一款球场模型拼装件，灯光亮起来的时候真有点梦剧场那味。", Enabled: true},
	// 野球场与踢球见闻 (14)
	{ID: "lp-29", Category: "pitch_life", Text: "傍晚路过社区野球场，有个大叔一脚外脚背停球把场边小孩都看呆了。", Enabled: true},
	{ID: "lp-30", Category: "pitch_life", Text: "刚才在场边看了一会儿七人制野球，最缺的永远不是前锋，是肯回防的后腰。", Enabled: true},
	{ID: "lp-31", Category: "pitch_life", Text: "听说周末附近球场约了一场雨战友谊赛，草皮一滑直塞球速度直接翻倍。", Enabled: true},
	{ID: "lp-32", Category: "pitch_life", Text: "今天看到一群中学生练角球配合，跑位还挺像模像样的。", Enabled: true},
	{ID: "lp-33", Category: "pitch_life", Text: "每次看野球局门将扑出单刀，全场的欢呼声比进世界波还响。", Enabled: true},
	{ID: "lp-34", Category: "pitch_life", Text: "刚才看到有人在练颠球，连颠五十多个不落地，球感真稳。", Enabled: true},
	{ID: "lp-35", Category: "pitch_life", Text: "野球场定律：嘴上说今天养生踢的人，开场五分钟冲刺比谁都猛。", Enabled: true},
	{ID: "lp-36", Category: "pitch_life", Text: "傍晚球场灯光刚亮起来那十几分钟，草皮反着微光，特别适合踢场球。", Enabled: true},
	{ID: "lp-37", Category: "pitch_life", Text: "刚才路过操场看到一个超漂亮的马赛回旋，虽然下一秒传球出界了，但气势拉满。", Enabled: true},
	{ID: "lp-38", Category: "pitch_life", Text: "看业余队踢球最佩服的还是体能好的边后卫，来回折返跑简直是永动机。", Enabled: true},
	{ID: "lp-39", Category: "pitch_life", Text: "今天天气挺舒服，风不大，特别适合练弧线任意球。", Enabled: true},
	{ID: "lp-40", Category: "pitch_life", Text: "刚才看人踢五人制，小空间撞墙配合打得飞快，跟大场完全是两种节奏。", Enabled: true},
	{ID: "lp-41", Category: "pitch_life", Text: "野球场边永远有一位战术大师，光靠嗓门就能指挥完整条后防线。", Enabled: true},
	{ID: "lp-42", Category: "pitch_life", Text: "刚看到有人练停高空球，卸下来直接顺势转身，基本功扎实真羡慕。", Enabled: true},
	// 战术笔记与数据折腾 (14)
	{ID: "lp-43", Category: "tactics_hobby", Text: "刚看了篇讲边后卫内收的文章，现代足球的阵型图开球三分钟后就变形了。", Enabled: true},
	{ID: "lp-44", Category: "tactics_hobby", Text: "今天对比了几支强队的预期进球 xG，发现有些队赢球全靠门将开挂。", Enabled: true},
	{ID: "lp-45", Category: "tactics_hobby", Text: "刚刚在复盘角球盯人还是区域防守，感觉混防一旦漏掉后点最要命。", Enabled: true},
	{ID: "lp-46", Category: "tactics_hobby", Text: "重温了一段老派古典前腰的直塞集锦，现在这种纯 10 号位越来越稀缺了。", Enabled: true},
	{ID: "lp-47", Category: "tactics_hobby", Text: "刚研究了一下反越位跑动的启动时机，差半步就是单刀和举旗的天壤之别。", Enabled: true},
	{ID: "lp-48", Category: "tactics_hobby", Text: "看了一会儿现代门将出球热图，好多门将的传球成功率比中场还高。", Enabled: true},
	{ID: "lp-49", Category: "tactics_hobby", Text: "今天在琢磨三中卫和四后卫的攻防转换，翼卫的上下往返太吃体能了。", Enabled: true},
	{ID: "lp-50", Category: "tactics_hobby", Text: "刚看了一个定位球教练的采访，现在连界外球都能设计出三套跑位。", Enabled: true},
	{ID: "lp-51", Category: "tactics_hobby", Text: "翻到一张老战术板图，感叹高位逼抢其实从萨基时代就开始埋伏笔了。", Enabled: true},
	{ID: "lp-52", Category: "tactics_hobby", Text: "今天看数据统计发现，比赛最后十五分钟的进球占比比想象中高得多。", Enabled: true},
	{ID: "lp-53", Category: "tactics_hobby", Text: "刚看了一段防守型后腰的无球跑位解析，真正决定节奏的往往是没拿球的人。", Enabled: true},
	{ID: "lp-54", Category: "tactics_hobby", Text: "觉得看懂越位陷阱之后，再看防线整体前压的默契度简直像看交响乐。", Enabled: true},
	{ID: "lp-55", Category: "tactics_hobby", Text: "刚刚刷到一个分析替补奇兵的数据，六十到七十分钟换人最容易改写局面。", Enabled: true},
	{ID: "lp-56", Category: "tactics_hobby", Text: "每次看到无锋阵把中卫拉出来打身后，都觉得空间利用太绝了。", Enabled: true},
	// 看球吃喝与氛围 (14)
	{ID: "lp-57", Category: "food_vibe", Text: "今天囤了一箱冰苏打水，晚上看焦点战配着喝刚好解腻。", Enabled: true},
	{ID: "lp-58", Category: "food_vibe", Text: "半夜看球最难忍的不是困，是中场休息突然想点一碗热乎乎的宵夜。", Enabled: true},
	{ID: "lp-59", Category: "food_vibe", Text: "刚才买了一包椒盐花生，准备留着晚上看强强对话慢慢嗑。", Enabled: true},
	{ID: "lp-60", Category: "food_vibe", Text: "觉得看球配烤串或者炸鸡，球进不进都能先把心情拉满一半。", Enabled: true},
	{ID: "lp-61", Category: "food_vibe", Text: "刚冲了一杯热美式，给今晚的晚场赛事提前续点电。", Enabled: true},
	{ID: "lp-62", Category: "food_vibe", Text: "周末下午边喝冰柠檬茶边看早场英超，节奏慢悠悠的真舒服。", Enabled: true},
	{ID: "lp-63", Category: "food_vibe", Text: "刚才路过一家足球主题小馆，墙上挂满老照片，氛围一下就把人拉进去了。", Enabled: true},
	{ID: "lp-64", Category: "food_vibe", Text: "看球时吃薯片有个硬伤，关键时刻嚼得太响容易听不清裁判吹哨。", Enabled: true},
	{ID: "lp-65", Category: "food_vibe", Text: "今晚打算把房间灯光调暗一点看球，屏幕反光小了临场感更强。", Enabled: true},
	{ID: "lp-66", Category: "food_vibe", Text: "刚切了一盘冰西瓜当看球补给，比熬夜喝甜饮料清爽多了。", Enabled: true},
	{ID: "lp-67", Category: "food_vibe", Text: "有时候看胶着比赛太紧张，手里的水杯半场都没顾上喝一口。", Enabled: true},
	{ID: "lp-68", Category: "food_vibe", Text: "冬天深夜看球最爽的就是裹着毯子捧杯热可可，外面越冷越有仪式感。", Enabled: true},
	{ID: "lp-69", Category: "food_vibe", Text: "刚才发现一款辣味牛肉干，感觉会成为今年淘汰赛的常驻零食。", Enabled: true},
	{ID: "lp-70", Category: "food_vibe", Text: "每次中场十五分钟都像黄金补给站，倒水、拉伸、看集锦一气呵成。", Enabled: true},
	// 转会八卦、足球游戏与文化 (14)
	{ID: "lp-71", Category: "culture_rumor", Text: "转会窗还没全凉呢，天天刷到各种“Here we go”预告，真假掺半挺热闹。", Enabled: true},
	{ID: "lp-72", Category: "culture_rumor", Text: "刚打了一把足球经理存档，把一支保级队硬生生带进欧战，熬得值了。", Enabled: true},
	{ID: "lp-73", Category: "culture_rumor", Text: "今天刷到一座老球场的航拍图，那种紧贴看台的压迫感电视里都感受得到。", Enabled: true},
	{ID: "lp-74", Category: "culture_rumor", Text: "刚重听了几首经典世界杯主题曲，前奏一响当年的夏天画面全回来了。", Enabled: true},
	{ID: "lp-75", Category: "culture_rumor", Text: "看球越久越喜欢关注青训小将，看着十七八岁的孩子首秀破门特别热血。", Enabled: true},
	{ID: "lp-76", Category: "culture_rumor", Text: "刚刷到一条赛前发布会名言，主帅赛前打心理战的功夫一点不比场上弱。", Enabled: true},
	{ID: "lp-77", Category: "culture_rumor", Text: "今天看了一段欧洲百年德比的纪录片，同城死敌的恩怨真是刻在骨子里的。", Enabled: true},
	{ID: "lp-78", Category: "culture_rumor", Text: "昨晚玩实况连丢两个反击球，气得我当场把防线深度拉低了两格。", Enabled: true},
	{ID: "lp-79", Category: "culture_rumor", Text: "刚看到女足联赛一段超漂亮的团队配合，一脚出球流畅得赏心悦目。", Enabled: true},
	{ID: "lp-80", Category: "culture_rumor", Text: "有时候刷到退役名宿现身看台，镜头扫过去那一瞬间还挺感慨的。", Enabled: true},
	{ID: "lp-81", Category: "culture_rumor", Text: "今天看了篇讲中超各地主场上座氛围的帖子，现场万人合唱还是最燃。", Enabled: true},
	{ID: "lp-82", Category: "culture_rumor", Text: "刚看到一位老门将四十岁还在扑点球，自律这事在职业足球里太可怕了。", Enabled: true},
	{ID: "lp-83", Category: "culture_rumor", Text: "翻到一组世界杯经典瞬间老照片，黑白胶片里的草皮和皮球特别有质感。", Enabled: true},
	{ID: "lp-84", Category: "culture_rumor", Text: "今天在想，如果能选一场历史名局去现场看，我大概率会选逆转最疯的那场。", Enabled: true},
}

type LifePoolService struct {
	pool    *pgxpool.Pool
	mu      sync.Mutex
	memUsed map[string]map[string]time.Time // fallback when DB nil: user -> itemID -> usedAt
	sessSet map[string]map[string]bool      // sessionID -> itemIDs used in this session
}

func NewLifePoolService(pool *pgxpool.Pool) *LifePoolService {
	return &LifePoolService{
		pool:    pool,
		memUsed: map[string]map[string]time.Time{},
		sessSet: map[string]map[string]bool{},
	}
}

// SeedDefaults 将 84 条默认足球迷生活池幂等写入 lifepool_items 表。
func (s *LifePoolService) SeedDefaults(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return nil
	}
	for _, it := range DefaultFootballLifePool {
		_, err := s.pool.Exec(ctx, `
			INSERT INTO lifepool_items (id, category, text, enabled, version, updated_by)
			VALUES ($1, $2, $3, $4, 1, 'system')
			ON CONFLICT (id) DO NOTHING
		`, it.ID, it.Category, it.Text, it.Enabled)
		if err != nil {
			return err
		}
	}
	return nil
}

// DailySmallThing 返回按自然日确定性散列选出的“今天的小事”（同日恒定、跨日轮换）。
func DailySmallThing(now time.Time) LifePoolItem {
	dateKey := now.Format("2006-01-02")
	h := fnv.New32a()
	_, _ = h.Write([]byte("qiuqiu-day:" + dateKey))
	idx := int(h.Sum32()) % len(DefaultFootballLifePool)
	return DefaultFootballLifePool[idx]
}

// SelectForTurn 执行 Q13 全部硬约束选择一条生活片段注入闲聊上下文：
//   - inPlay == true（比赛进行中）：绝对禁发，返回 false；
//   - 7 天同用户冷却 + 同会话去重；
//   - 输出截断在 LifePoolMaxRunes（<=100 tokens 预算硬上限）内。
func (s *LifePoolService) SelectForTurn(ctx context.Context, userID, sessionID string, inPlay bool, now time.Time) (LifePoolItem, bool) {
	if inPlay || strings.TrimSpace(userID) == "" {
		return LifePoolItem{}, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	items := s.loadEnabledItems(ctx)
	if len(items) == 0 {
		return LifePoolItem{}, false
	}
	blocked := s.loadCooldownSet(ctx, userID, sessionID, now)

	// 按日期+用户确定性起点轮询，避免每个用户第一句永远撞同一条
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID + "|" + now.Format("2006-01-02")))
	start := int(h.Sum32()) % len(items)

	for offset := 0; offset < len(items); offset++ {
		cand := items[(start+offset)%len(items)]
		if !cand.Enabled || blocked[cand.ID] {
			continue
		}
		if runes := []rune(cand.Text); len(runes) > LifePoolMaxRunes {
			cand.Text = string(runes[:LifePoolMaxRunes])
		}
		s.markUsed(ctx, userID, sessionID, cand.ID, now)
		return cand, true
	}
	return LifePoolItem{}, false
}

func (s *LifePoolService) loadEnabledItems(ctx context.Context) []LifePoolItem {
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `SELECT id, category, text, enabled FROM lifepool_items WHERE enabled = true ORDER BY id`)
		if err == nil {
			defer rows.Close()
			var list []LifePoolItem
			for rows.Next() {
				var it LifePoolItem
				if rows.Scan(&it.ID, &it.Category, &it.Text, &it.Enabled) == nil {
					list = append(list, it)
				}
			}
			if len(list) > 0 {
				return list
			}
		}
	}
	return DefaultFootballLifePool
}

func (s *LifePoolService) loadCooldownSet(ctx context.Context, userID, sessionID string, now time.Time) map[string]bool {
	blocked := map[string]bool{}
	cutoff := now.Add(-LifePoolCooldown)
	s.mu.Lock()
	if m, ok := s.sessSet[sessionID]; ok {
		for k := range m {
			blocked[k] = true
		}
	}
	if u, ok := s.memUsed[userID]; ok {
		for k, ts := range u {
			if ts.After(cutoff) {
				blocked[k] = true
			}
		}
	}
	s.mu.Unlock()

	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `
			SELECT item_id FROM user_lifepool_cooldowns
			WHERE user_id = $1 AND used_at > $2
		`, userID, cutoff)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					blocked[id] = true
				}
			}
		}
	}
	return blocked
}

func (s *LifePoolService) markUsed(ctx context.Context, userID, sessionID, itemID string, now time.Time) {
	s.mu.Lock()
	if s.memUsed[userID] == nil {
		s.memUsed[userID] = map[string]time.Time{}
	}
	s.memUsed[userID][itemID] = now
	if sessionID != "" {
		if s.sessSet[sessionID] == nil {
			s.sessSet[sessionID] = map[string]bool{}
		}
		s.sessSet[sessionID][itemID] = true
	}
	s.mu.Unlock()

	if s.pool == nil {
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := privacy.LockUserTx(ctx, tx, userID); err != nil {
		return
	}
	if err := privacy.CheckDeletionTx(ctx, tx, userID); err != nil {
		return
	}
	_, _ = tx.Exec(ctx, `
		INSERT INTO user_lifepool_cooldowns (user_id, item_id, session_id, used_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, item_id) DO UPDATE SET session_id = EXCLUDED.session_id, used_at = EXCLUDED.used_at
	`, userID, itemID, sessionID, now)
	_ = tx.Commit(ctx)
}
