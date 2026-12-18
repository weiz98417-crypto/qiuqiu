import 'package:flutter/material.dart';

import '../services/memory_service.dart';
import '../theme/app_theme.dart';

class MemoriesScreen extends StatefulWidget {
  final MemoryService memoryService;
  final String baseUrl;
  final String? accessToken;
  final Future<String?> Function()? accessTokenProvider;

  const MemoriesScreen({
    super.key,
    required this.memoryService,
    required this.baseUrl,
    this.accessToken,
    this.accessTokenProvider,
  });

  @override
  State<MemoriesScreen> createState() => _MemoriesScreenState();
}

class _MemoriesScreenState extends State<MemoriesScreen> {
  static const List<(String, String)> _groups = [
    ('favorite', '你的偏好'),
    ('thread', '聊到一半的事'),
    ('moment', '一起记住的瞬间'),
    ('match', '一起看过的比赛'),
    ('rules', '相处约定'),
  ];

  List<MemoryItem> _items = const [];
  bool _loading = true;
  bool _busy = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<String> _resolveToken() async {
    if (widget.accessTokenProvider != null) {
      final provided = await widget.accessTokenProvider!();
      if (provided != null && provided.trim().isNotEmpty) {
        return provided.trim();
      }
    }
    final token = widget.accessToken?.trim() ?? '';
    if (token.isEmpty) {
      throw const MemoryServiceException('unauthorized', statusCode: 401);
    }
    return token;
  }

  Future<void> _load({bool showSpinner = true}) async {
    if (showSpinner && mounted) {
      setState(() {
        _loading = true;
        _error = null;
      });
    }
    try {
      final token = await _resolveToken();
      final result = await widget.memoryService.fetchMemories(
        baseUrl: widget.baseUrl,
        accessToken: token,
      );
      if (!mounted) return;
      setState(() {
        _items = result.memories;
        _loading = false;
        _error = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = error.toString();
      });
    }
  }

