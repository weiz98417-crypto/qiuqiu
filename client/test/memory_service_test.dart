import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/services/memory_service.dart';

void main() {
  test('lists memories with bearer auth and parses items', () async {
    final client = MockClient((request) async {
      expect(request.method, 'GET');
      expect(request.url.toString(), 'http://127.0.0.1:8080/api/me/memories');
      expect(request.headers['Authorization'], 'Bearer token-1');
      return http.Response(
        jsonEncode({
          'memories': [
            {
              'id': 'memory_a',
              'kind': 'taste_evidence',
              'kindLabel': '偏好',
              'summary': '喜欢高位压迫',
              'createdAt': '2026-07-15T20:00:00Z',
              'source': 'match',
            }
          ],
          'total': 1,
          'updatedAt': '2026-07-15T20:01:00Z',
        }),
        200,
        headers: {'content-type': 'application/json'},
      );
    });
    final service = MemoryService(client: client);
    final result = await service.fetchMemories(
      baseUrl: 'ws://127.0.0.1:8080/ws/match/test',
      accessToken: 'token-1',
    );
    expect(result.total, 1);
    expect(result.memories.single.id, 'memory_a');
    expect(result.memories.single.kindLabel, '偏好');
    expect(result.memories.single.summary, '喜欢高位压迫');
    expect(result.memories.single.source, 'match');
    service.close();
  });

  test('single delete returns false on 404 and throws on server errors',
      () async {
    final paths = <String>[];
    final client = MockClient((request) async {
      paths.add('${request.method} ${request.url.path}');
      expect(request.headers['Authorization'], 'Bearer token-1');
      if (request.url.path.endsWith('/missing')) {
        return http.Response('memory not found', 404);
      }
      if (request.url.path.endsWith('/boom')) {
        return http.Response('server error', 500);
      }
      return http.Response(jsonEncode({'deleted': true, 'id': 'a b'}), 200);
    });
    final service = MemoryService(client: client);
    expect(
      await service.deleteMemory(
        baseUrl: 'https://qiuqiu.example',
        accessToken: 'token-1',
        memoryId: 'a b',
      ),
      isTrue,
    );
    expect(
      await service.deleteMemory(
        baseUrl: 'https://qiuqiu.example',
        accessToken: 'token-1',
        memoryId: 'missing',
      ),
      isFalse,
    );
    await expectLater(
      service.deleteMemory(
        baseUrl: 'https://qiuqiu.example',
        accessToken: 'token-1',
        memoryId: 'boom',
      ),
      throwsA(isA<MemoryServiceException>()
          .having((error) => error.statusCode, 'statusCode', 500)),
    );
    expect(paths.first, 'DELETE /api/me/memories/a%20b');
    service.close();
  });

  test('clear requires confirm body and returns deleted count', () async {
    final client = MockClient((request) async {
      expect(request.method, 'DELETE');
      expect(request.url.path, '/api/me/memories');
      expect(jsonDecode(request.body), {'confirm': true});
      return http.Response(jsonEncode({'deletedCount': 3}), 200);
    });
    final service = MemoryService(client: client);
    expect(
      await service.clearMemories(
        baseUrl: 'http://localhost:8080',
        accessToken: 'token-clear',
      ),
      3,
    );
    service.close();
  });

  test('list failure surfaces status code', () async {
    final service = MemoryService(
      client: MockClient((_) async => http.Response('unauthorized', 401)),
    );
    await expectLater(
      service.fetchMemories(
        baseUrl: 'http://localhost:8080',
        accessToken: 'expired',
      ),
      throwsA(isA<MemoryServiceException>()
          .having((error) => error.statusCode, 'statusCode', 401)),
    );
    service.close();
  });
}
