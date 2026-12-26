import 'package:flutter/foundation.dart';

@immutable
class MatchViewData {
  final String homeTeam;
  final String awayTeam;
  final int homeScore;
  final int awayScore;
  final int homeShootoutScore;
  final int awayShootoutScore;
  final String competition;
  final String period;
  final String clock;
  final List<String> recentEventLabels;
  final List<String> _recentEventIds;
  final Set<String> _observedGoalFactIds;
  final int _clockVersion;

  /// 最近已提示进球的稳定事实 ID。撤销和补充保留此边沿，避免回退到
  /// 更早进球或再次确认同一事实时重放爆屏（ADR-0007）。
  final String latestGoalEventId;
  final bool hasMatchInfo;

  const MatchViewData({
    this.homeTeam = '主队',
    this.awayTeam = '客队',
    this.homeScore = 0,
    this.awayScore = 0,
    this.homeShootoutScore = 0,
    this.awayShootoutScore = 0,
    this.competition = '',
    this.period = '',
    this.clock = '',
    this.recentEventLabels = const [],
    List<String> recentEventIds = const [],
    Set<String> observedGoalFactIds = const {},
    int clockVersion = 0,
    this.latestGoalEventId = '',
    this.hasMatchInfo = false,
  })  : _recentEventIds = recentEventIds,
        _observedGoalFactIds = observedGoalFactIds,
        _clockVersion = clockVersion;

  String get liveLabel => switch (period.trim().toLowerCase()) {
        '' || 'pre_match' => '等待开赛',
        'finished' || 'full_time' || 'fulltime' => '已结束',
        _ => '直播中',
      };

  /// Fulltime classification (ADR-0007 phases.match_end): the game no longer
  /// runs; the session controller plays the one-shot farewell on this edge.
  bool get matchEnded => switch (period.trim().toLowerCase()) {
        'finished' || 'full_time' || 'fulltime' => true,
        _ => false,
      };

  String get eventLabel => statusCarouselItems.first;

  List<String> get statusCarouselItems {
    if (!hasMatchInfo) return const ['等待比赛信息'];
    final items = <String>[];
    for (final event in recentEventLabels) {
      final normalized = event.trim();
      if (normalized.isNotEmpty && !items.contains(normalized)) {
        items.add(normalized);
      }
    }
    final phaseLabel = _displayPeriod(period);
    final scoreLabel = '$homeTeam $homeScore—$awayScore $awayTeam';
    final penalties =
        period == 'shootout' || homeShootoutScore + awayShootoutScore > 0
            ? ' · 点球 $homeShootoutScore—$awayShootoutScore'
            : '';
    final currentState = '$phaseLabel · $scoreLabel$penalties';
    if (!items.contains(currentState)) items.add(currentState);
    final clockLabel = clock.trim();
    if (clockLabel.isNotEmpty) {
      final timing = [
        clockLabel,
        if (competition.trim().isNotEmpty) competition.trim(),
        liveLabel,
      ].join(' · ');
      if (!items.contains(timing)) items.add(timing);
    }
    return List.unmodifiable(items);
  }

  String get statusCarouselContentRevision {
    final items = statusCarouselItems.toList(growable: false);
    if (clock.trim().isEmpty || items.isEmpty) {
      return items.join('\u001f');
    }
    final stableItems = items.toList();
    stableItems[stableItems.length - 1] = [
      'live-clock',
      competition.trim(),
      liveLabel,
    ].join('\u001e');
    return stableItems.join('\u001f');
  }

  MatchViewData withSnapshot(Map<String, dynamic> snapshot, {DateTime? now}) {
    final score = _map(snapshot['score']);
    final shootout = _map(snapshot['shootoutScore']);
    final matchClock =
        MatchClockViewData.tryParse(_map(snapshot['matchClock']));
    final records = _snapshotRecords(snapshot);
    final eventLabels =
        records.take(4).map(_eventDescription).toList(growable: false);
    final eventIds =
        records.take(4).map(_eventIdentity).toList(growable: false);
    final goalState =
        _nextGoalState(_snapshotGoalCandidates(records, latestGoalEventId));
    return copyWith(
      homeTeam: snapshot['homeTeam'] as String?,
      awayTeam: snapshot['awayTeam'] as String?,
      competition: snapshot['competition'] as String?,
      homeScore: _integer(score?['home']),
      awayScore: _integer(score?['away']),
      homeShootoutScore: _integer(shootout?['home']),
      awayShootoutScore: _integer(shootout?['away']),
      period: matchClock != null && matchClock.version < _clockVersion
          ? null
          : matchClock?.period ?? snapshot['period'] as String?,
      clock: matchClock != null && matchClock.version < _clockVersion
          ? null
          : matchClock?.displayAt((now ?? DateTime.now()).toUtc()) ??
              snapshot['clock'] as String?,
      recentEventLabels: eventLabels,
      recentEventIds: eventIds,
      latestGoalEventId: goalState.$1,
      observedGoalFactIds: goalState.$2,
      clockVersion: matchClock != null && matchClock.version >= _clockVersion
          ? matchClock.version
          : null,
      hasMatchInfo: true,
    );
  }

