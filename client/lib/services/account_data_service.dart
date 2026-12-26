import 'dart:convert';
import 'package:http/http.dart' as http;
import 'session_service.dart';

class AccountData {
  final int portraits;
  final int moments;
  final int threads;
  final String? preview;
  final DateTime loadedAt;

  const AccountData(
      {required this.portraits,
      required this.moments,
      required this.threads,
      required this.preview,
      required this.loadedAt});

  bool get isEmpty => portraits + moments + threads == 0;
}

/// Loads the same account-scoped projections used by the memory pages.
/// A remembered login name alone never establishes that data is available.
class AccountDataService {
  AccountDataService({http.Client? client}) : _client = client ?? http.Client();
  final http.Client _client;

  Future<AccountData> fetch(
      {required String baseUrl, required String accessToken}) async {
    final base = normalizeAPIBaseURL(baseUrl);
    final bodies = await Future.wait([
      for (final path in ['portrait', 'moments', 'threads'])
        _read('$base/api/me/$path', accessToken),
    ]);
    final portraits = _entries(bodies[0]['entries']);
    final moments = _entries(bodies[1]['moments']);
    final threads = _entries(bodies[2]['threads']);
    final content = [...portraits, ...moments, ...threads]
        .map((entry) => entry['content']?.toString().trim() ?? '')
        .where((text) => text.isNotEmpty);
    return AccountData(
        portraits: portraits.length,
        moments: moments.length,
        threads: threads.length,
        preview: content.isEmpty ? null : content.first,
        loadedAt: DateTime.now());
  }

  Future<Map<String, dynamic>> _read(String url, String token) async {
    final response = await _client.get(Uri.parse(url), headers: {
      'Authorization': 'Bearer $token',
    }).timeout(const Duration(seconds: 10));
    if (response.statusCode != 200) throw Exception('账号数据加载失败');
    return jsonDecode(utf8.decode(response.bodyBytes)) as Map<String, dynamic>;
  }

  List<Map<String, dynamic>> _entries(dynamic value) {
    if (value is! List) throw const FormatException('账号数据格式不完整');
    return value.whereType<Map<String, dynamic>>().toList();
  }

  void close() => _client.close();
}
