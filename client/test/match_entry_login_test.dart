import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/screens/login_screen.dart';
import 'package:qiuqiu/screens/match_entry_screen.dart';
import 'package:qiuqiu/services/match_catalog_service.dart';
import 'package:qiuqiu/services/preferences_service.dart';
import 'package:qiuqiu/services/session_service.dart';
import 'package:qiuqiu/theme/app_theme.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'session_service_test.dart' show MemorySessionSecretStore;

void main() {
  setUp(() {
    SharedPreferences.setMockInitialValues({
      'anonymous_user_id': 'device_existing',
    });
  });

  Future<void> openEntry(
    WidgetTester tester, {
    Uri? initialUri,
    SessionService? sessions,
  }) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final catalog = MatchCatalogService(
      client: MockClient((_) async => http.Response('{"matches":[]}', 200)),
    );
    addTearDown(catalog.close);
    await tester.pumpWidget(MaterialApp(
      theme: AppTheme.dark,
      home: MatchEntryScreen(
        catalogService: catalog,
        initialUri: initialUri,
        sessions: sessions,
        preferences: PreferencesService(
          secretStorage: MemorySessionSecretStore(),
        ),
      ),
    ));
    await tester.pumpAndSettle();
  }

  testWidgets('an empty catalog still exposes the real login page',
      (tester) async {
    await openEntry(tester);

    expect(find.text('还没有可看的比赛'), findsOneWidget);
    expect(find.byType(LoginScreen), findsNothing);
    await tester.tap(find.widgetWithText(TextButton, '登录'));
    await tester.pumpAndSettle();

    expect(find.byType(LoginScreen), findsOneWidget);
    expect(find.text('登录球球'), findsOneWidget);
    expect(tester.widget<LoginScreen>(find.byType(LoginScreen)).deviceId,
        'device_existing');

    await tester.tap(find.byTooltip('返回比赛'));
    await tester.pumpAndSettle();
    expect(find.byType(LoginScreen), findsNothing);
    expect(find.text('还没有可看的比赛'), findsOneWidget);
  });

  testWidgets(
      'login query opens the real form and successful login returns to catalog',
      (tester) async {
    final requestedPaths = <String>[];
    final sessions = SessionService(
      secretStorage: MemorySessionSecretStore(),
      client: MockClient((request) async {
        requestedPaths.add(request.url.path);
        if (request.url.path == '/api/sessions/anonymous') {
          expect(jsonDecode(request.body), {'deviceId': 'device_existing'});
        } else {
          expect(request.url.path, '/api/sessions/login');
          expect(jsonDecode(request.body), {
            'identifier': 'test',
            'password': '5055365',
          });
        }
        return http.Response(
            jsonEncode({
              'userId': 'usr_existing',
              'sessionId': 'ses_existing',
              'accessToken': 'access',
              'refreshToken': 'refresh',
              'expiresAt': DateTime.now()
                  .toUtc()
                  .add(const Duration(minutes: 15))
                  .toIso8601String(),
            }),
            200);
      }),
    );
    addTearDown(sessions.close);
    await openEntry(
      tester,
      initialUri: Uri.parse('http://example.test/?login=1'),
      sessions: sessions,
    );

    expect(find.byType(LoginScreen), findsOneWidget);
    await tester.enterText(find.widgetWithText(TextField, '账号'), 'test');
    await tester.enterText(
        find.widgetWithText(TextField, '密码（至少 7 位）'), '5055365');
    await tester.tap(find.byType(CheckboxListTile));
    await tester.pump();
    await tester.tap(find.widgetWithText(FilledButton, '登录'));
    await tester.pumpAndSettle();

    expect(requestedPaths, ['/api/sessions/anonymous', '/api/sessions/login']);
    expect(await sessions.savedIdentifier(), 'test');
    expect(find.byType(LoginScreen), findsNothing);
    expect(find.text('还没有可看的比赛'), findsOneWidget);
  });
}
