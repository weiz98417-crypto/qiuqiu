package matchstate

import "strings"

// Main stays open for historical imports and "other + explanation". Only an
// unambiguous observation can contradict an explicitly selected destination.
func validateActionResult(action FootballAction) error {
	main := strings.TrimSpace(action.Result.Main)
	destination := action.Result.BallDestination
	if !includes([]string{"", "unknown", "not_applicable", "in_play", "touchline", "goal_line", "net"}, destination) {
		return compositionError("球的去向无效，请选择场内、出边线、出底线、入网、未知或不适用")
	}
	if !includes([]string{"", "unknown", "not_applicable", "home", "away", "contested"}, action.Result.Possession) {
		return compositionError("后续球权无效，请选择球队、争夺中、未知或不适用")
	}
	if includes([]string{"in_net", "球入网", "入网", "触球但未阻止入网"}, main) && includes([]string{"in_play", "touchline", "goal_line"}, destination) {
		return compositionError("动作结果为入网，球的去向不能同时是场内或出界，请核对")
	}
	if includes([]string{"抱住", "被门将抱住"}, main) && includes([]string{"touchline", "goal_line", "net"}, destination) {
		return compositionError("动作结果为抱住球，球的去向不能同时是出界或入网，请核对")
	}
	if includes([]string{"missed", "未中目标", "中门框未入"}, main) && destination == "net" {
		return compositionError("动作结果为未入网，球的去向不能同时是入网，请核对")
	}
	return nil
}
