package matchstate

import "strings"

// LoungeMatchID 是日常「找球球聊球」模式的内置常驻虚拟场次 ID（Q11 裁决）。
// 该虚拟房不依赖比赛库表、永不出现在公开比赛目录、且跳过赛后手记与赛中主动播报。
const LoungeMatchID = "lounge"

// IsLoungeMatch 判断 matchID 是否为日常聊球虚拟客厅。
func IsLoungeMatch(matchID string) bool {
	return strings.EqualFold(strings.TrimSpace(matchID), LoungeMatchID)
}

// LoungeSnapshot 返回日常聊球虚拟房的标准只读快照。
func LoungeSnapshot() Snapshot {
	return Snapshot{
		MatchID:  LoungeMatchID,
		HomeTeam: "找球球聊球",
		AwayTeam: "日常客厅",
		Period:   "off_match",
	}
}

// LoungeConfig 返回日常聊球虚拟房的配置投影。
func LoungeConfig() MatchConfig {
	return MatchConfig{
		MatchID:     LoungeMatchID,
		HomeTeam:    "找球球聊球",
		AwayTeam:    "日常客厅",
		Competition: "日常聊球客厅",
	}
}
