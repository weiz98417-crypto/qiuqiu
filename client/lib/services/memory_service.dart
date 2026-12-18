import 'dart:convert';

import 'package:http/http.dart' as http;

import 'session_service.dart';

class MemoryItem {
  final String id;
  final String kind;
  final String kindLabel;
  final String summary;
  final DateTime createdAt;
  final DateTime? lastUsedAt;
  final String source;

  const MemoryItem({
    required this.id,
    required this.kind,
    required this.kindLabel,
    required this.summary,
    required this.createdAt,
    this.lastUsedAt,
    required this.source,
  });

  factory MemoryItem.fromJson(Map<String, dynamic> json) {
    return MemoryItem(
      id: json['id']?.toString() ?? '',
      kind: json['kind']?.toString() ?? '',
      kindLabel: json['kindLabel']?.toString() ?? '',
      summary: json['summary']?.toString() ?? '',
      createdAt:
          DateTime.tryParse(json['createdAt']?.toString() ?? '')?.toUtc() ??
              DateTime.fromMillisecondsSinceEpoch(0, isUtc: true),
      lastUsedAt:
          DateTime.tryParse(json['lastUsedAt']?.toString() ?? '')?.toUtc(),
      source: json['source']?.toString() ?? '',
    );
  }
}

class MemoryListResult {
  final List<MemoryItem> memories;
  final int total;
  final DateTime updatedAt;

  const MemoryListResult({
    required this.memories,
    required this.total,
    required this.updatedAt,
  });

  factory MemoryListResult.fromJson(Map<String, dynamic> json) {
    final rawItems = json['memories'];
    final memories = <MemoryItem>[];
    if (rawItems is List) {
      for (final entry in rawItems) {
        if (entry is Map<String, dynamic>) {
          memories.add(MemoryItem.fromJson(entry));
        } else if (entry is Map) {
          memories.add(MemoryItem.fromJson(Map<String, dynamic>.from(entry)));
        }
      }
    }
    return MemoryListResult(
      memories: memories,
      total: (json['total'] as num?)?.toInt() ?? memories.length,
      updatedAt:
          DateTime.tryParse(json['updatedAt']?.toString() ?? '')?.toUtc() ??
              DateTime.now().toUtc(),
    );
  }
}

class MemoryServiceException implements Exception {
  final String message;
  final int? statusCode;

  const MemoryServiceException(this.message, {this.statusCode});

  @override
  String toString() => message;
}

/// Authenticated client for /api/me/memories (list, single delete, clear all).
class MemoryService {
  final http.Client _client;
  final Duration timeout;

  MemoryService({
    http.Client? client,
    this.timeout = const Duration(seconds: 10),
  }) : _client = client ?? http.Client();

  Map<String, String> _headers(String accessToken, {bool json = false}) {
    return {
      if (accessToken.trim().isNotEmpty)
        'Authorization': 'Bearer ${accessToken.trim()}',
      if (json) 'Content-Type': 'application/json',
    };
  }

  Uri _uri(String baseUrl, String path) {
    return Uri.parse('${normalizeAPIBaseURL(baseUrl)}$path');
  }

  Future<MemoryListResult> fetchMemories({
    required String baseUrl,
    required String accessToken,
  }) async {
    final response = await _client
        .get(_uri(baseUrl, '/api/me/memories'),
            headers: _headers(accessToken))
        .timeout(timeout);
    if (response.statusCode != 200) {
      throw MemoryServiceException(
        'memory list failed: ${response.statusCode}',
        statusCode: response.statusCode,
      );
    }
    final decoded = jsonDecode(response.body);
    if (decoded is! Map) {
      throw const MemoryServiceException('invalid memory list response');
    }
    return MemoryListResult.fromJson(Map<String, dynamic>.from(decoded));
  }

  /// Deletes one memory. Returns false when the server reports 404 (already
  /// deleted or unknown), and true on confirmed deletion.
  Future<bool> deleteMemory({
    required String baseUrl,
    required String accessToken,
    required String memoryId,
  }) async {
    final encoded = Uri.encodeComponent(memoryId.trim());
    final response = await _client
        .delete(_uri(baseUrl, '/api/me/memories/$encoded'),
            headers: _headers(accessToken))
        .timeout(timeout);
    if (response.statusCode == 404) return false;
    if (response.statusCode != 200) {
      throw MemoryServiceException(
        'memory delete failed: ${response.statusCode}',
        statusCode: response.statusCode,
      );
    }
    final decoded = jsonDecode(response.body);
    if (decoded is! Map) {
      throw const MemoryServiceException('invalid memory delete response');
    }
    return decoded['deleted'] == true;
  }

  Future<int> clearMemories({
    required String baseUrl,
    required String accessToken,
  }) async {
    final response = await _client
        .delete(
          _uri(baseUrl, '/api/me/memories'),
          headers: _headers(accessToken, json: true),
          body: jsonEncode({'confirm': true}),
        )
        .timeout(timeout);
    if (response.statusCode != 200) {
      throw MemoryServiceException(
        'memory clear failed: ${response.statusCode}',
        statusCode: response.statusCode,
      );
    }
    final decoded = jsonDecode(response.body);
    if (decoded is! Map) {
      throw const MemoryServiceException('invalid memory clear response');
    }
    return (decoded['deletedCount'] as num?)?.toInt() ?? 0;
  }

  void close() {
    _client.close();
  }
}
