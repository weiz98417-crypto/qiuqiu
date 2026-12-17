package main

import (
	"context"
	log "qiuqiu/internal/observability"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/relationship"
)

type websocketResponseSink struct{ writer *wsWriter }

func (sink websocketResponseSink) DeliverReply(_ context.Context, delivery conversation.ReplyDelivery) error {
	data := qiuqiuReplyData(
		delivery.Text,
		delivery.TraceID,
		delivery.Source,
		delivery.EventID,
		delivery.DeliveryKey,
		delivery.Presentation,
	)
	if delivery.Streaming || delivery.Revision > 0 || delivery.Final || delivery.Fallback {
		data["streaming"] = delivery.Streaming
		data["revision"] = delivery.Revision
		data["final"] = delivery.Final
		if delivery.Fallback {
			data["fallback"] = true
		}
	}
	return sink.writer.SendJSON(map[string]interface{}{
		"type":  "event",
		"event": "qiuqiu_reply",
		"data":  data,
	})
}

func (sink websocketResponseSink) DeliverAudio(_ context.Context, delivery conversation.AudioDelivery) error {
	return sink.writer.SendAudio(map[string]interface{}{
		"type":        "voice_audio",
		"mime":        delivery.MIME,
		"traceId":     delivery.TraceID,
		"byteLength":  len(delivery.Data),
		"eventId":     delivery.EventID,
		"deliveryKey": delivery.DeliveryKey,
		"source":      delivery.Source,
	}, delivery.Data)
}

func (sink websocketResponseSink) DeliverStatus(_ context.Context, status conversation.DeliveryStatus) error {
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
	return sink.writer.SendJSON(message)
}

type responseSpeechSynthesizer struct{ synthesizer speechSynthesizer }

func (adapter responseSpeechSynthesizer) SynthesizeResponse(ctx context.Context, text string, presentation relationship.PresentationPlan) (conversation.SynthesizedAudio, error) {
	result, err := synthesizeReply(ctx, adapter.synthesizer, text, "", presentation)
	if err != nil {
		return conversation.SynthesizedAudio{}, err
	}
	return conversation.SynthesizedAudio{Data: result.AudioData, MIME: result.MimeType}, nil
}

func newResponseDeliveryService(writer *wsWriter, agent *companion.Agent, synthesizer speechSynthesizer, tracker *replyDeliveryTracker, streamingEnabled bool) *conversation.ResponseDeliveryService {
	var audioSynthesizer conversation.ResponseAudioSynthesizer
	if synthesizer != nil {
		audioSynthesizer = responseSpeechSynthesizer{synthesizer: synthesizer}
	}
	recorder := conversation.MediaDeliveryRecorderFunc(func(ctx context.Context, event conversation.MediaDeliveryEvent) error {
		return agent.RecordMediaDelivery(ctx, interaction.Event{
			ID: event.ID, Kind: interaction.KindMediaDelivery, UserID: event.UserID, MatchID: event.MatchID,
			TraceID: event.TraceID, DeliveryKey: event.DeliveryKey, MediaType: event.MediaType,
			DeliveryState: event.DeliveryState, DeliveryReason: event.Reason,
			Source: event.Source, CreatedAt: event.CreatedAt,
		})
	})
	service := conversation.NewResponseDeliveryService(websocketResponseSink{writer: writer}, audioSynthesizer, tracker, recorder)
	if streamingEnabled {
		service.EnableStreaming()
	}
	if agent != nil {
		service.WithResultObserver(func(request conversation.ResponseDeliveryRequest, result conversation.ResponseDeliveryResult) {
			if result.Duplicate || request.Trace.ID == "" || request.Trace.MatchID == "" {
				return
			}
			if !result.Streaming && result.FallbackReason == "" && !result.AudioDelivered {
				return
			}
			trace := request.Trace
			applyVoiceDeliveryResult(&trace, result)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := agent.UpdateTrace(ctx, trace); err != nil {
				log.Printf("voice trace telemetry update error: %v", err)
			}
		})
	}
	return service
}

func applyVoiceDeliveryResult(trace *companion.Trace, result conversation.ResponseDeliveryResult) {
	if trace == nil {
		return
	}
	meta := ensureVoiceMeta(trace.Voice)
	if result.Provider != "" {
		meta.TTSProvider = result.Provider
	}
	meta.TTSStreaming = result.Streaming
	if result.FirstChunkLatencyMS > 0 {
		meta.FirstChunkLatencyMS = result.FirstChunkLatencyMS
	}
	if result.ChunkCount > 0 {
		meta.TTSChunkCount = result.ChunkCount
	}
	if result.SegmentCount > 0 {
		meta.TTSSegmentCount = result.SegmentCount
	}
	if result.LipsyncFrames > 0 {
		meta.LipsyncFrames = result.LipsyncFrames
	}
	if result.TotalBytes > 0 {
		meta.TTSByteCount = result.TotalBytes
		meta.TTSMime = "audio/pcm;rate=24000;format=s16le"
	}
	if result.AudioDelivered {
		meta.TTSStatus = "ok"
		meta.FallbackReason = ""
	}
	if result.FallbackReason != "" {
		meta.TTSStatus = "skipped"
		if result.FallbackFailed {
			meta.TTSStatus = "failed"
			meta.TTSError = result.FallbackReason
		}
		meta.FallbackReason = result.FallbackReason
	}
	trace.Voice = meta
}

func (sink websocketResponseSink) DeliverStreamStart(_ context.Context, start conversation.StreamStart) error {
	return sink.writer.SendJSON(map[string]interface{}{
		"type":        "voice_stream_start",
		"traceId":     start.TraceID,
		"deliveryKey": start.DeliveryKey,
		"mime":        start.MIME,
		"sampleRate":  start.SampleRate,
		"channels":    start.Channels,
		"encoding":    start.Encoding,
		"source":      start.Source,
		"eventId":     start.EventID,
	})
}

func (sink websocketResponseSink) DeliverStreamChunk(_ context.Context, chunk conversation.StreamChunkDelivery) error {
	meta := map[string]interface{}{
		"type":         "voice_audio_chunk",
		"traceId":      chunk.TraceID,
		"deliveryKey":  chunk.DeliveryKey,
		"segmentIndex": chunk.SegmentIndex,
		"chunkIndex":   chunk.ChunkIndex,
		"finalChunk":   chunk.FinalChunk,
	}
	meta["startMs"] = chunk.StartMs
	if chunk.Lipsync != nil {
		meta["lipsync"] = chunk.Lipsync
		if chunk.Lipsync.DurationMS > 0 {
			meta["durationMs"] = chunk.Lipsync.DurationMS
		}
	}
	if len(chunk.Audio) == 0 {
		return sink.writer.SendJSON(meta)
	}
	return sink.writer.SendAudio(meta, chunk.Audio)
}

func (sink websocketResponseSink) DeliverStreamEnd(_ context.Context, end conversation.StreamEnd) error {
	message := map[string]interface{}{
		"type":        "voice_stream_end",
		"traceId":     end.TraceID,
		"deliveryKey": end.DeliveryKey,
		"segments":    end.Segments,
		"totalBytes":  end.TotalBytes,
	}
	if end.Status != "" {
		message["status"] = end.Status
	}
	if end.Reason != "" {
		message["reason"] = end.Reason
	}
	return sink.writer.SendJSON(message)
}