  MatchViewData withEvent(Map<String, dynamic> event, {DateTime? now}) {
    final publication = _map(event['publication']);
    final snapshot = _map(publication?['snapshot']);
    final score = _map(snapshot?['score']) ?? _map(event['score']);
    final shootout = _map(snapshot?['shootoutScore']);
    final matchClock =
        MatchClockViewData.tryParse(_map(snapshot?['matchClock']));
    if (!_visibleEvent(event)) return this;
    final eventLabel = _eventDescription(event);
    final identity = _eventIdentity(event);
    final retained = [
      for (var i = 0; i < recentEventLabels.length; i++)
        if ((i >= _recentEventIds.length || _recentEventIds[i] != identity) &&
            recentEventLabels[i] != eventLabel)
          i
    ];
    final eventLabels = [
      eventLabel,
      ...retained.map((i) => recentEventLabels[i]),
    ].take(4).toList(growable: false);
    final eventIds = [
      identity,
      ...retained
          .map((i) => i < _recentEventIds.length ? _recentEventIds[i] : '')
    ].take(4).toList(growable: false);
    final goalState = _nextGoalState(_goalCandidates(event));
    return copyWith(
      homeScore: _integer(score?['home']),
      awayScore: _integer(score?['away']),
      homeShootoutScore: _integer(shootout?['home']),
      awayShootoutScore: _integer(shootout?['away']),
      period: matchClock != null && matchClock.version >= _clockVersion
          ? matchClock.period
          : null,
      clock: matchClock != null && matchClock.version >= _clockVersion
          ? matchClock.displayAt((now ?? DateTime.now()).toUtc())
          : null,
      recentEventLabels: eventLabels,
      recentEventIds: eventIds,
      latestGoalEventId: goalState.$1,
      observedGoalFactIds: goalState.$2,
      clockVersion: matchClock != null && matchClock.version >= _clockVersion
          ? matchClock.version
          : null,
      hasMatchInfo: true,
    );
  }

  (String, Set<String>) _nextGoalState(Iterable<(String, bool)> candidates) {
    final values = candidates.toList(growable: false);
    final seen = <String>{
      ..._observedGoalFactIds,
      if (latestGoalEventId.isNotEmpty) latestGoalEventId
    };
    var latest = latestGoalEventId;
    var selected = false;
    for (final (id, announce) in values) {
      if (id.isEmpty) continue;
      if (announce && !selected && !seen.contains(id)) {
        latest = id;
        selected = true;
      }
      seen.add(id);
    }
    return (latest, Set.unmodifiable(seen));
  }

  MatchViewData withLegacyScore(String score) {
    final parts = score.split(RegExp(r'[-—:]'));
    if (parts.length != 2) return this;
    return copyWith(
      homeScore: int.tryParse(parts.first.trim()),
      awayScore: int.tryParse(parts.last.trim()),
    );
  }

