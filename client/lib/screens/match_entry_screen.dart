import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';

import '../services/browser_history.dart';
import '../services/match_catalog_service.dart';
import '../services/preferences_service.dart';
import '../services/session_service.dart';
import 'login_screen.dart';
import 'match_catalog_screen.dart';
import 'match_screen.dart';

class MatchEntryScreen extends StatefulWidget {
  static const _configuredSocketUrl = String.fromEnvironment('QIUQIU_WS_URL');
  final MatchCatalogService? catalogService;
  final SessionService? sessions;
  final PreferencesService? preferences;
  final Uri? initialUri;

  const MatchEntryScreen({
    super.key,
    this.catalogService,
    this.sessions,
    this.preferences,
    this.initialUri,
  });

  @override
  State<MatchEntryScreen> createState() => _MatchEntryScreenState();
}

class _MatchEntryScreenState extends State<MatchEntryScreen> {
  String? _deepLinkedMatchId;
  late final SessionService _sessions;
  late final PreferencesService _preferences;
  late final Uri _entryUri;
  bool _openingLogin = false;

  @override
  void initState() {
    super.initState();
    _sessions = widget.sessions ?? SessionService();
    _preferences = widget.preferences ?? PreferencesService();
    _entryUri = widget.initialUri ?? Uri.base;
    if (kIsWeb || widget.initialUri != null) {
      final matchId = _entryUri.queryParameters['matchId']?.trim();
      if (matchId != null && matchId.isNotEmpty) {
        _deepLinkedMatchId = matchId;
      }
      if (_entryUri.queryParameters['login'] == '1') {
        // 登录是可直达的可选入口；普通首访仍直接浏览比赛。
        WidgetsBinding.instance.addPostFrameCallback((_) => _openLogin());
      }
    }
  }

  @override
  void dispose() {
    if (widget.sessions == null) _sessions.close();
    super.dispose();
  }

  Future<void> _openLogin() async {
    if (!mounted || _openingLogin) return;
    _openingLogin = true;
    try {
      // 与 MatchScreen 复用同一设备凭据读取流程，不另建匿名身份。
      final deviceId = await _preferences.loadOrCreateAnonymousUserId();
      if (!mounted) return;
      await Navigator.of(context).push<SessionCredentials>(
        MaterialPageRoute(
          builder: (_) => LoginScreen(
            sessions: _sessions,
            baseUrl: _apiBaseUrl,
            deviceId: deviceId,
          ),
        ),
      );
      if (!mounted) return;
      final uri = kIsWeb ? Uri.base : _entryUri;
      final queryParameters = Map<String, String>.from(uri.queryParameters)
        ..remove('login');
      replaceBrowserUrl(uri.replace(queryParameters: queryParameters));
    } finally {
      _openingLogin = false;
    }
  }

  String get _apiBaseUrl {
    if (MatchEntryScreen._configuredSocketUrl.isNotEmpty) {
      return normalizeAPIBaseURL(MatchEntryScreen._configuredSocketUrl);
    }
    if ((kIsWeb || widget.initialUri != null) && _entryUri.host.isNotEmpty) {
      return Uri(
        scheme: _entryUri.scheme,
        host: _entryUri.host,
        port: _entryUri.hasPort ? _entryUri.port : null,
      ).toString();
    }
    return 'http://10.0.2.2:8080';
  }

  @override
  Widget build(BuildContext context) {
    final deepLinkedMatchId = _deepLinkedMatchId;
    if (deepLinkedMatchId != null) {
      return MatchScreen(
        matchId: deepLinkedMatchId,
        autoEnter: true,
        onExit: _leaveDeepLink,
      );
    }
    return MatchCatalogScreen(
      apiBaseUrl: _apiBaseUrl,
      service: widget.catalogService,
      onLogin: _openLogin,
      onSelected: (match) {
        Navigator.of(context).push(
          MaterialPageRoute<void>(
            builder: (_) => MatchScreen(
              matchId: match.matchId,
              onExit: () => Navigator.of(context).pop(),
              // 每次目录点选都只打开比赛数据视图；进入陪看必须是用户的
              // 显式动作（原 shouldAutoEnterMatch 恒 false 死标志已内联）。
              autoEnter: false,
              initialMatch: MatchViewData(
                homeTeam: match.homeTeam,
                awayTeam: match.awayTeam,
                competition: match.competition,
                period: match.status == 'finished'
                    ? 'finished'
                    : match.status == 'live'
                        ? 'first_half'
                        : 'pre_match',
                homeScore: match.homeScore,
                awayScore: match.awayScore,
                hasMatchInfo: true,
              ),
            ),
          ),
        );
      },
    );
  }

  void _leaveDeepLink() {
    if (!mounted) return;
    final queryParameters = Map<String, String>.from(Uri.base.queryParameters)
      ..remove('matchId');
    replaceBrowserUrl(
      Uri.base.replace(queryParameters: queryParameters),
    );
    setState(() => _deepLinkedMatchId = null);
  }
}
