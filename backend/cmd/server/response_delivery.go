package main

import (
	"context"
	"strings"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/relationship"
)

// replyReasonWire 把理由码折成客户端「为什么找我聊」的 reason 对象
// (memory-surfacing 1.3):codes 空 = 普通回合返回 nil(wire 缺席)。
func replyReasonWire(codes []string) map[string]interface{} {
	if len(codes) == 0 {
		return nil
	}
	citation := ""
	for _, code := range codes {
		if value, ok := strings.CutPrefix(code, "proactive_citation:"); ok {
			citation = value
			break
		}
	}
	return map[string]interface{}{"codes": codes, "citation": citation}
}

type websocketResponseSink struct{ writer *wsWriter }

func (sink websocketResponseSink) DeliverReply(ctx context.Context, delivery conversation.ReplyDelivery) error {
	data := qiuqiuReplyData(
		delivery.Text,
		delivery.TraceID,
		delivery.Source,
		delivery.EventID,
		delivery.DeliveryKey,
		delivery.Presentation,
	)
	if reason := replyReasonWire(delivery.ReasonCodes); reason != nil {
		data["reason"] = reason
	}
	return sink.writer.SendJSONContext(ctx, map[string]interface{}{
		"type":  "event",
		"event": "qiuqiu_reply",
		"data":  data,
	})
}

func (sink websocketResponseSink) DeliverAudio(ctx context.Context, delivery conversation.AudioDelivery) error {
	message := map[string]interface{}{
		"type":        "voice_audio",
		"mime":        delivery.MIME,
		"traceId":     delivery.TraceID,
		"byteLength":  len(delivery.Data),
		"eventId":     delivery.EventID,
		"deliveryKey": delivery.DeliveryKey,
		"source":      delivery.Source,
	}
	if delivery.SentenceIndex > 0 {
		message["sentenceIndex"] = delivery.SentenceIndex
	}
	if strings.TrimSpace(delivery.SpokenText) != "" {
		message["spokenText"] = delivery.SpokenText
	}
	if len(delivery.WordTimestamps) > 0 {
		message["wordTimestamps"] = delivery.WordTimestamps
	}
	return sink.writer.SendAudioContext(ctx, message, delivery.Data)
}

func (sink websocketResponseSink) DeliverStatus(ctx context.Context, status conversation.DeliveryStatus) error {
	message := map[string]interface{}{
		"type":  status.Kind + "_status",
		"state": status.State,
	}
	if status.Reason != "" {
		message["reason"] = status.Reason
	}
	if status.TraceID != "" {
		message["traceId"] = status.TraceID
	}
	return sink.writer.SendJSONContext(ctx, message)
}

// collectingResponseSink 是操作台 HTTP 语音路径的 ResponseSink：帧不外发，
// 原地收集供 HTTP 响应返回（voice-streaming-delivery 3.1 双装配线合一——
// WS 与 HTTP 两条装配线的差异从此只剩 sink 实现）。
type collectingResponseSink struct {
	reply    conversation.ReplyDelivery
	frames   []conversation.AudioDelivery
	statuses []conversation.DeliveryStatus
}

func (sink *collectingResponseSink) DeliverReply(_ context.Context, delivery conversation.ReplyDelivery) error {
	sink.reply = delivery
	return nil
}

func (sink *collectingResponseSink) DeliverAudio(_ context.Context, delivery conversation.AudioDelivery) error {
	sink.frames = append(sink.frames, delivery)
	return nil
}

func (sink *collectingResponseSink) DeliverStatus(_ context.Context, status conversation.DeliveryStatus) error {
	sink.statuses = append(sink.statuses, status)
	return nil
}

func (sink *collectingResponseSink) Audio() conversation.AudioDelivery {
	if len(sink.frames) == 0 {
		return conversation.AudioDelivery{}
	}
	return sink.frames[0]
}

// mediaDeliveryRecorder 把投递服务的媒体记账事件落到互动账本（两条装配线
// 共用：事件 ID 格式 `media:<user>:<match>:<trace>:<state>` 由服务单一源）。
func mediaDeliveryRecorder(agent *companion.Agent) conversation.MediaDeliveryRecorder {
	return conversation.MediaDeliveryRecorderFunc(func(ctx context.Context, event conversation.MediaDeliveryEvent) error {
		return agent.RecordMediaDelivery(ctx, interaction.Event{
			ID: event.ID, Kind: interaction.KindMediaDelivery, UserID: event.UserID, MatchID: event.MatchID,
			TraceID: event.TraceID, DeliveryKey: event.DeliveryKey, MediaType: event.MediaType,
			DeliveryState: event.DeliveryState, DeliveryReason: event.Reason,
			Source: event.Source, CreatedAt: event.CreatedAt,
		})
	})
}

type responseSpeechSynthesizer struct {
	synthesizer   speechSynthesizer
	allowSentence bool
}

func (adapter responseSpeechSynthesizer) SynthesizeResponse(ctx context.Context, text string, presentation relationship.PresentationPlan, acts []relationship.CommunicationAct) (conversation.SynthesizedAudio, error) {
	result, err := synthesizeReply(ctx, adapter.synthesizer, text, presentation, acts)
	if err != nil {
		return conversation.SynthesizedAudio{}, err
	}
	return conversation.SynthesizedAudio{
		Data:           result.AudioData,
		MIME:           result.MimeType,
		WordTimestamps: result.WordTimestamps,
	}, nil
}

func (adapter responseSpeechSynthesizer) SupportsSentenceStreaming() bool {
	if !adapter.allowSentence || adapter.synthesizer == nil {
		return false
	}
	if cap, ok := adapter.synthesizer.(conversation.SentenceStreamingCapability); ok {
		return cap.SupportsSentenceStreaming()
	}
	return false
}

func newResponseDeliveryService(writer *wsWriter, agent *companion.Agent, synthesizer speechSynthesizer, tracker *replyDeliveryTracker) *conversation.ResponseDeliveryService {
	var audioSynthesizer conversation.ResponseAudioSynthesizer
	if synthesizer != nil {
		audioSynthesizer = responseSpeechSynthesizer{synthesizer: synthesizer, allowSentence: true}
	}
	return conversation.NewResponseDeliveryService(websocketResponseSink{writer: writer}, audioSynthesizer, tracker, mediaDeliveryRecorder(agent))
}

// collectingDeliveryService 组装操作台 HTTP 语音路径的请求内投递服务：
// 收集型 sink + 请求内内存 tracker（一次性回合单段完整 WAV 输出）。
func collectingDeliveryService(agent *companion.Agent, synthesizer speechSynthesizer, sink conversation.ResponseSink) *conversation.ResponseDeliveryService {
	var audioSynthesizer conversation.ResponseAudioSynthesizer
	if synthesizer != nil {
		audioSynthesizer = responseSpeechSynthesizer{synthesizer: synthesizer, allowSentence: false}
	}
	return conversation.NewResponseDeliveryService(sink, audioSynthesizer, newReplyDeliveryTracker(), mediaDeliveryRecorder(agent))
}
