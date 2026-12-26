import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:qiuqiu/screens/login_screen.dart';
import 'package:qiuqiu/services/session_service.dart';
import 'package:qiuqiu/theme/app_theme.dart';
import 'package:qiuqiu/widgets/mobile_theme_canvas.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'session_service_test.dart' show MemorySessionSecretStore;

void main() {
  for (final size in [
    const Size(390, 844),
    const Size(1440, 900),
    const Size(320, 568),
  ]) {
    testWidgets('login uses the existing mobile theme at ${size.width} pixels',
        (tester) async {
      SharedPreferences.setMockInitialValues({});
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final sessions = SessionService(
        client: MockClient((_) async => http.Response(jsonEncode({}), 500)),
        secretStorage: MemorySessionSecretStore(),
      );
      await tester.pumpWidget(MaterialApp(
        theme: AppTheme.dark,
        home: LoginScreen(
          sessions: sessions,
          baseUrl: 'http://localhost',
          deviceId: 'mobile-login-test',
        ),
      ));
      await tester.pump();
      expect(find.byType(MobileThemeCanvas), findsOneWidget);
      final image = find.byWidgetPredicate((widget) =>
          widget is Image &&
          widget.image is AssetImage &&
          (widget.image as AssetImage).assetName ==
              'assets/images/stadium-sunset.png');
      expect(image, findsOneWidget);
      expect(tester.getSize(image).width, size.width > 520 ? 520 : size.width);
      expect(find.byType(TextField), findsNWidgets(2));
      await tester.ensureVisible(find.widgetWithText(FilledButton, '登录'));
      await tester.pump();
      expect(tester.takeException(), isNull);
      if (size.width == 320) {
        await tester.ensureVisible(find.byType(TextField).last);
        await tester.showKeyboard(find.byType(TextField).last);
        tester.view.viewInsets = const FakeViewPadding(bottom: 300);
        await tester.pumpAndSettle();
        await tester.ensureVisible(find.widgetWithText(FilledButton, '登录'));
        await tester.pumpAndSettle();
        expect(
          tester.getRect(find.widgetWithText(FilledButton, '登录')).bottom,
          lessThanOrEqualTo(size.height - 300),
        );
        expect(tester.takeException(), isNull);
      }
    });
  }
}
