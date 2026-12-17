import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/match_session_controller.dart';

void main() {
  test('applies reply revisions monotonically and replaces with final revision', () {
    final controller = MatchSessionController();
    expect(
      controller.receiveReply(
        text: '第一句。',
        detail: '',
        source: 'conversation',
        traceId: 'trace-rev-1',
        revision: 1,
        streaming: true,
        finalRevision: false,
      ),
      isTrue,
    );
    controller.takeCommands();
    expect(controller.state.replyText, '第一句。');
    expect(
      controller.receiveReply(
        text: '过期修订',
        detail: '',
        source: 'conversation',
        traceId: 'trace-rev-1',
        revision: 1,
        streaming: true,
        finalRevision: false,
      ),
      isFalse,
    );
    expect(
      controller.receiveReply(
        text: '第一句。第二句。',
        detail: '',
        source: 'conversation',
        traceId: 'trace-rev-1',
        revision: 2,
        streaming: true,
        finalRevision: true,
      ),
      isTrue,
    );
    expect(controller.state.replyText, '第一句。第二句。');
    final commands = controller.takeCommands();
    final displayed = commands.whereType<SendSocketCommand>().where(
          (command) => command.message['type'] == 'reply_displayed',
        );
    expect(displayed.length, 1);
  });

  test('match reaction streaming revisions are not deduped before final', () {
    final controller = MatchSessionController();
    expect(
      controller.receiveReply(
        text: '进了！',
        detail: '',
        source: 'match_reaction',
        eventId: 'goal-stream',
        deliveryKey: 'goal-stream:1:confirmed',
        traceId: 'trace-goal-stream',
        revision: 1,
        streaming: true,
        finalRevision: false,
      ),
      isTrue,
    );
    expect(
      controller.receiveReply(
        text: '进了！这球漂亮。',
        detail: '',
        source: 'match_reaction',
        eventId: 'goal-stream',
        deliveryKey: 'goal-stream:1:confirmed',
        traceId: 'trace-goal-stream',
        revision: 2,
        streaming: true,
        finalRevision: true,
      ),
      isTrue,
    );
    expect(
      controller.receiveReply(
        text: '重复最终修订',
        detail: '',
        source: 'match_reaction',
        eventId: 'goal-stream',
        deliveryKey: 'goal-stream:1:confirmed',
        traceId: 'trace-goal-stream',
        revision: 3,
        streaming: true,
        finalRevision: true,
      ),
      isFalse,
    );
  });

  test('accepts ordered stream chunks and drops duplicates or late chunks', () {
    final controller = MatchSessionController();
    expect(
      controller.beginAudioStream(
        traceId: 'trace-stream-1',
        deliveryKey: 'goal-stream-2',
        soundEnabled: true,
      ),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-stream-1',
        segmentIndex: 0,
        chunkIndex: 0,
      ),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-stream-1',
        segmentIndex: 0,
        chunkIndex: 0,
      ),
      isFalse,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-stream-1',
        segmentIndex: 1,
        chunkIndex: 0,
      ),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-stream-1',
        segmentIndex: 0,
        chunkIndex: 1,
      ),
      isFalse,
    );
    expect(
      controller.endAudioStream(traceId: 'trace-stream-1'),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-stream-1',
        segmentIndex: 2,
        chunkIndex: 0,
      ),
      isFalse,
    );
    expect(
      controller.beginAudioStream(
        traceId: 'trace-other',
        deliveryKey: 'goal-stream-2',
        soundEnabled: true,
      ),
      isFalse,
    );
  });

  test('muted stream start sends skipped receipt and tombstones late chunks', () {
    final controller = MatchSessionController();
    expect(
      controller.beginAudioStream(
        traceId: 'trace-muted',
        deliveryKey: 'muted-key',
        soundEnabled: false,
      ),
      isFalse,
    );
    final commands = controller.takeCommands().whereType<SendSocketCommand>();
    expect(commands.length, 1);
    expect(commands.first.message['type'], 'voice_playback');
    expect(commands.first.message['state'], 'skipped');
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-muted',
        segmentIndex: 0,
        chunkIndex: 0,
      ),
      isFalse,
    );
  });

  test('interrupt tombstones active stream and pauses audio', () {
    final controller = MatchSessionController();
    expect(
      controller.beginAudioStream(
        traceId: 'trace-interrupt',
        deliveryKey: 'interrupt-key',
        soundEnabled: true,
      ),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-interrupt',
        segmentIndex: 0,
        chunkIndex: 0,
      ),
      isTrue,
    );
    controller.interrupt();
    expect(controller.takeCommands(), contains(isA<PauseAudioCommand>()));
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-interrupt',
        segmentIndex: 0,
        chunkIndex: 1,
      ),
      isFalse,
    );
    expect(
      controller.beginAudioStream(
        traceId: 'trace-interrupt',
        deliveryKey: 'interrupt-key-2',
        soundEnabled: true,
      ),
      isFalse,
    );
  });

  test('stream end with fallback status pauses remaining audio and ignores end', () {
    final controller = MatchSessionController();
    expect(
      controller.beginAudioStream(
        traceId: 'trace-fallback',
        deliveryKey: 'fallback-key',
        soundEnabled: true,
      ),
      isTrue,
    );
    expect(
      controller.acceptAudioStreamChunk(
        traceId: 'trace-fallback',
        segmentIndex: 0,
        chunkIndex: 0,
      ),
      isTrue,
    );
    expect(
      controller.endAudioStream(
        traceId: 'trace-fallback',
        status: 'fallback',
      ),
      isFalse,
    );
    expect(controller.takeCommands(), contains(isA<PauseAudioCommand>()));
  });
}
