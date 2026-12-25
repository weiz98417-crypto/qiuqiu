import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/turn_detector.dart';

/// 在途文本更新、超时重询及换轮的回归：utteranceId、独立 queryId 和
/// 文本快照共同限定结果资格，迟到 true/null 均不得污染当前查询。
void main() {
  TurnDecisionContext ctx(int silenceMs) => TurnDecisionContext(
        utteranceDuration: const Duration(seconds: 2),
        trailingSilence: Duration(milliseconds: silenceMs),
      );

  test('在途结论迟到于 partial 文本更新：不得按旧文本结论提前判完', () {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(send: (message) {
      sent.add(message);
      return true;
    });
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    expect(model.call(ctx(600)), isNull); // 查询 1（文本「好进了」）在途
    // partial 更新：用户还在说话，文本变为「好进了这次进攻」。
    model.noteText(utteranceId: 'utt-1', text: '好进了这次进攻');
    // 查询 1 的结论此刻才回来——它判定的是旧文本「好进了」。
    model.acceptResult(
        utteranceId: 'utt-1',
        queryId: sent.first['queryId'] as String,
        isComplete: true);
    // 旧文本的结论不得对已更新的文本生效：应按未决处理（null），带新
    // 文本重询。
    expect(model.call(ctx(700)), isNull, reason: '基于旧文本的在途结论不得污染更新后的文本');
  });

  test('丢弃迟到旧文本结论后按新文本重询', () async {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(
      send: (message) {
        sent.add(message);
        return true;
      },
      resendThrottle: const Duration(milliseconds: 5),
      queryTimeout: const Duration(milliseconds: 10),
    );
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    expect(model.call(ctx(600)), isNull); // 查询 1（旧文本）在途
    model.noteText(utteranceId: 'utt-1', text: '好进了这次进攻');
    model.acceptResult(
        utteranceId: 'utt-1',
        queryId: sent.first['queryId'] as String,
        isComplete: true); // 旧文本结论
    // 越过超时与节流窗：结论应按未决处理，重询必须带新文本。
    await Future<void>.delayed(const Duration(milliseconds: 20));
    final verdict = model.call(ctx(700));
    expect(verdict, isNot(true), reason: '迟到于文本更新的旧结论不得作为判完依据');
    expect(sent.length, 2, reason: '旧结论作废后应带新文本重询');
    expect(sent.last['text'], '好进了这次进攻');
  });

  for (final lateVerdict in <bool?>[true, false, null]) {
    test('超时旧结果 $lateVerdict 不得占用新文本查询的身份', () async {
      final sent = <Map<String, dynamic>>[];
      final model = RemoteTurnModel(
        send: (message) {
          sent.add(message);
          return true;
        },
        resendThrottle: Duration.zero,
        queryTimeout: const Duration(milliseconds: 10),
      );
      addTearDown(model.dispose);
      model.beginUtterance('utt-1');
      model.noteText(utteranceId: 'utt-1', text: '好进了');
      expect(model.call(ctx(600)), isNull);
      final oldQueryId = sent.single['queryId'] as String;
      await Future<void>.delayed(const Duration(milliseconds: 30));
      model.noteText(utteranceId: 'utt-1', text: '好进了这次进攻');
      expect(model.call(ctx(700)), isNull);
      final currentQueryId = sent.last['queryId'] as String;
      expect(currentQueryId, isNot(oldQueryId));

      // Q1 迟到；不能清 Q2 的在途状态，不能把 null 设成不可用。
      model.acceptResult(
          utteranceId: 'utt-1', queryId: oldQueryId, isComplete: lateVerdict);
      expect(model.call(ctx(800)), isNull);
      expect(sent.length, 2);
      model.acceptResult(
          utteranceId: 'utt-1', queryId: currentQueryId, isComplete: false);
      expect(model.call(ctx(900)), isFalse);
    });
  }

  test('同文本超时重询也使用新 queryId，旧结果不可复活', () async {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(
      send: (message) {
        sent.add(message);
        return true;
      },
      resendThrottle: Duration.zero,
      queryTimeout: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    model.call(ctx(600));
    final oldQueryId = sent.single['queryId'] as String;
    await Future<void>.delayed(const Duration(milliseconds: 30));
    model.acceptResult(
        utteranceId: 'utt-1', queryId: oldQueryId, isComplete: true);
    expect(model.call(ctx(700)), isNull);
    expect(sent.length, 2);
    final currentQueryId = sent.last['queryId'] as String;
    expect(currentQueryId, isNot(oldQueryId));
    model.acceptResult(
        utteranceId: 'utt-1', queryId: oldQueryId, isComplete: null);
    model.acceptResult(
        utteranceId: 'utt-1', queryId: currentQueryId, isComplete: true);
    expect(model.call(ctx(800)), isTrue);
  });

  test('旧服务端无 queryId 的回报不能绑定新查询，超时后仍可降级', () async {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(
      send: (message) {
        sent.add(message);
        return true;
      },
      resendThrottle: Duration.zero,
      queryTimeout: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    model.call(ctx(600));
    model.acceptResult(utteranceId: 'utt-1', isComplete: true);
    model.acceptResult(utteranceId: 'utt-1', isComplete: null);
    expect(model.call(ctx(700)), isNull);
    expect(sent.length, 1);
    await Future<void>.delayed(const Duration(milliseconds: 30));
    expect(model.call(ctx(1400)), isNull);
    expect(sent.length, 2);
  });

  test('匹配 ID 但文本已变化的 null 也必须作废', () {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(
      send: (message) {
        sent.add(message);
        return true;
      },
      resendThrottle: Duration.zero,
    );
    addTearDown(model.dispose);
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    model.call(ctx(600));
    model.noteText(utteranceId: 'utt-1', text: '好进了这次进攻');
    model.acceptResult(
        utteranceId: 'utt-1',
        queryId: sent.single['queryId'] as String,
        isComplete: null);
    expect(model.call(ctx(700)), isNull);
    expect(sent.length, 2);
    model.acceptResult(
        utteranceId: 'utt-1',
        queryId: sent.last['queryId'] as String,
        isComplete: true);
    expect(model.call(ctx(800)), isTrue);
  });

  test('换轮不复用 queryId，重复旧回报不覆盖已接受结论', () {
    final sent = <Map<String, dynamic>>[];
    final model = RemoteTurnModel(send: (message) {
      sent.add(message);
      return true;
    });
    addTearDown(model.dispose);
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '好进了');
    model.call(ctx(600));
    final oldQueryId = sent.single['queryId'] as String;
    // 即便宿主重新绑定相同 utteranceId，旧查询也必须失效。
    model.beginUtterance('utt-1');
    model.noteText(utteranceId: 'utt-1', text: '下半场刚开始');
    model.call(ctx(600));
    final currentQueryId = sent.last['queryId'] as String;
    expect(currentQueryId, isNot(oldQueryId));
    model.acceptResult(
        utteranceId: 'utt-1', queryId: oldQueryId, isComplete: null);
    model.acceptResult(
        utteranceId: 'utt-1', queryId: currentQueryId, isComplete: false);
    model.acceptResult(
        utteranceId: 'utt-1', queryId: currentQueryId, isComplete: true);
    expect(model.call(ctx(700)), isFalse);
  });
}
