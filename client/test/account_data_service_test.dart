import 'dart:convert';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/services/account_data_service.dart';

void main() {
  test('account summary reads all projections using the logged in token',
      () async {
    final paths = <String>[];
    final service = AccountDataService(client: MockClient((request) async {
      expect(request.headers['Authorization'], 'Bearer client-account-token');
      paths.add(request.url.path);
      final bodies = {
        '/api/me/portrait': {
          'entries': [
            {'content': '支持西班牙'}
          ]
        },
        '/api/me/moments': {
          'moments': [
            {'content': '一起看到佩德里进球'}
          ]
        },
        '/api/me/threads': {
          'threads': [
            {'content': '下半场再聊'}
          ]
        },
      };
      return http.Response(jsonEncode(bodies[request.url.path]), 200,
          headers: {'content-type': 'application/json; charset=utf-8'});
    }));
    final data = await service.fetch(
        baseUrl: 'http://localhost:18090', accessToken: 'client-account-token');
    expect(paths.toSet(),
        {'/api/me/portrait', '/api/me/moments', '/api/me/threads'});
    expect([data.portraits, data.moments, data.threads], [1, 1, 1]);
    expect(data.preview, '支持西班牙');
    expect(data.isEmpty, isFalse);
    service.close();
  });
  test('empty account is distinguishable from a failed request', () async {
    final empty = AccountDataService(
        client: MockClient((_) async =>
            http.Response('{"entries":[],"moments":[],"threads":[]}', 200)));
    expect(
        (await empty.fetch(baseUrl: 'http://localhost', accessToken: 'token'))
            .isEmpty,
        isTrue);
    empty.close();
    final failed = AccountDataService(
        client: MockClient((_) async => http.Response('{}', 503)));
    await expectLater(
        failed.fetch(baseUrl: 'http://localhost', accessToken: 'token'),
        throwsException);
    failed.close();
  });
}
