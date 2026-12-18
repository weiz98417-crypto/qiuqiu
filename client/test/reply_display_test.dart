import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/screens/reply_display.dart';

void main() {
  test('rejects unknown presentation commands', () {
    expect(
      CompanionPresentation.fromReplyData({
        'presentation': {
          'expression': 'javascript:alert',
          'motion': 'cheer',
        },
      }),
      isNull,
    );
  });

  test('legacy expressions use the same safety whitelist', () {
    expect(CompanionPresentation.normalizeExpression('excited'), 'excited');
    expect(CompanionPresentation.normalizeExpression('deflated'), 'sad');
    expect(
        CompanionPresentation.normalizeExpression('javascript:alert'), isNull);
  });

  test('maps supported backend presentation aliases safely', () {
    final presentation = CompanionPresentation.fromReplyData({
      'presentation': {
        'expression': 'deflated',
        'motion': 'settle',
        'voiceStyle': 'low_disappointed',
        'returnMode': 'decay_to_focus',
      },
    });
    expect(presentation?.expression, 'sad');
    expect(presentation?.motion, 'idle');
  });
  test('single sentence reply does not invent companion filler', () {
    expect(splitReplyForDisplay('这脚真离谱。'), ('这脚真离谱。', ''));
  });

  test('multi sentence reply keeps the actual second layer', () {
    expect(
      splitReplyForDisplay('还是越了。白喊。'),
      ('还是越了。', '白喊。'),
    );
  });

  test('reply presentation parses the server embodiment contract', () {
    final presentation = CompanionPresentation.fromReplyData({
      'presentation': {
        'expression': 'deflated',
        'motion': 'settle',
        'voiceStyle': 'low_disappointed',
        'voiceEnergy': 0.35,
        'voiceSpeed': 0.92,
        'holdMs': 2800,
        'returnMode': 'decay_to_focus',
      },
    });

    expect(presentation, isNotNull);
    expect(presentation!.expression, 'sad');
    expect(presentation.motion, 'idle');
    expect(presentation.voiceStyle, 'low_disappointed');
    expect(presentation.voiceSpeed, 0.92);
    expect(presentation.hold, const Duration(milliseconds: 2800));
    expect(presentation.returnMode, 'decay_to_focus');
  });

  test('presentation return mode chooses the planned resting state', () {
    const base = CompanionPresentation(
      expression: 'deflated',
      motion: 'settle',
      voiceStyle: 'low_disappointed',
      voiceEnergy: 0.35,
      voiceSpeed: 0.92,
      hold: Duration(milliseconds: 2800),
      returnMode: 'decay_to_focus',
    );

    expect(presentationReturnState(base), ('focus', 'focus'));
    expect(
      presentationReturnState(base.copyWith(returnMode: 'decay_to_listening')),
      ('listening', 'listen'),
    );
    expect(
      presentationReturnState(base.copyWith(returnMode: 'decay_to_idle')),
      ('idle', 'idle'),
    );
  });

  test('accepts expanded Live2D motion groups and parses state', () {
    final presentation = CompanionPresentation.fromReplyData({
      'presentation': {
        'state': 'waiting',
        'expression': 'tense',
        'motion': 'tense',
        'voiceStyle': 'tense',
        'voiceSpeed': 0.92,
        'holdMs': 2400,
        'returnMode': 'decay_to_focus',
      },
    });
    expect(presentation, isNotNull);
    expect(presentation!.state, 'waiting');
    expect(presentation.expression, 'nervous');
    expect(presentation.motion, 'tense');
    expect(presentation.voiceStyle, 'tense');

    for (final motion in ['analysis', 'agree', 'miss', 'celebrate', 'complain', 'wave']) {
      expect(
        CompanionPresentation.fromReplyData({
          'presentation': {'expression': 'thinking', 'motion': motion, 'voiceStyle': 'calm', 'returnMode': 'decay_to_focus'},
        }),
        isNotNull,
        reason: motion,
      );
    }
    expect(
      CompanionPresentation.fromReplyData({
        'presentation': {
          'state': 'unknown-state',
          'expression': 'tease',
          'motion': 'agree',
          'voiceStyle': 'warm',
          'returnMode': 'decay_to_focus',
        },
      }),
      isNull,
    );
    expect(
      CompanionPresentation.fromReplyData({
        'presentation': {
          'expression': 'deflated',
          'motion': 'slump',
          'voiceStyle': 'soft',
          'returnMode': 'decay_to_focus',
        },
      })?.motion,
      'miss',
    );
    expect(
      CompanionPresentation.fromReplyData({
        'presentation': {
          'expression': 'nervous',
          'motion': 'hold',
          'voiceStyle': 'tense',
          'returnMode': 'decay_to_focus',
        },
      })?.motion,
      'tense',
    );
  });

  test('clamps voice speed into the safe range', () {
    expect(CompanionPresentation.normalizeVoiceSpeed(1.3), 1.1);
    expect(CompanionPresentation.normalizeVoiceSpeed(0.5), 0.9);
    expect(CompanionPresentation.normalizeVoiceSpeed(1.0), 1.0);
    expect(CompanionPresentation.normalizeVoiceSpeed(double.nan), 1.0);
    final presentation = CompanionPresentation.fromReplyData({
      'presentation': {
        'expression': 'excited',
        'motion': 'cheer',
        'voiceStyle': 'excited',
        'voiceSpeed': 1.3,
        'returnMode': 'decay_to_focus',
      },
    });
    expect(presentation?.voiceSpeed, 1.1);
  });

  test('rejects unknown expanded motions', () {
    expect(
      CompanionPresentation.fromReplyData({
        'presentation': {
          'expression': 'chat',
          'motion': 'javascript:alert',
          'voiceStyle': 'natural',
          'returnMode': 'decay_to_focus',
        },
      }),
      isNull,
    );
  });
}
