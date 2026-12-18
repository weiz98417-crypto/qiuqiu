import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/match_session_controller.dart';

void main() {
  test('memory_control_result updates revision and notice', () {
    final controller = MatchSessionController();
    controller.dispatch(const MemoryControlResultSessionEvent(
      action: 'delete',
      ok: true,
    ));
    expect(controller.state.memoryControlRevision, 1);
    expect(controller.state.notice, '已经忘掉这条记忆');

    controller.dispatch(const MemoryControlResultSessionEvent(
      action: 'clear',
      ok: true,
      deletedCount: 3,
    ));
    expect(controller.state.memoryControlRevision, 2);
    expect(controller.state.notice, '已经清空记忆');

    controller.dispatch(const MemoryControlResultSessionEvent(
      action: 'delete',
      ok: false,
      error: 'not_found',
    ));
    expect(controller.state.memoryControlRevision, 2);
    expect(controller.state.notice, '这条记忆已经不在了');
    controller.dispose();
  });

  test('requestMemoryControl emits protocol messages with confirmation', () {
    final controller = MatchSessionController();
    controller.requestMemoryControl('list');
    controller.requestMemoryControl('delete', memoryId: 'memory_abc');
    controller.requestMemoryControl('clear', confirm: true);
    final commands = controller.takeCommands();
    expect(commands.length, 3);
    final first = commands[0] as SendSocketCommand;
    final second = commands[1] as SendSocketCommand;
    final third = commands[2] as SendSocketCommand;
    expect(first.message, {'type': 'memory_control', 'action': 'list'});
    expect(second.message, {
      'type': 'memory_control',
      'action': 'delete',
      'memoryId': 'memory_abc',
    });
    expect(third.message, {
      'type': 'memory_control',
      'action': 'clear',
      'confirm': true,
    });
    controller.dispose();
  });
}
