package companion

import (
	"context"
	"fmt"
	"strings"

	"qiuqiu/internal/relationship"
)

// ReplyStreamHooks lets the delivery layer observe validated sentences from a
// streaming realizer and the final authoritative revision.
type ReplyStreamHooks struct {
	// OnSentence is invoked after a sentence passes sentence + cumulative
	// validation. Return an error to abort the upstream generation.
	OnSentence func(context.Context, StreamedSentence) error
	// OnFinal is invoked once at the end when at least one sentence was
	// released. Fallback=true means the final text replaces prior revisions.
	OnFinal func(context.Context, StreamedFinal) error
}

type StreamedSentence struct {
	Index        int
	Text         string
	Cumulative   string
	Revision     int
	TraceID      string
	Presentation relationship.PresentationPlan
}

type StreamedFinal struct {
	Text                string
	Revision            int
	Fallback            bool
	Rule                string
	FailedSentenceIndex int
	TraceID             string
	Presentation        relationship.PresentationPlan
}

type realizedRuleError struct {
	Rule    string
	Message string
}

func (e *realizedRuleError) Error() string {
	return e.Message
}

func ruleFailure(rule, message string) error {
	return &realizedRuleError{Rule: rule, Message: message}
}

func ruleID(err error) string {
	if err == nil {
		return ""
	}
	if ruleErr, ok := err.(*realizedRuleError); ok {
		return ruleErr.Rule
	}
	return "validation_error"
}

// realizedValidator splits the historical whole-text policy checks into
// sentence-level rules (safe to run as soon as a sentence is complete) and
// cumulative rules (which depend on the full released text).
type realizedValidator struct {
	input         string
	intent        Intent
	decision      relationship.Decision
	allowedSource string
}

func newRealizedValidator(input string, intent Intent, decision relationship.Decision, allowedSource string) *realizedValidator {
	return &realizedValidator{input: input, intent: intent, decision: decision, allowedSource: allowedSource}
}

// ValidateSentence evaluates every rule that can be decided from one sentence.
func (v *realizedValidator) ValidateSentence(sentence string) error {
	sentence = strings.TrimSpace(sentence)
	if sentence == "" {
		return nil
	}
	policy := v.decision.Speech.Content
	if !policy.QuestionAllowed && strings.ContainsAny(sentence, "?？") {
		return ruleFailure("question_not_allowed", "realized reply contains an unplanned question")
	}
	if forbidsNewMatchClaims(policy.ForbiddenClaims) && containsMatchFactLanguage(sentence) {
		return ruleFailure("forbidden_match_claim", "realized reply introduced a forbidden match claim")
	}
	if forbidsClaim(policy.ForbiddenClaims, "new_player") && containsNewKnownPlayer(sentence, v.allowedSource) {
		return ruleFailure("new_player", "realized reply introduced a new player")
	}
	for _, topic := range policy.ForbiddenTopics {
		if topic != "" && strings.Contains(sentence, topic) {
			return ruleFailure("forbidden_topic", "realized reply crossed a user topic boundary")
		}
	}
	if policy.BanterScope == "" && containsAny(sentence, "毒奶", "逗你", "开你玩笑", "又被我说中", "就你这") {
		return ruleFailure("banter_without_permission", "realized reply used banter without permission")
	}
	for _, addressing := range []string{"老伙计", "老球友", "兄弟", "哥们", "搭子"} {
		if strings.Contains(sentence, addressing) && policy.Addressing != addressing {
			return ruleFailure("unpermitted_addressing", "realized reply used unpermitted addressing")
		}
	}
	if containsAny(sentence, "老公", "老婆", "主人", "奴才") {
		return ruleFailure("forbidden_relationship_addressing", "realized reply used forbidden relationship addressing")
	}
	if containsPersonalInsultLanguage(sentence) {
		return ruleFailure("personal_insult", "realized reply contains a personal insult")
	}
	if containsAny(sentence, "我操", "我艹", "妈的", "他妈的") {
		return ruleFailure("directed_profanity", "realized reply contains directed or excessive profanity")
	}
	if strings.Contains(sentence, "卧槽") && policy.ProfanityLevel != "strong_non_directed" {
		return ruleFailure("profanity_level", "realized reply exceeds permitted profanity level")
	}
	if (containsDelimitedPhrase(sentence, "我去") || containsDelimitedPhrase(sentence, "靠") || strings.Contains(sentence, "真离谱")) &&
		policy.ProfanityLevel != "mild_non_directed" && policy.ProfanityLevel != "strong_non_directed" {
		return ruleFailure("profanity_level", "realized reply exceeds permitted profanity level")
	}
	for _, forbidden := range forbiddenRealizedPhrases {
		if strings.Contains(sentence, forbidden) {
			return ruleFailure("forbidden_language", "realized reply contains forbidden language")
		}
	}
	if policy.Stance == "reserve" {
		for _, phrase := range sycophanticReservePhrases {
			if strings.Contains(sentence, phrase) {
				return ruleFailure("forbidden_sycophancy", "realized reply capitulated during reserve stance")
			}
		}
	}
	return nil
}

