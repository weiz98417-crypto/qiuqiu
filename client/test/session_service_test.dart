import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/services/session_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

void main() {
  test('logout during 401 cleanup cannot start an anonymous fallback',
      () async {
    SharedPreferences.setMockInitialValues({
      'session_user_id': 'usr_old',
      'session_id': 'ses_old',
      'session_expires_at': DateTime.now()
          .toUtc()
          .add(const Duration(minutes: 15))
          .toIso8601String(),
    });
    final storage = BlockingClearSessionSecretStore();
    final revokeStarted = Completer<void>();
    var anonymousRequests = 0;
    final service = SessionService(
        secretStorage: storage,
        client: MockClient((request) async {
          if (request.url.path.endsWith('/refresh')) {
            return http.Response('{}', 401);
          }
          if (request.url.path.endsWith('/revoke')) {
            revokeStarted.complete();
            return http.Response('{}', 200);
          }
          anonymousRequests++;
          throw StateError('obsolete anonymous fallback');
        }));
    addTearDown(service.close);
    final ensuring = service.ensureSession(
        baseUrl: 'http://qiuqiu.example', deviceId: 'device_old');
    final rejected = expectLater(ensuring, throwsA(isA<SessionException>()));
    await storage.deleting.future;
    final loggingOut = service.logout(baseUrl: 'http://qiuqiu.example');
    await revokeStarted.future;
    storage.releaseDelete.complete();
    await loggingOut;
    await rejected;
    expect(anonymousRequests, 0);
    expect(storage.values, isEmpty);
  });

  test('logout notifies immediately and fences a delayed refresh response',
      () async {
    SharedPreferences.setMockInitialValues({
      'session_user_id': 'usr_old',
      'session_id': 'ses_old',
      'session_expires_at': DateTime.now()
          .toUtc()
          .add(const Duration(minutes: 15))
          .toIso8601String(),
    });
    final refreshStarted = Completer<void>();
    final refreshResponse = Completer<http.Response>();
    final revokeStarted = Completer<void>();
    final revokeResponse = Completer<http.Response>();
    final secretStorage = MemorySessionSecretStore({
      'session_access_token': 'old_access',
      'session_refresh_token': 'old_refresh',
    });
    final service = SessionService(
      secretStorage: secretStorage,
      client: MockClient((request) async {
        if (request.url.path.endsWith('/refresh')) {
          refreshStarted.complete();
          return refreshResponse.future;
        }
        expect(request.url.path, '/api/sessions/revoke');
        expect(jsonDecode(request.body), {'refreshToken': 'old_refresh'});
        revokeStarted.complete();
        return revokeResponse.future;
      }),
    );
    addTearDown(service.close);
    var notifications = 0;
    final subscription = service.onLogout.listen((_) => notifications++);
    addTearDown(subscription.cancel);
    final refreshing = service.ensureSession(
        baseUrl: 'http://qiuqiu.example', deviceId: 'device_old');
    final rejected = expectLater(refreshing, throwsA(isA<SessionException>()));
    await refreshStarted.future;
    final loggingOut = service.logout(baseUrl: 'http://qiuqiu.example');
    expect(notifications, 1);
    await revokeStarted.future;
    revokeResponse.complete(http.Response('{}', 200));
    await loggingOut;
    refreshResponse.complete(http.Response(
        jsonEncode({
          'userId': 'usr_old',
          'sessionId': 'ses_old',
          'accessToken': 'late_access',
          'refreshToken': 'late_refresh',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        200));
    await rejected;
    expect(secretStorage.values, isEmpty);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString('session_user_id'), isNull);
    expect(prefs.getString('session_expires_at'), isNull);
  });

  test('normalizes websocket URLs to the session API origin', () {
    expect(
      normalizeAPIBaseURL('wss://qiuqiu.example/ws/match/test'),
      'https://qiuqiu.example',
    );
    expect(
      normalizeAPIBaseURL('ws://10.0.2.2:8080/ws/match/test'),
      'http://10.0.2.2:8080',
    );
    expect(
      normalizeAPIBaseURL(
          'ws://127.0.0.1:8080/ws/match/demo-user-facing-flow?matchId=demo-user-facing-flow#live'),
      'http://127.0.0.1:8080',
    );
  });

  test('creates an anonymous session and persists rotated credentials',
      () async {
    SharedPreferences.setMockInitialValues({});
    var requestCount = 0;
    final client = MockClient((request) async {
      requestCount++;
      expect(request.url.path, '/api/sessions/anonymous');
      expect(jsonDecode(request.body), {'deviceId': 'device_123'});
      return http.Response(
        jsonEncode({
          'userId': 'usr_server',
          'sessionId': 'ses_server',
          'accessToken': 'access_token',
          'refreshToken': 'refresh_token',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        201,
        headers: {'content-type': 'application/json'},
      );
    });
    final secretStorage = MemorySessionSecretStore();
    final service = SessionService(
      client: client,
      secretStorage: secretStorage,
    );

    final credentials = await service.ensureSession(
      baseUrl: 'ws://127.0.0.1:8080/ws/match/test',
      deviceId: 'device_123',
    );

    expect(requestCount, 1);
    expect(credentials.userId, 'usr_server');
    final prefs = await SharedPreferences.getInstance();
    expect(secretStorage.values['session_access_token'], 'access_token');
    expect(prefs.getString('session_access_token'), isNull);
  });

  test('uses the server user id instead of a client supplied identity', () {
    final credentials = SessionCredentials.fromJson({
      'userId': 'usr_server_bound',
      'sessionId': 'ses_server_bound',
      'accessToken': 'access',
      'refreshToken': 'refresh',
      'expiresAt': DateTime.now()
          .toUtc()
          .add(const Duration(minutes: 15))
          .toIso8601String(),
    });

    expect(credentials.userId, 'usr_server_bound');
  });

  test('keeps the client online when secure storage is unavailable', () async {
    SharedPreferences.setMockInitialValues({});
    final paths = <String>[];
    final client = MockClient((request) async {
      paths.add(request.url.path);
      return http.Response(
        jsonEncode({
          'userId': 'usr_memory',
          'sessionId': 'ses_memory',
          'accessToken': 'access_memory',
          'refreshToken': 'refresh_memory',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        request.url.path.endsWith('/anonymous') ? 201 : 200,
      );
    });
    final service = SessionService(
      client: client,
      secretStorage: ThrowingSessionSecretStore(),
    );

    await service.ensureSession(
      baseUrl: 'http://127.0.0.1:8080',
      deviceId: 'device_memory',
    );
    await service.ensureSession(
      baseUrl: 'http://127.0.0.1:8080',
      deviceId: 'device_memory',
    );

    expect(paths, [
      '/api/sessions/anonymous',
      '/api/sessions/refresh',
    ]);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString('session_access_token'), isNull);
    expect(prefs.getString('session_refresh_token'), isNull);
  });

  test('discarded sessions are replaced after refresh returns unauthorized',
      () async {
    SharedPreferences.setMockInitialValues({
      'session_access_token': 'old_access',
      'session_refresh_token': 'old_refresh',
      'session_user_id': 'usr_old',
      'session_id': 'ses_old',
      'session_expires_at': DateTime.now()
          .toUtc()
          .add(const Duration(minutes: 15))
          .toIso8601String(),
    });
    final client = MockClient((request) async {
      if (request.url.path == '/api/sessions/refresh') {
        return http.Response('unauthorized', 401);
      }
      return http.Response(
        jsonEncode({
          'userId': 'usr_new',
          'sessionId': 'ses_new',
          'accessToken': 'new_access',
          'refreshToken': 'new_refresh',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        201,
      );
    });
    final credentials = await SessionService(
      client: client,
      secretStorage: MemorySessionSecretStore({
        'session_access_token': 'old_access',
        'session_refresh_token': 'old_refresh',
      }),
    ).ensureSession(baseUrl: 'https://qiuqiu.example', deviceId: 'device_123');

    expect(credentials.userId, 'usr_new');
    expect(credentials.accessToken, 'new_access');
  });

  test('401 rebuild keeps asking for the same deviceId', () async {
    SharedPreferences.setMockInitialValues({
      'session_user_id': 'usr_old',
      'session_id': 'ses_old',
      'session_expires_at': DateTime.now()
          .toUtc()
          .add(const Duration(minutes: 15))
          .toIso8601String(),
    });
    final bodies = <Map<String, dynamic>>[];
    final client = MockClient((request) async {
      bodies.add(jsonDecode(request.body) as Map<String, dynamic>);
      if (request.url.path == '/api/sessions/refresh') {
        return http.Response('unauthorized', 401);
      }
      return http.Response(
        jsonEncode({
          'userId': 'usr_rebuilt',
          'sessionId': 'ses_rebuilt',
          'accessToken': 'rebuilt_access',
          'refreshToken': 'rebuilt_refresh',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        201,
      );
    });
    final credentials = await SessionService(
      client: client,
      secretStorage: MemorySessionSecretStore({
        'session_access_token': 'old_access',
        'session_refresh_token': 'old_refresh',
      }),
    ).ensureSession(baseUrl: 'https://qiuqiu.example', deviceId: 'anon_same');

    // 401 后清令牌重建：匿名请求必须继续携带同一 deviceId，
    // 后端 anonymous_device_identities 才能归还同一个 usr_。
    expect(bodies, hasLength(2));
    expect(bodies[0], {'refreshToken': 'old_refresh'});
    expect(bodies[1], {'deviceId': 'anon_same'});
    expect(credentials.userId, 'usr_rebuilt');
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString('anonymous_user_id'), isNull);
  });
}

class MemorySessionSecretStore implements SessionSecretStore {
  final Map<String, String> values;

  MemorySessionSecretStore([Map<String, String>? values])
      : values = values ?? <String, String>{};

  @override
  Future<String?> read(String key) async => values[key];

  @override
  Future<void> write(String key, String value) async => values[key] = value;

  @override
  Future<void> delete(String key) async => values.remove(key);
}

class ThrowingSessionSecretStore implements SessionSecretStore {
  @override
  Future<String?> read(String key) => throw StateError('storage unavailable');

  @override
  Future<void> write(String key, String value) =>
      throw StateError('storage unavailable');

  @override
  Future<void> delete(String key) => throw StateError('storage unavailable');
}

class BlockingClearSessionSecretStore extends MemorySessionSecretStore {
  final deleting = Completer<void>();
  final releaseDelete = Completer<void>();
  bool _blocked = false;

  BlockingClearSessionSecretStore()
      : super({
          'session_access_token': 'old_access',
          'session_refresh_token': 'old_refresh',
        });

  @override
  Future<void> delete(String key) async {
    if (!_blocked && key == 'session_access_token') {
      _blocked = true;
      deleting.complete();
      await releaseDelete.future;
    }
    await super.delete(key);
  }
}