  Future<void> _deleteItem(MemoryItem item) async {
    if (_busy) return;
    setState(() => _busy = true);
    try {
      final token = await _resolveToken();
      final deleted = await widget.memoryService.deleteMemory(
        baseUrl: widget.baseUrl,
        accessToken: token,
        memoryId: item.id,
      );
      if (!mounted) return;
      await _load(showSpinner: false);
      if (!mounted) return;
      _showMessage(deleted ? '已经忘掉这条记忆' : '这条记忆已经不在了');
    } catch (_) {
      if (!mounted) return;
      _showMessage('删除失败，请稍后再试');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _clearAll() async {
    if (_busy) return;
    setState(() => _busy = true);
    try {
      final token = await _resolveToken();
      await widget.memoryService.clearMemories(
        baseUrl: widget.baseUrl,
        accessToken: token,
      );
      if (!mounted) return;
      await _load(showSpinner: false);
      if (!mounted) return;
      _showMessage('已经清空记忆');
    } catch (_) {
      if (!mounted) return;
      _showMessage('清空失败，请稍后再试');
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _showMessage(String message) {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text(message)),
    );
  }

  Future<void> _confirmDelete(MemoryItem item) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('删除这条记忆？'),
        content: Text('「${item.summary}」\n删除后无法恢复。'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, false),
            child: const Text('取消'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, true),
            child: const Text('删除'),
          ),
        ],
      ),
    );
    if (confirmed == true) {
      await _deleteItem(item);
    }
  }

  Future<void> _confirmClearAll() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: const Text('清空全部记忆？'),
        content: const Text('清空后无法恢复，球球会忘掉所有偏好、未完话题、共同瞬间、比赛回忆和相处约定。'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, false),
            child: const Text('取消'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, true),
            child: const Text('清空'),
          ),
        ],
      ),
    );
    if (confirmed == true) {
      await _clearAll();
    }
  }

  String _groupKey(String kind) {
    switch (kind) {
      case 'taste_evidence':
        return 'favorite';
      case 'open_thread':
        return 'thread';
      case 'shared_moment':
        return 'moment';
      case 'match_episode':
        return 'match';
      case 'boundary':
      case 'procedure':
        return 'rules';
      default:
        return 'other';
    }
  }

  String _formatTime(DateTime time) {
    final local = time.toLocal();
    String two(int value) => value.toString().padLeft(2, '0');
    return '${local.year}-${two(local.month)}-${two(local.day)}';
  }

  Widget _buildBody(BuildContext context) {
    if (_loading && _items.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_error != null && _items.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(AppSpacing.lg),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                '记忆暂时没读出来',
                style: Theme.of(context).textTheme.titleMedium,
              ),
              const SizedBox(height: AppSpacing.sm),
              Text(
                '检查一下连接，再试一次。',
                style: Theme.of(
                  context,
                ).textTheme.bodyMedium?.copyWith(color: AppColors.muted),
              ),
              const SizedBox(height: AppSpacing.md),
              FilledButton(
                onPressed: () => _load(),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }
    if (_items.isEmpty) {
      return RefreshIndicator(
        onRefresh: () => _load(showSpinner: false),
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.all(AppSpacing.lg),
          children: [
            const SizedBox(height: 80),
            const Icon(
              Icons.favorite_border,
              size: 44,
              color: AppColors.muted,
            ),
            const SizedBox(height: AppSpacing.md),
            Text(
              '球球还没记住什么，一起看场球吧',
              textAlign: TextAlign.center,
              style: Theme.of(context).textTheme.titleMedium,
            ),
          ],
        ),
      );
    }
    final grouped = <String, List<MemoryItem>>{};
    for (final item in _items) {
      grouped.putIfAbsent(_groupKey(item.kind), () => []).add(item);
    }
    final children = <Widget>[];
    if (_error != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.only(bottom: AppSpacing.sm),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  '刷新失败，当前显示的是上次读取的内容。',
                  style: Theme.of(
                    context,
                  ).textTheme.bodySmall?.copyWith(color: AppColors.muted),
                ),
              ),
              TextButton(
                onPressed: () => _load(),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }
    for (final (key, label) in _groups) {
      final items = grouped[key];
      if (items == null || items.isEmpty) continue;
      children.add(
        Padding(
          padding: const EdgeInsets.only(
            top: AppSpacing.md,
            bottom: AppSpacing.xs,
          ),
          child: Text(
            label,
            style: Theme.of(context).textTheme.titleMedium,
          ),
        ),
      );
      for (final item in items) {
        children.add(
          Card(
            margin: const EdgeInsets.only(bottom: AppSpacing.sm),
            child: ListTile(
              title: Text(item.summary),
              subtitle: Text(_formatTime(item.createdAt)),
              trailing: IconButton(
                tooltip: '删除',
                onPressed: _busy ? null : () => _confirmDelete(item),
                icon: const Icon(Icons.delete_outline),
              ),
            ),
          ),
        );
      }
    }
    if (grouped['other'] != null) {
      for (final item in grouped['other']!) {
        children.add(
          Card(
            margin: const EdgeInsets.only(bottom: AppSpacing.sm),
            child: ListTile(
              title: Text(item.summary),
              subtitle: Text(_formatTime(item.createdAt)),
              trailing: IconButton(
                tooltip: '删除',
                onPressed: _busy ? null : () => _confirmDelete(item),
                icon: const Icon(Icons.delete_outline),
              ),
            ),
          ),
        );
      }
    }
    return RefreshIndicator(
      onRefresh: () => _load(showSpinner: false),
      child: ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: const EdgeInsets.fromLTRB(
          AppSpacing.md,
          AppSpacing.xs,
          AppSpacing.md,
          AppSpacing.lg,
        ),
        children: children,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      appBar: AppBar(
        title: const Text('球球记住的事'),
        actions: [
          if (_items.isNotEmpty)
            TextButton(
              onPressed: _busy ? null : _confirmClearAll,
              child: const Text('清空全部'),
            ),
        ],
      ),
      body: SafeArea(
        top: false,
        child: Align(
          alignment: Alignment.topCenter,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 520),
            child: _buildBody(context),
          ),
        ),
      ),
    );
  }
}