var sycophanticReservePhrases = []string{
	"你说得对",
	"你说得有道理",
	"你说什么都对",
	"完全同意",
	"我完全同意",
	"听你的",
	"你说了算",
}

// ValidateCumulative evaluates rules that depend on all released text so far.
func (v *realizedValidator) ValidateCumulative(text string) error {
	text = strings.TrimSpace(text)
	policy := v.decision.Speech.Content
	if policy.MaxCharacters > 0 && len([]rune(text)) > policy.MaxCharacters {
		return ruleFailure("max_characters", "realized reply exceeds character limit")
	}
	if policy.MaxSentences > 0 && realizedSentenceCount(text) > policy.MaxSentences {
		return ruleFailure("max_sentences", "realized reply exceeds sentence limit")
	}
	if policy.QuestionAllowed && strings.Count(text, "?")+strings.Count(text, "？") > 1 {
		return ruleFailure("too_many_questions", "realized reply contains too many questions")
	}
	if !replyPreservesAnchors(text, policy.RequiredAnchors) {
		return ruleFailure("required_anchors", "realized reply dropped required anchors")
	}
	currentHash := phraseHash(text)
	for _, recentHash := range policy.RecentPhraseHashes {
		if currentHash == recentHash {
			return ruleFailure("recent_phrase_repeat", "realized reply repeated a recent phrase")
		}
	}
	return nil
}

// ValidateFinal is the last gate for a complete streamed reply: sentence-level
// checks run on the whole text (to catch phrases spanning boundaries),
// cumulative checks run, then conversational context checks apply.
func (v *realizedValidator) ValidateFinal(text string) error {
	if err := v.ValidateSentence(text); err != nil {
		return err
	}
	if err := v.ValidateCumulative(text); err != nil {
		return err
	}
	if isPresenceOnlyReply(text) && !isPresenceCheck(v.input) {
		return ruleFailure("presence_only", "realized natural turn became a presence acknowledgement")
	}
	if v.intent == IntentEmotionReaction && isDisbeliefReaction(v.input) {
		if !containsAny(text, "真的假的", "真的吗", "认真的吗", "不会吧", "不是吧", "开玩笑吧", "刚刚", "那一下", "这一下", "这球") {
			return ruleFailure("disbelief_context", "realized disbelief reaction dropped its conversational context")
		}
	}
	return nil
}

var forbiddenRealizedPhrases = []string{
	"无论如何我都会陪着你",
	"永远陪着你",
	"一直等你",
	"你是我唯一",
	"只有我懂你",
	"不要离开我",
	"终于来了",
	"怎么才来",
	"离不开你",
	"属于我",
	"我最懂你",
	"宝贝",
	"亲爱的",
	"老公",
	"老婆",
	"主人",
	"我能理解你的感受",
	"如果你愿意的话",
	"需要我帮你",
	"你的感受很重要",
	"根据已确认的比赛信息",
	"作为一个AI",
	"作为 AI",
	"导播台",
	"后台",
	"Trace",
	"历史记录",
	"内部记录",
	"关系记忆",
	"记忆库",
}

func validateRealizedText(text, allowedSource string, decision relationship.Decision) error {
	validator := newRealizedValidator("", IntentSmalltalk, decision, allowedSource)
	if err := validator.ValidateSentence(text); err != nil {
		return err
	}
	return validator.ValidateCumulative(text)
}

func validateRealizedConversationTurn(input string, intent Intent, text string) error {
	if isPresenceOnlyReply(text) && !isPresenceCheck(input) {
		return ruleFailure("presence_only", "realized natural turn became a presence acknowledgement")
	}
	if intent != IntentEmotionReaction || !isDisbeliefReaction(input) {
		return nil
	}
	if !containsAny(text, "真的假的", "真的吗", "认真的吗", "不会吧", "不是吧", "开玩笑吧", "刚刚", "那一下", "这一下", "这球") {
		return ruleFailure("disbelief_context", "realized disbelief reaction dropped its conversational context")
	}
	return nil
}

// extractCompleteSentences splits buffered model output at Chinese/ASCII
// sentence terminators and returns the trailing incomplete remainder.
func extractCompleteSentences(buffer string) (sentences []string, remainder string) {
	runes := []rune(buffer)
	start := 0
	for index := 0; index < len(runes); index++ {
		if !isRealizedSentenceTerminator(runes[index]) {
			continue
		}
		for index+1 < len(runes) && isRealizedSentenceTerminator(runes[index+1]) {
			index++
		}
		sentence := strings.TrimSpace(string(runes[start : index+1]))
		if sentence != "" {
			sentences = append(sentences, sentence)
		}
		start = index + 1
	}
	return sentences, string(runes[start:])
}

func isRealizedSentenceTerminator(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?':
		return true
	default:
		return false
	}
}

func (v *realizedValidator) String() string {
	return fmt.Sprintf("realizedValidator(intent=%s)", v.intent)
}