  MatchViewData copyWith({
    String? homeTeam,
    String? awayTeam,
    int? homeScore,
    int? awayScore,
    int? homeShootoutScore,
    int? awayShootoutScore,
    String? competition,
    String? period,
    String? clock,
    List<String>? recentEventLabels,
    List<String>? recentEventIds,
    Set<String>? observedGoalFactIds,
    int? clockVersion,
    String? latestGoalEventId,
    bool? hasMatchInfo,
  }) {
    return MatchViewData(
      homeTeam: homeTeam?.trim().isNotEmpty == true ? homeTeam! : this.homeTeam,
      awayTeam: awayTeam?.trim().isNotEmpty == true ? awayTeam! : this.awayTeam,
      homeScore: homeScore ?? this.homeScore,
      awayScore: awayScore ?? this.awayScore,
      homeShootoutScore: homeShootoutScore ?? this.homeShootoutScore,
      awayShootoutScore: awayShootoutScore ?? this.awayShootoutScore,
      competition: competition ?? this.competition,
      period: period?.trim().isNotEmpty == true ? period! : this.period,
      clock: clock?.trim().isNotEmpty == true ? clock! : this.clock,
      recentEventLabels: recentEventLabels ?? this.recentEventLabels,
      recentEventIds: recentEventIds ?? _recentEventIds,
      observedGoalFactIds: observedGoalFactIds ?? _observedGoalFactIds,
      clockVersion: clockVersion ?? _clockVersion,
      latestGoalEventId: latestGoalEventId ?? this.latestGoalEventId,
      hasMatchInfo: hasMatchInfo ?? this.hasMatchInfo,
    );
  }
}

@immutable
class MatchClockViewData {
  final String period;
  final int elapsedSeconds;
  final bool running;
  final DateTime? anchorAt;
  final int version;

  const MatchClockViewData({
    required this.period,
    required this.elapsedSeconds,
    required this.running,
    required this.anchorAt,
    required this.version,
  });

  static MatchClockViewData? tryParse(Map<String, dynamic>? value) {
    if (value == null) return null;
    final anchorRaw = value['anchorAt']?.toString();
    return MatchClockViewData(
      period: value['period']?.toString().trim().isNotEmpty == true
          ? value['period'].toString()
          : 'pre_match',
      elapsedSeconds: _integer(value['elapsedSeconds']) ?? 0,
      running: value['running'] == true,
      anchorAt:
          anchorRaw == null ? null : DateTime.tryParse(anchorRaw)?.toUtc(),
      version: _integer(value['version']) ?? 0,
    );
  }

  int elapsedAt(DateTime now) {
    var elapsed = elapsedSeconds;
    if (running && anchorAt != null) {
      final delta = now.toUtc().difference(anchorAt!).inSeconds;
      if (delta > 0) elapsed += delta;
    }
    return elapsed < 0 ? 0 : elapsed;
  }

  String displayAt(DateTime now) {
    final elapsed = elapsedAt(now);
    final end = switch (period) {
      'first_half' => 45,
      'second_half' => 90,
      'extra_time_first_half' => 105,
      'extra_time_second_half' => 120,
      _ => 0,
    };
    final extra = end > 0 && elapsed >= end * 60;
    final minutes = ((extra ? elapsed - end * 60 : elapsed) ~/ 60)
        .toString()
        .padLeft(2, '0');
    final seconds = (elapsed % 60).toString().padLeft(2, '0');
    return '${extra ? '$end+' : ''}$minutes:$seconds';
  }
}

Map<String, dynamic>? _map(dynamic value) {
  if (value is Map<String, dynamic>) return value;
  if (value is Map) return value.cast<String, dynamic>();
  return null;
}

int? _integer(dynamic value) {
  if (value is int) return value;
  if (value is num) return value.toInt();
  return int.tryParse(value?.toString() ?? '');
}

String _displayPeriod(String value) {
  return switch (value.trim().toLowerCase()) {
    '' || 'pre_match' => '赛前',
    'first_half' => '上半场',
    'half_time' || 'halftime' => '中场休息',
    'second_half' => '下半场',
    'extra_time' => '加时赛',
    'pre_extra_time' => '加时前休息',
    'extra_time_first_half' => '加时上半场',
    'extra_time_halftime' => '加时中场',
    'extra_time_second_half' => '加时下半场',
    'pre_shootout' => '点球准备',
    'penalties' || 'shootout' => '点球大战',
    'finished' || 'full_time' || 'fulltime' => '全场结束',
    _ => value.trim(),
  };
}

