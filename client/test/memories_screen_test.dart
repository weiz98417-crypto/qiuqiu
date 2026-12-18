import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/screens/memories_screen.dart';
import 'package:qiuqiu/screens/settings_screen.dart';
import 'package:qiuqiu/services/memory_service.dart';
import 'package:qiuqiu/services/preferences_service.dart';

Map<String, dynamic> _item(String id, String kind, String label, String summary) {
  return {
    'id': id,
    'kind': kind,
    'kindLabel': label,
    'summary': summary,
    'createdAt': '2026-07-15T20:00:00Z',
    'source': 'match',
  };
}

http.Response _json(Map<String, dynamic> body, {int status = 200}) {
  return http.Response(
    jsonEncode(body),
    status,
    headers: {'content-type': 'application/json'},
  );
}

Widget _app(Widget home) => MaterialApp(home: home);

void main() {
  testWidgets('groups memories by friendly category without internal terms',
      (tester) async {
    final service = MemoryService(
      client: MockClient((request) async {
        expect(request.headers['Authorization'], 'Bearer token-1');
        return _json({
          'memories': [
            _item('m-taste', 'taste_evidence', '偏好', '喜欢高位压迫'),
            _item('m-thread', 'open_thread', '未完话题', '定位球防守'),
            _item('m-moment', 'shared_moment', '共同瞬间', '那个绝杀球'),
            _item('m-episode', 'match_episode', '比赛回忆', '和你看的西班牙 2-1 德国'),
            _item('m-boundary', 'boundary', '相处规则', '不打听工作细节'),
          ],
          'total': 5,
          'updatedAt': '2026-07-15T20:00:00Z',
        });
      }),
    );
    await tester.pumpWidget(_app(MemoriesScreen(
      memoryService: service,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();

    expect(find.text('你的偏好'), findsOneWidget);
    expect(find.text('聊到一半的事'), findsOneWidget);
    expect(find.text('一起记住的瞬间'), findsOneWidget);
    expect(find.text('一起看过的比赛'), findsOneWidget);
    expect(find.text('相处约定'), findsOneWidget);
    expect(find.text('喜欢高位压迫'), findsOneWidget);
    expect(find.text('和你看的西班牙 2-1 德国'), findsOneWidget);
    expect(find.text('2026-07-15'), findsWidgets);
    expect(find.textContaining('taste_evidence'), findsNothing);
    expect(find.textContaining('m-taste'), findsNothing);
    expect(find.textContaining('embedding'), findsNothing);
    service.close();
  });

  testWidgets('delete asks for confirmation, cancel sends nothing, confirm refreshes',
      (tester) async {
    var deleted = false;
    var deleteRequests = 0;
    final service = MemoryService(
      client: MockClient((request) async {
        if (request.method == 'DELETE') {
          deleteRequests++;
          deleted = true;
          return _json({'deleted': true, 'id': 'm-taste'});
        }
        return _json({
          'memories': deleted
              ? [_item('m-thread', 'open_thread', '未完话题', '定位球防守')]
              : [
                  _item('m-taste', 'taste_evidence', '偏好', '喜欢高位压迫'),
                  _item('m-thread', 'open_thread', '未完话题', '定位球防守'),
                ],
          'total': deleted ? 1 : 2,
          'updatedAt': '2026-07-15T20:00:00Z',
        });
      }),
    );
    await tester.pumpWidget(_app(MemoriesScreen(
      memoryService: service,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();

    await tester.tap(find.byTooltip('删除').first);
    await tester.pumpAndSettle();
    expect(find.text('删除这条记忆？'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(find.text('删除这条记忆？'), findsNothing);
    expect(deleteRequests, 0);
    expect(find.text('喜欢高位压迫'), findsOneWidget);

    await tester.tap(find.byTooltip('删除').first);
    await tester.pumpAndSettle();
    await tester.tap(find.text('删除'));
    await tester.pumpAndSettle();
    expect(deleteRequests, 1);
    expect(find.text('喜欢高位压迫'), findsNothing);
    expect(find.text('定位球防守'), findsOneWidget);
    service.close();
  });

  testWidgets('clear all requires explicit confirmation and shows empty state',
      (tester) async {
    var cleared = false;
    var clearRequests = 0;
    String? clearBody;
    final service = MemoryService(
      client: MockClient((request) async {
        if (request.method == 'DELETE') {
          clearRequests++;
          clearBody = request.body;
          cleared = true;
          return _json({'deletedCount': 1});
        }
        return _json({
          'memories': cleared
              ? []
              : [_item('m-taste', 'taste_evidence', '偏好', '喜欢高位压迫')],
          'total': cleared ? 0 : 1,
          'updatedAt': '2026-07-15T20:00:00Z',
        });
      }),
    );
    await tester.pumpWidget(_app(MemoriesScreen(
      memoryService: service,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();
    await tester.tap(find.text('清空全部'));
    await tester.pumpAndSettle();
    expect(find.text('清空全部记忆？'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(clearRequests, 0);

    await tester.tap(find.text('清空全部'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('清空'));
    await tester.pumpAndSettle();
    expect(clearRequests, 1);
    expect(jsonDecode(clearBody!), {'confirm': true});
    expect(find.text('球球还没记住什么，一起看场球吧'), findsOneWidget);
    service.close();
  });

  testWidgets('empty state and error retry remain usable', (tester) async {
    var calls = 0;
    final service = MemoryService(
      client: MockClient((request) async {
        calls++;
        if (calls == 1) return http.Response('boom', 503);
        return _json({
          'memories': [_item('m-taste', 'taste_evidence', '偏好', '喜欢高位压迫')],
          'total': 1,
          'updatedAt': '2026-07-15T20:00:00Z',
        });
      }),
    );
    await tester.pumpWidget(_app(MemoriesScreen(
      memoryService: service,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();
    expect(find.text('记忆暂时没读出来'), findsOneWidget);
    await tester.tap(find.text('重试'));
    await tester.pumpAndSettle();
    expect(find.text('喜欢高位压迫'), findsOneWidget);

    final emptyService = MemoryService(
      client: MockClient((_) async => _json({
            'memories': [],
            'total': 0,
            'updatedAt': '2026-07-15T20:00:00Z',
          })),
    );
    await tester.pumpWidget(_app(MemoriesScreen(
      key: UniqueKey(),
      memoryService: emptyService,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();
    expect(find.text('球球还没记住什么，一起看场球吧'), findsOneWidget);
    expect(find.text('清空全部'), findsNothing);
    service.close();
    emptyService.close();
  });

  testWidgets('settings screen exposes 球球记住的事 entry', (tester) async {
    final service = MemoryService(
      client: MockClient((_) async => _json({
            'memories': [],
            'total': 0,
            'updatedAt': '2026-07-15T20:00:00Z',
          })),
    );
    await tester.pumpWidget(_app(SettingsScreen(
      initialProfile: const UserProfile(
        nickname: '',
        favoriteTeam: '利物浦',
        talkativeness: 'normal',
      ),
      onSave: (_) async {},
      memoryService: service,
      baseUrl: 'http://localhost:8080',
      accessToken: 'token-1',
    )));
    await tester.pumpAndSettle();
    final entry = find.text('看看球球记住了什么，也可以随时忘掉');
    await tester.scrollUntilVisible(entry, 200,
        scrollable: find.byType(Scrollable).first);
    await tester.pumpAndSettle();
    await tester.tap(entry);
    await tester.pumpAndSettle();
    expect(find.text('球球还没记住什么，一起看场球吧'), findsOneWidget);
    service.close();
  });
}
