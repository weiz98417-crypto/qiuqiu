import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/screens/login_screen.dart';
import 'package:qiuqiu/services/session_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'session_service_test.dart' show MemorySessionSecretStore;

Map<String, String> _headers(http.Request request) => {
  if (request.headers['authorization'] != null)
    'authorization': request.headers['authorization']!,
};

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test(
    'login posts the bearer session and persists returned credentials',
    () async {
      SharedPreferences.setMockInitialValues({});
      final requests = <http.Request>[];
      final client = MockClient((request) async {
        requests.add(request);
        if (request.url.path == '/api/sessions/anonymous') {
          return http.Response(
            jsonEncode({
              'userId': 'usr_anon',
              'sessionId': 'ses_anon',
              'accessToken': 'anon_access',
              'refreshToken': 'anon_refresh',
              'expiresAt': DateTime.now()
                  .toUtc()
                  .add(const Duration(minutes: 15))
                  .toIso8601String(),
            }),
            201,
          );
        }
        expect(request.url.path, '/api/sessions/login');
        expect(_headers(request)['authorization'], 'Bearer anon_access');
        expect(jsonDecode(request.body), {
          'identifier': 'Fan@Example.com',
          'password': 'password123',
        });
        return http.Response(
          jsonEncode({
            'userId': 'usr_anon',
            'sessionId': 'ses_after_login',
            'accessToken': 'login_access',
            'refreshToken': 'login_refresh',
            'expiresAt': DateTime.now()
                .toUtc()
                .add(const Duration(minutes: 15))
                .toIso8601String(),
          }),
          200,
        );
      });
      final service = SessionService(
        client: client,
        secretStorage: MemorySessionSecretStore(),
      );

      final credentials = await service.login(
        baseUrl: 'http://127.0.0.1:8080',
        deviceId: 'device_123',
        identifier: 'Fan@Example.com',
        password: 'password123',
      );

      expect(credentials.userId, 'usr_anon');
      expect(credentials.refreshToken, 'login_refresh');
      expect(await service.savedIdentifier(), 'fan@example.com');
    },
  );

  test(
    'login surfaces 401 as a SessionException and keeps the old state',
    () async {
      SharedPreferences.setMockInitialValues({});
      final client = MockClient((request) async {
        if (request.url.path == '/api/sessions/anonymous') {
          return http.Response(
            jsonEncode({
              'userId': 'usr_anon',
              'sessionId': 'ses_anon',
              'accessToken': 'anon_access',
              'refreshToken': 'anon_refresh',
              'expiresAt': DateTime.now()
                  .toUtc()
                  .add(const Duration(minutes: 15))
                  .toIso8601String(),
            }),
            201,
          );
        }
        return http.Response('invalid identifier or password', 401);
      });
      final service = SessionService(
        client: client,
        secretStorage: MemorySessionSecretStore(),
      );

      await expectLater(
        service.login(
          baseUrl: 'http://127.0.0.1:8080',
          deviceId: 'device_123',
          identifier: 'fan@example.com',
          password: 'wrong-password',
        ),
        throwsA(
          isA<SessionException>().having(
            (error) => error.statusCode,
            'statusCode',
            401,
          ),
        ),
      );
      expect(await service.savedIdentifier(), isNull);
    },
  );

  testWidgets('login screen gates the submit button and renders the form', (
    tester,
  ) async {
    SharedPreferences.setMockInitialValues({});
    final client = MockClient((request) async {
      return http.Response(
        jsonEncode({
          'userId': 'usr_anon',
          'sessionId': 'ses_after',
          'accessToken': 'access',
          'refreshToken': 'refresh',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        200,
      );
    });
    final service = SessionService(
      client: client,
      secretStorage: MemorySessionSecretStore(),
    );

    // 桌面仍使用手机画布；保留足够高度，让本用例聚焦表单凭证行为。
    tester.view.physicalSize = const Size(1200, 1600);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    await tester.pumpWidget(
      MaterialApp(
        home: LoginScreen(
          sessions: service,
          baseUrl: 'http://127.0.0.1:8080',
          deviceId: 'device_123',
        ),
      ),
    );

    // 未填表单、未勾协议：按钮禁用。
    final buttonFinder = find.widgetWithText(FilledButton, '登录');
    expect(tester.widget<FilledButton>(buttonFinder).onPressed, isNull);

    await tester.enterText(
      find.widgetWithText(TextField, '账号'),
      'fan@example.com',
    );
    await tester.enterText(
      find.widgetWithText(TextField, '密码（至少 7 位）'),
      'password123',
    );
    await tester.tap(find.byType(CheckboxListTile));
    await tester.pump();
    expect(tester.widget<FilledButton>(buttonFinder).onPressed, isNotNull);

    // identifier 放宽为任意文本（ADR-0020 修订）：纯用户名同样放行，
    // 形态校验交给后端。
    await tester.enterText(find.widgetWithText(TextField, '账号'), 'test');
    await tester.pump();
    expect(tester.widget<FilledButton>(buttonFinder).onPressed, isNotNull);
  });

  test('registration uses an explicit endpoint', () async {
    SharedPreferences.setMockInitialValues({});
    final paths = <String>[];
    final client = MockClient((request) async {
      paths.add(request.url.path);
      if (request.url.path != '/api/sessions/anonymous') {
        expect(request.url.path, '/api/sessions/register');
        expect(_headers(request)['authorization'], 'Bearer anon_access');
      }
      return http.Response(
        jsonEncode({
          'userId': 'usr_anon',
          'sessionId': 'ses_anon',
          'accessToken': 'anon_access',
          'refreshToken': 'anon_refresh',
          'expiresAt': DateTime.now()
              .toUtc()
              .add(const Duration(minutes: 15))
              .toIso8601String(),
        }),
        201,
      );
    });
    final service = SessionService(
      client: client,
      secretStorage: MemorySessionSecretStore(),
    );
    final credentials = await service.register(
      baseUrl: 'http://127.0.0.1:8080',
      deviceId: 'device_123',
      identifier: 'fan@example.com',
      password: 'password123',
    );
    expect(credentials.userId, 'usr_anon');
    expect(paths, ['/api/sessions/anonymous', '/api/sessions/register']);
  });

  test('logout revokes and clears the stored credentials', () async {
    SharedPreferences.setMockInitialValues({
      'session_login_identifier': 'fan@example.com',
      'session_user_id': 'usr_me',
      'session_id': 'ses_me',
    });
    final seen = <String>[];
    final client = MockClient((request) async {
      seen.add(request.url.path);
      if (request.url.path == '/api/sessions/revoke') {
        expect(jsonDecode(request.body), {'refreshToken': 'login_refresh'});
        return http.Response('{"ok":true}', 200);
      }
      return http.Response('{}', 404);
    });
    final secretStorage = MemorySessionSecretStore();
    await secretStorage.write('session_access_token', 'access');
    await secretStorage.write('session_refresh_token', 'login_refresh');
    final service = SessionService(
      client: client,
      secretStorage: secretStorage,
    );

    await service.logout(baseUrl: 'http://127.0.0.1:8080');

    expect(seen, contains('/api/sessions/revoke'));
    expect(await secretStorage.read('session_access_token'), isNull);
    expect(await service.savedIdentifier(), isNull);
  });
}