String _eventDescription(Map<String, dynamic> event) {
  final composition = _map(_map(event['publication'])?['composition']);
  final eventClock = event['clock']?.toString().trim();
  final timing = composition?['clockUnknown'] == true
      ? '时间待核实'
      : eventClock?.isNotEmpty == true
          ? eventClock!
          : '刚刚';
  final description = composition == null
      ? event['description'] as String?
      : _compositionDescription(composition);
  if (description != null && description.trim().isNotEmpty) {
    return '$timing · ${description.trim()}';
  }
  final player = event['playerName'] as String?;
  final eventType = event['eventType'] as String? ?? '';
  final label = switch (eventType) {
    'goal' => '进球',
    'yellow_card' => '黄牌',
    'red_card' => '红牌',
    'penalty' => '点球',
    'match_start' => '比赛开始',
    'match_end' => '比赛结束',
    _ => '比赛有新进展',
  };
  return player?.trim().isNotEmpty == true
      ? '$timing · ${player!.trim()}$label'
      : '$timing · $label';
}

// A publication can be revised without scoring again. Goal animation identity
// belongs to the formal result, never to its publication or revision row.
Iterable<(String, bool)> _goalCandidates(Map<String, dynamic> event) sync* {
  if (!_visibleEvent(event)) return;
  final publication = _map(event['publication']);
  if (publication != null) {
    final composition = _map(publication['composition']);
    if (composition?['status'] != 'published') return;
    final outcomes = composition?['outcomes'];
    if (outcomes is List) {
      for (final item in outcomes) {
        final outcome = _map(item);
        if (outcome?['kind'] == 'goal' && outcome?['ruling'] != 'pending') {
          final covered = _map(outcome?['goal'])?['calibrationFactId']
                  ?.toString()
                  .isNotEmpty ==
              true;
          yield (
            outcome?['factId']?.toString() ?? '',
            outcome?['ruling'] == 'valid' &&
                !covered &&
                publication['kind'] != 'supplement'
          );
        }
      }
    }
    return;
  }
  final formal = _map(event['formalOutcome']);
  if (formal?['kind'] == 'goal' && formal?['ruling'] == 'invalid') {
    yield ((event['factId'] ?? formal?['factId'] ?? '').toString(), false);
    return;
  }
  if (formal != null &&
      (formal['kind'] != 'goal' || formal['ruling'] != 'valid')) {
    return;
  }
  if (event['eventType'] != 'goal') return;
  final covered =
      _map(formal?['goal'])?['calibrationFactId']?.toString().isNotEmpty ==
          true;
  yield (
    (event['factId'] ?? event['id'] ?? 'goal:${event['clock'] ?? ''}')
        .toString(),
    !covered
  );
}

Iterable<(String, bool)> _snapshotGoalCandidates(
    List<Map<String, dynamic>> records, String latest) sync* {
  for (final record in records) {
    final candidates = _goalCandidates(record).toList(growable: false);
    yield* candidates;
    // A corrected latest event must not make a previously unobserved, older
    // event look new. New goals within that same complete event remain visible.
    if (latest.isNotEmpty &&
        candidates.any((value) => value.$1 == latest && !value.$2)) {
      break;
    }
  }
}

bool _visibleEvent(Map<String, dynamic> event) {
  if (event['confirmed'] == false) return false;
  final factStatus = event['factStatus']?.toString();
  if (factStatus != null && !['confirmed', 'reconciled'].contains(factStatus)) {
    return false;
  }
  final status = event['status']?.toString();
  if (status != null && status != 'active') return false;
  final composition = _map(_map(event['publication'])?['composition']);
  return composition == null ||
      !['draft', 'candidate'].contains(composition['status']);
}

String _eventIdentity(Map<String, dynamic> event) {
  final composition = _map(_map(event['publication'])?['composition']);
  if (composition?['id'] != null) return 'composition:${composition!['id']}';
  return 'fact:${event['factId'] ?? event['id'] ?? '${event['clock']}:${event['description']}'}';
}

List<Map<String, dynamic>> _snapshotRecords(Map<String, dynamic> snapshot) {
  final compositions = snapshot['compositions'];
  final events = snapshot['recentEvents'];
  final records = <Map<String, dynamic>>[];
  final groupedFacts = <String>{};
  if (compositions is List) {
    for (final value in compositions) {
      final c = _map(value);
      if (c == null || c['status'] != 'published') continue;
      for (final group in [
        'outcomes',
        'substitutions',
        'tacticalStates',
        'shootoutKicks'
      ]) {
        final outcomes = c[group];
        if (outcomes is List) {
          for (final outcome in outcomes) {
            final id = _map(outcome)?['factId']?.toString();
            if (id != null && id.isNotEmpty) groupedFacts.add(id);
          }
        }
      }
      records.add({
        'clock': c['clock'],
        'updatedAt': c['updatedAt'],
        'publication': {'composition': c}
      });
    }
  }
  if (events is List) {
    for (final value in events) {
      final event = _map(value);
      if (event == null ||
          !_visibleEvent(event) ||
          groupedFacts.contains(event['factId']?.toString())) {
        continue;
      }
      records.add(event);
    }
  }
  final indexed = records.indexed.toList();
  indexed.sort((a, b) {
    final left = DateTime.tryParse(a.$2['updatedAt']?.toString() ?? '');
    final right = DateTime.tryParse(b.$2['updatedAt']?.toString() ?? '');
    if (left != null && right != null) {
      final compared = right.compareTo(left);
      if (compared != 0) return compared;
    }
    return a.$1.compareTo(b.$1);
  });
  final seen = <String>{};
  return [
    for (final (_, event) in indexed)
      if (seen.add(_eventIdentity(event))) event
  ];
}

String _compositionDescription(Map<String, dynamic> c) {
  final lines = <String>[];
  if (c['status'] == 'revoked') lines.add('事件已撤销');
  final text = (c['description'] ?? c['title'])?.toString().trim() ?? '';
  if (text.isNotEmpty) lines.add(text);
  final actions = c['actions'];
  if (actions is List) {
    for (final value in actions) {
      final action = _map(value);
      if (action == null) continue;
      final actors = action['actors'];
      final names = actors is List
          ? actors
              .map(_map)
              .whereType<Map<String, dynamic>>()
              .map(_actorName)
              .join('、')
          : '人员待核实';
      final kind = action['kind']?.toString() ?? '';
      final result = _map(action['result'])?['main']?.toString() ?? '';
      lines.add(
          '$names${_actionLabels[kind] ?? '其他动作'}${result.isEmpty ? '' : '（${_resultLabels[result] ?? result}）'}');
    }
  }
  final outcomes = c['outcomes'];
  if (outcomes is List) {
    for (final value in outcomes) {
      final o = _map(value);
      if (o == null) continue;
      final ruling = switch (o['ruling']) {
        'valid' => '有效',
        'invalid' => '已取消',
        _ => '待判定'
      };
      final goal = _map(o['goal']);
      if (o['kind'] == 'goal' && goal != null) {
        final assist = _map(goal['assist']);
        final assistLabel = switch (assist?['state']) {
          'none' => '确认没有助攻',
          'known' => '助攻：${_actorName(_map(assist?['player']) ?? {})}',
          _ => '助攻待核实'
        };
        lines.add(
            '进球$ruling；射手：${_actorName(_map(goal['scorer']) ?? {})}；$assistLabel');
      } else if (o['description']?.toString().trim().isNotEmpty == true) {
        lines.add('${o['description']}（$ruling）');
      }
    }
  }
  return lines.isEmpty ? '比赛有新进展' : lines.join('；');
}

String _actorName(Map<String, dynamic> actor) {
  if (actor['state'] != 'known') return '人员待核实';
  if (actor['name']?.toString().trim().isNotEmpty == true) {
    return actor['name'].toString().trim();
  }
  return actor['kind'] == 'team' ? '整队' : '人员待核实';
}

const _actionLabels = <String, String>{
  'receive': '接球',
  'pass': '传球',
  'carry': '带球',
  'dribble': '突破',
  'shoot': '射门',
  'run': '跑位',
  'screen': '掩护',
  'feint': '佯动',
  'dummy': '漏球／让球',
  'press': '施压',
  'mark': '盯防',
  'double_team': '夹抢',
  'recover': '回追',
  'tackle': '抢断',
  'intercept': '拦截',
  'block': '封堵',
  'clear': '解围',
  'save': '扑救',
  'come_out': '出击',
  'claim': '接球／摘球',
  'punch': '击球',
  'distribute': '出球',
  'duel': '身体对抗',
  'aerial_duel': '争顶',
  'slide_tackle': '铲抢',
  'hold': '拉拽',
  'push': '推搡',
  'hand_contact': '手球接触',
  'other': '其他动作'
};
const _resultLabels = <String, String>{
  'pending': '结果待核实',
  'completed': '完成',
  'blocked': '被封堵',
  'saved': '被扑出',
  'in_net': '入网',
  'missed': '偏出'
};
