import 'dart:collection';

import 'package:flutter/foundation.dart';

import 'match_view_data.dart';
import 'presentation_state.dart';

enum MatchSessionPhase {
  idle,
  welcoming,
  listening,
  userSpeaking,
  understanding,
  speaking,
  permissionDenied,
  offline,
  failed,
  reconnecting,
  recovered,
}

enum MatchSessionPresence { lobby, entering, active, leaving, left }

class AudioInputViewData {
  final String id;
  final String label;

  const AudioInputViewData({required this.id, required this.label});
}

class MatchSessionState {
  final MatchSessionPresence presence;
  final MatchSessionPhase phase;
  final bool connected;
  final String transportStatus;
  final bool firstMeetingCompleted;
  final bool awaitingFirstMeetingGreeting;
  final String? activeTraceId;
  final String? notice;
  final String replyText;
  final String replyDetail;
  final String userText;
  final bool subtitleFallback;
  final MatchViewData match;
  final MatchClockViewData? matchClock;
  final String? latestFactId;
  final int latestFactRevision;
  final Map<String, int> factRevisions;
  final Set<String> retractedFactIds;
  final String expression;
  final String? motion;
  final CompanionPresentation? activePresentation;
  // 主动回合理由(memory-surfacing 1.6):非空 = 本条回复是球球主动开口,
  // 客户端展示「为什么找我聊」入口。普通回合 null。
  final String? replyReason;
  final int pendingAudioCount;
  final List<AudioInputViewData> audioInputDevices;
  final String selectedAudioInputId;
  final String activeAudioInputId;

  const MatchSessionState({
    this.presence = MatchSessionPresence.lobby,
    this.phase = MatchSessionPhase.idle,
    this.connected = false,
    this.transportStatus = 'connecting',
    this.firstMeetingCompleted = false,
    this.awaitingFirstMeetingGreeting = false,
    this.activeTraceId,
    this.notice,
    this.replyText = '今晚我在。开场以后，想说什么直接说。',
    this.replyDetail = '我会跟着比赛节奏回应，不打断你看球。',
    this.userText = '',
    this.subtitleFallback = false,
    this.match = const MatchViewData(),
    this.matchClock,
    this.latestFactId,
    this.latestFactRevision = 0,
    this.factRevisions = const {},
    this.retractedFactIds = const {},
    this.expression = 'idle',
    this.motion = 'idle',
    this.activePresentation,
    this.replyReason,
    this.pendingAudioCount = 0,
    this.audioInputDevices = const [
      AudioInputViewData(id: '', label: '系统默认麦克风'),
    ],
    this.selectedAudioInputId = '',
    this.activeAudioInputId = '',
  });

  MatchSessionState copyWith({
    MatchSessionPresence? presence,
    MatchSessionPhase? phase,
    bool? connected,
    String? transportStatus,
    bool? firstMeetingCompleted,
    bool? awaitingFirstMeetingGreeting,
    String? activeTraceId,
    bool clearTrace = false,
    String? notice,
    bool clearNotice = false,
    String? replyText,
    String? replyDetail,
    String? userText,
    bool? subtitleFallback,
    MatchViewData? match,
    MatchClockViewData? matchClock,
    bool clearMatchClock = false,
    String? latestFactId,
    bool clearFact = false,
    int? latestFactRevision,
    Map<String, int>? factRevisions,
    Set<String>? retractedFactIds,
    String? expression,
    String? motion,
    bool clearMotion = false,
    CompanionPresentation? activePresentation,
    bool clearPresentation = false,
    String? replyReason,
    bool clearReplyReason = false,
    int? pendingAudioCount,
    List<AudioInputViewData>? audioInputDevices,
    String? selectedAudioInputId,
    String? activeAudioInputId,
  }) {
    return MatchSessionState(
      presence: presence ?? this.presence,
      phase: phase ?? this.phase,
      connected: connected ?? this.connected,
      transportStatus: transportStatus ?? this.transportStatus,
      firstMeetingCompleted:
          firstMeetingCompleted ?? this.firstMeetingCompleted,
      awaitingFirstMeetingGreeting:
          awaitingFirstMeetingGreeting ?? this.awaitingFirstMeetingGreeting,
      activeTraceId: clearTrace ? null : (activeTraceId ?? this.activeTraceId),
      notice: clearNotice ? null : (notice ?? this.notice),
      replyText: replyText ?? this.replyText,
      replyDetail: replyDetail ?? this.replyDetail,
      userText: userText ?? this.userText,
      subtitleFallback: subtitleFallback ?? this.subtitleFallback,
      match: match ?? this.match,
      matchClock: clearMatchClock ? null : (matchClock ?? this.matchClock),
      latestFactId: clearFact ? null : (latestFactId ?? this.latestFactId),
      latestFactRevision: latestFactRevision ?? this.latestFactRevision,
      factRevisions: factRevisions ?? this.factRevisions,
      retractedFactIds: retractedFactIds ?? this.retractedFactIds,
      expression: expression ?? this.expression,
      motion: clearMotion ? null : (motion ?? this.motion),
      activePresentation: clearPresentation
          ? null
          : (activePresentation ?? this.activePresentation),
      replyReason: clearReplyReason ? null : (replyReason ?? this.replyReason),
      pendingAudioCount: pendingAudioCount ?? this.pendingAudioCount,
      audioInputDevices: audioInputDevices ?? this.audioInputDevices,
      selectedAudioInputId: selectedAudioInputId ?? this.selectedAudioInputId,
      activeAudioInputId: activeAudioInputId ?? this.activeAudioInputId,
    );
  }
}

class MatchSessionController extends ChangeNotifier {
  MatchSessionState _state;
  MatchSessionPresence _presenceBeforeLeaving = MatchSessionPresence.lobby;
  final List<MatchSessionCommand> _commands = [];
  final PendingAudioQueue _pendingAudio = PendingAudioQueue();
  final DeliveryDeduplicator _seenMatchEvents = DeliveryDeduplicator();
  final DeliveryDeduplicator _seenReactions = DeliveryDeduplicator();
  final DeliveryDeduplicator _seenPresentations = DeliveryDeduplicator();
  final DeliveryDeduplicator _seenAudio = DeliveryDeduplicator();
  final Queue<ReconnectVoiceFallback> _reconnectVoiceFallbacks =
      Queue<ReconnectVoiceFallback>();
  bool _manualReconnectInProgress = false;
  String? _activeMatchReactionEventId;
  bool _matchEndHandled = false;

  /// duplex_playback_capture 总开关（voice-duplex 1.1）：false 即半双工，
  /// 播放期 VAD 不再自动打断。自动降级与设置页开关共用同一入口，可再开。
  bool _duplexPlaybackCapture = true;

  /// 自打断检测（voice-duplex 1.4）：抢断发出后等待下一话轮转写定谳，
  /// 连续误打断达到阈值自动降级半双工。
  bool _awaitingSelfInterruptVerdict = false;
  String _interruptedSpokenText = '';
  int _selfInterruptStreak = 0;

  /// presentation-map.json rows (ADR-0007): phase transitions resolve through
  /// the single source instead of scattered hardcodes. Starts on the
  /// synchronous fallback mirror until [ensurePresentationMapLoaded] swaps in
  /// the parsed asset.
  PresentationMap _presentationMap = PresentationMap.fallback;

  static const int maxReconnectVoiceFallbacks = 4;

  /// 自打断判定参数（voice-duplex 1.4）：转写长度达到 shortTranscriptChars
  /// 直接判真话轮；低于它要看过半字符落在刚播文本里。连续
  /// selfInterruptDegradeThreshold 次误打断自动降级半双工。
  static const int selfInterruptShortTranscriptChars = 4;
  static const double selfInterruptMinOverlap = 0.5;
  static const int selfInterruptDegradeThreshold = 3;

  /// 自动恢复（快修 P1）：降级是外放/嘈杂环境的临时响应——不塞后台定时
  /// 器，改在用户播放期开口的那一刻惰性判定：距上次降级满退避间隔即恢复
  /// 抢话（本次开口直接生效），再降级则间隔翻倍（封顶 30 分钟）。手动重开
  /// （设置页）即重置退避。
  static const Duration duplexRecoveryInitialDelay = Duration(minutes: 3);
  static const Duration duplexRecoveryMaxDelay = Duration(minutes: 30);
  DateTime? _duplexDegradedAt;
  Duration _duplexRecoveryDelay = duplexRecoveryInitialDelay;
  final DateTime Function() _clock;

  MatchSessionController({
    MatchViewData initialMatch = const MatchViewData(),
    DateTime Function()? clock,
  })  : _clock = clock ?? DateTime.now,
        _state = MatchSessionState(match: initialMatch);

  MatchSessionState get state => _state;

  bool get duplexPlaybackCapture => _duplexPlaybackCapture;

  /// duplex_playback_capture 总开关。重新开启时清空误打断连击与恢复退避
  /// ——降级是对连续回声的临时响应，不追责到下一次会话。
  void setDuplexPlaybackCapture(bool enabled) {
    _duplexPlaybackCapture = enabled;
    if (enabled) {
      _selfInterruptStreak = 0;
      _duplexDegradedAt = null;
      _duplexRecoveryDelay = duplexRecoveryInitialDelay;
    }
  }

  /// 播放期开口的惰性恢复点：退避到期即重开抢话并发 recovered 遥测。
  /// 返回是否刚刚恢复了。恢复成功即为本轮退避翻倍（封顶），供下次降级用。
  bool _maybeRecoverDuplex() {
    final degradedAt = _duplexDegradedAt;
    if (degradedAt == null) return false;
    if (_clock().difference(degradedAt) < _duplexRecoveryDelay) {
      return false;
    }
    _duplexPlaybackCapture = true;
    _duplexDegradedAt = null;
    _selfInterruptStreak = 0;
    _duplexRecoveryDelay = _duplexRecoveryDelay * 2 >= duplexRecoveryMaxDelay
        ? duplexRecoveryMaxDelay
        : _duplexRecoveryDelay * 2;
    _commands.add(const SendSocketCommand(
        {'type': 'duplex_event', 'event': 'duplex_recovered'}));
    _publish(_state.copyWith(notice: '已恢复抢话；若再连续误打断会自动降级。'));
    return true;
  }

  /// Loads presentation-map.json once so the phase rows below render from the
  /// single-source table (the fallback mirror is locked to the same JSON by
  /// the contract test, so callers may also skip this and stay consistent).
  Future<void> ensurePresentationMapLoaded() async {
    _presentationMap = await loadPresentationMap();
  }

  /// Controller phase -> `phases` row of presentation-map.json. Phases
  /// without a row (the listening wait, offline/failed/reconnecting…) keep
  /// their client defaults; idle stays owned by the C4 idle tier picker
  /// (phases.idle = "affect-idle-tier").
  static String? _phaseRowKey(MatchSessionPhase phase) => switch (phase) {
        MatchSessionPhase.userSpeaking => 'user_speaking',
        MatchSessionPhase.understanding => 'understanding',
        MatchSessionPhase.speaking => 'qiuqiu_speaking',
        MatchSessionPhase.welcoming => 'session_open',
        _ => null,
      };

  /// (expression, motion) of the phase row, or null when the row is absent
  /// (copyWith then keeps the current body).
  (String, String)? _phasePerformance(MatchSessionPhase phase) {
    final key = _phaseRowKey(phase);
    return key == null ? null : _presentationMap.performanceFor(key);
  }

  /// One-shot fulltime farewell (phases.match_end → happy/wave): fires when
  /// the match first classifies as finished — via the snapshot/clock period
  /// edge (see _fireMatchEndOnEdge) or the legacy match_end event. A held
  /// backend presentation outranks the farewell (ADR-0007 ownership): the
  /// edge stays unconsumed and the farewell fires when the hold elapses
  /// (task 3.8 — delayed, not dropped).
  MatchSessionState applyMatchEnd() {
    final performance = _presentationMap.performanceFor('match_end');
    if (performance == null || _state.activePresentation != null) {
      return _state;
    }
    _matchEndHandled = true;
    _publish(_state.copyWith(
      expression: performance.$1,
      motion: performance.$2,
    ));
    return _state;
  }

  /// Fires the fulltime farewell once, on the edge where the match period
  /// first classifies as finished — retried on later updates while a held
  /// presentation defers it.
  void _fireMatchEndOnEdge({required bool wasEnded}) {
    if (!_matchEndHandled && _state.match.matchEnded) {
      applyMatchEnd();
    }
  }

  List<MatchSessionCommand> takeCommands() {
    final commands = List<MatchSessionCommand>.unmodifiable(_commands);
    _commands.clear();
    return commands;
  }

  bool get leavingActiveSession =>
      _state.presence == MatchSessionPresence.leaving &&
      _presenceBeforeLeaving == MatchSessionPresence.active;
  bool leaveRequiresConfirmation(bool requested) =>
      requested && _state.presence == MatchSessionPresence.active;
  bool get manualReconnectInProgress => _manualReconnectInProgress;

  String get audioInputLabel {
    final displayedId = _state.activeAudioInputId.isNotEmpty
        ? _state.activeAudioInputId
        : _state.selectedAudioInputId;
    for (final device in _state.audioInputDevices) {
      if (device.id == displayedId) return device.label;
    }
    return '系统默认麦克风';
  }

  bool beginEntry() {
    if (_state.presence != MatchSessionPresence.lobby) return false;
    _publish(_state.copyWith(presence: MatchSessionPresence.entering));
    return true;
  }

  MatchSessionState cancelEntry() {
    if (_state.presence == MatchSessionPresence.entering) {
      _publish(_state.copyWith(presence: MatchSessionPresence.lobby));
    }
    return _state;
  }

  MatchSessionState entered() {
    _publish(_state.copyWith(presence: MatchSessionPresence.active));
    return _state;
  }

  void openSession(String userId) {
    _commands.add(SendSocketCommand({'type': 'identify', 'userId': userId}));
    _commands
        .add(SendSocketCommand({'type': 'session_opened', 'userId': userId}));
  }

  bool beginLeaving() {
    if (_state.presence == MatchSessionPresence.leaving ||
        _state.presence == MatchSessionPresence.left) {
      return false;
    }
    _presenceBeforeLeaving = _state.presence;
    _publish(_state.copyWith(presence: MatchSessionPresence.leaving));
    return true;
  }

  MatchSessionState cancelLeaving() {
    if (_state.presence == MatchSessionPresence.leaving) {
      _publish(_state.copyWith(presence: _presenceBeforeLeaving));
    }
    return _state;
  }

  MatchSessionState left() {
    _pendingAudio.clear();
    _reconnectVoiceFallbacks.clear();
    _manualReconnectInProgress = false;
    _activeMatchReactionEventId = null;
    _matchEndHandled = false;
    _awaitingSelfInterruptVerdict = false;
    _interruptedSpokenText = '';
    _selfInterruptStreak = 0;
    _publish(_state.copyWith(
      presence: MatchSessionPresence.left,
      connected: false,
      transportStatus: 'disconnected',
      phase: MatchSessionPhase.idle,
      clearTrace: true,
      awaitingFirstMeetingGreeting: false,
      pendingAudioCount: 0,
    ));
    return _state;
  }

  void _publish(MatchSessionState next) {
    _state = next;
    notifyListeners();
  }

  MatchSessionState setPhase(MatchSessionPhase phase) {
    _publish(_state.copyWith(phase: phase));
    return _state;
  }

  MatchSessionState setTransportStatus(String status) {
    _publish(_state.copyWith(
      transportStatus: status,
      connected: status == 'connected',
    ));
    return _state;
  }

  MatchSessionState initializationFailed() {
    _manualReconnectInProgress = false;
    _publish(_state.copyWith(
      connected: false,
      transportStatus: 'failed',
      phase: MatchSessionPhase.offline,
      notice: '暂时无法建立安全会话，请稍后再试。',
    ));
    return _state;
  }

  bool beginManualReconnect() {
    if (_manualReconnectInProgress) return false;
    _manualReconnectInProgress = true;
    _publish(_state.copyWith(
      connected: false,
      transportStatus: 'connecting',
      phase: MatchSessionPhase.reconnecting,
      notice: '正在重新连接比赛…',
    ));
    _commands.add(const RequestSessionReconnectCommand());
    return true;
  }

  MatchSessionState manualReconnectFailed() {
    _manualReconnectInProgress = false;
    _publish(_state.copyWith(
      connected: false,
      transportStatus: 'failed',
      phase: MatchSessionPhase.offline,
      notice: '安全会话还没准备好，请稍后再试。',
    ));
    return _state;
  }

  MatchSessionState setNotice(String? notice) {
    _publish(_state.copyWith(notice: notice, clearNotice: notice == null));
    return _state;
  }

  MatchSessionState setReply(String text, {String detail = ''}) {
    _publish(_state.copyWith(replyText: text, replyDetail: detail));
    return _state;
  }

  MatchSessionState setUserText(String text) {
    _publish(_state.copyWith(userText: text));
    return _state;
  }

  MatchSessionState setSubtitleFallback(bool enabled) {
    _publish(_state.copyWith(subtitleFallback: enabled));
    return _state;
  }

  MatchSessionState setAudioInputs(
    List<AudioInputViewData> devices, {
    required String selectedId,
    required String activeId,
  }) {
    _publish(_state.copyWith(
      audioInputDevices: List.unmodifiable(devices),
      selectedAudioInputId: selectedId,
      activeAudioInputId: activeId,
    ));
    return _state;
  }

  MatchSessionState selectAudioInput(String id) {
    _publish(_state.copyWith(selectedAudioInputId: id));
    return _state;
  }

  MatchSessionState setFirstMeetingCompleted(bool completed) {
    _publish(_state.copyWith(firstMeetingCompleted: completed));
    return _state;
  }

  MatchSessionState setExpression(String expression) {
    _publish(_state.copyWith(expression: expression));
    return _state;
  }

  MatchSessionState setMotion(String? motion) {
    _publish(_state.copyWith(motion: motion, clearMotion: motion == null));
    return _state;
  }

  MatchSessionState activatePresentation(CompanionPresentation presentation) {
    _publish(_state.copyWith(
      activePresentation: presentation,
      expression: presentation.expression,
      motion: presentation.motion,
    ));
    return _state;
  }

  MatchSessionState clearPresentation() {
    _publish(_state.copyWith(clearPresentation: true));
    return _state;
  }

  MatchSessionState returnPresentation(CompanionPresentation expected) {
    if (!identical(_state.activePresentation, expected)) return _state;
    final resting = presentationReturnState(expected);
    _publish(_state.copyWith(
      clearPresentation: true,
      expression: resting.$1,
      motion: resting.$2,
    ));
    return _state;
  }

  MatchSessionState dispatch(MatchSessionEvent event) {
    switch (event) {
      case SocketSessionEvent(:final connected, :final failed):
        return connected
            ? socketConnected()
            : socketDisconnected(failed: failed);
      case PlaybackSessionEvent(
          :final status,
          :final traceId,
          :final deliveryKey,
          :final continuousEnabled,
          :final error,
        ):
        return handlePlayback(
          status,
          traceId: traceId,
          deliveryKey: deliveryKey,
          continuousEnabled: continuousEnabled,
          error: error,
        );
      case TranscriptSessionEvent(:final finalTranscript):
        _publish(_state.copyWith(
          phase: finalTranscript
              ? MatchSessionPhase.understanding
              : MatchSessionPhase.userSpeaking,
        ));
        return _state;
      case FirstMeetingSessionEvent():
        return markFirstMeetingCompleted();
      case MatchFactSessionEvent(
          :final factId,
          :final revision,
          :final retracted,
          :final relatedIds,
          :final continuousEnabled,
        ):
        if (factId.isEmpty) return _state;
        final currentRevision = _state.factRevisions[factId] ?? -1;
        if (revision < currentRevision) return _state;
        final revisions = Map<String, int>.of(_state.factRevisions)
          ..[factId] = revision;
        final retractedIds = Set<String>.of(_state.retractedFactIds);
        var activeReactionRetracted = false;
        if (retracted) {
          final affected =
              {factId, ...relatedIds}.where((id) => id.isNotEmpty).toSet();
          retractedIds.addAll(affected);
          for (final id in affected) {
            _pendingAudio.removeForEvent(id);
          }
          if (affected.contains(_activeMatchReactionEventId)) {
            activeReactionRetracted = true;
            _activeMatchReactionEventId = null;
            _commands.add(const PauseAudioCommand());
            _commands.add(const CancelPresentationReturnCommand());
          }
        } else {
          retractedIds.remove(factId);
        }
        final clearsLatest = retracted && factId == _state.latestFactId;
        _publish(_state.copyWith(
          latestFactId: retracted ? null : factId,
          clearFact: clearsLatest,
          latestFactRevision: clearsLatest
              ? revision
              : (retracted ? _state.latestFactRevision : revision),
          factRevisions: Map.unmodifiable(revisions),
          retractedFactIds: Set.unmodifiable(retractedIds),
          replyText: activeReactionRetracted ? _state.match.eventLabel : null,
          phase: activeReactionRetracted
              ? (continuousEnabled
                  ? MatchSessionPhase.listening
                  : MatchSessionPhase.idle)
              : null,
          clearPresentation: activeReactionRetracted,
          expression: activeReactionRetracted
              ? (continuousEnabled ? 'listening' : 'idle')
              : null,
          motion: activeReactionRetracted
              ? (continuousEnabled ? 'listen' : 'idle')
              : null,
          pendingAudioCount: _pendingAudio.length,
          clearNotice: activeReactionRetracted,
        ));
        return _state;
      case PresentationSessionEvent(:final expression, :final motion):
        _publish(_state.copyWith(expression: expression, motion: motion));
        return _state;
      case AudioQueueClearedSessionEvent():
        _pendingAudio.clear();
        _publish(_state.copyWith(pendingAudioCount: 0));
        return _state;
      case MatchSnapshotSessionEvent(:final snapshot, :final now):
        final clock = MatchClockViewData.tryParse(_map(snapshot['matchClock']));
        var match = _state.match.withSnapshot(snapshot, now: now);
        if (clock != null &&
            _state.matchClock != null &&
            clock.version < _state.matchClock!.version) {
          match = match.copyWith(
            period: _state.matchClock!.period,
            clock: _state.match.clock,
          );
          _publish(_state.copyWith(match: match));
          return _state;
        }
        final wasEnded = _state.match.matchEnded;
        _publish(_state.copyWith(match: match, matchClock: clock));
        _fireMatchEndOnEdge(wasEnded: wasEnded);
        return _state;
      case MatchClockSessionEvent(:final clock, :final now):
        final parsed = MatchClockViewData.tryParse(clock);
        if (parsed == null ||
            (_state.matchClock != null &&
                parsed.version < _state.matchClock!.version)) {
          return _state;
        }
        final wasEnded = _state.match.matchEnded;
        _publish(_state.copyWith(
          matchClock: parsed,
          match: _state.match.copyWith(
            period: parsed.period,
            clock: parsed.displayAt(now),
            hasMatchInfo: true,
          ),
        ));
        _fireMatchEndOnEdge(wasEnded: wasEnded);
        return _state;
      case MatchEventProjectionSessionEvent(
          :final event,
          :final snapshot,
          :final isNewEvent,
          :final deliveryKey,
          :final now
        ):
        final shouldProjectEvent =
            isNewEvent ?? _seenMatchEvents.remember(deliveryKey);
        final snapshotClock = snapshot == null
            ? null
            : MatchClockViewData.tryParse(_map(snapshot['matchClock']));
        var match = snapshot == null
            ? _state.match
            : _state.match.withSnapshot(snapshot, now: now);
        var matchClock = _state.matchClock;
        if (snapshotClock != null) {
          if (matchClock == null ||
              snapshotClock.version >= matchClock.version) {
            matchClock = snapshotClock;
          } else {
            match = match.copyWith(
              period: matchClock.period,
              clock: _state.match.clock,
            );
          }
        }
        if (event != null && shouldProjectEvent) match = match.withEvent(event);
        final wasEnded = _state.match.matchEnded;
        _publish(_state.copyWith(match: match, matchClock: matchClock));
        _fireMatchEndOnEdge(wasEnded: wasEnded);
        return _state;
      case LegacyMatchSessionEvent(:final score, :final minute):
        var match = _state.match;
        if (score != null) match = match.withLegacyScore(score);
        if (minute != null) match = match.copyWith(clock: "$minute'");
        _publish(_state.copyWith(match: match));
        return _state;
    }
  }

  MatchSessionState tickClock(DateTime now) {
    final clock = _state.matchClock;
    if (clock == null || !clock.running) return _state;
    final display = clock.displayAt(now);
    if (display == _state.match.clock) return _state;
    _publish(_state.copyWith(
      match: _state.match.copyWith(period: clock.period, clock: display),
    ));
    return _state;
  }

  MatchSessionState socketConnected() {
    _manualReconnectInProgress = false;
    _publish(_state.copyWith(
      connected: true,
      transportStatus: 'connected',
      phase: _state.phase == MatchSessionPhase.offline ||
              _state.phase == MatchSessionPhase.reconnecting
          ? MatchSessionPhase.recovered
          : _state.phase,
      clearNotice: true,
    ));
    _requestNextReconnectVoiceFallback();
    return _state;
  }

  MatchSessionState socketDisconnected({bool failed = false}) {
    if (failed) _manualReconnectInProgress = false;
    _publish(_state.copyWith(
      connected: false,
      transportStatus: failed ? 'failed' : 'reconnecting',
      phase:
          failed ? MatchSessionPhase.offline : MatchSessionPhase.reconnecting,
      notice: failed ? '暂时没连上比赛，但你仍可以留在这里。' : '正在回到比赛现场…',
    ));
    return _state;
  }

  MatchSessionState beginListening() {
    if (_state.phase == MatchSessionPhase.idle ||
        _state.phase == MatchSessionPhase.offline) {
      _publish(_state.copyWith(phase: MatchSessionPhase.listening));
    }
    return _state;
  }

  MatchSessionState beginSpeaking(String traceId) {
    // 新回复开播：上一轮抢断的自打断判定窗口随之关闭。
    _awaitingSelfInterruptVerdict = false;
    _interruptedSpokenText = '';
    _publish(_state.copyWith(
      phase: MatchSessionPhase.speaking,
      activeTraceId: traceId,
      clearNotice: true,
    ));
    return _state;
  }

  MatchSessionState interrupt() {
    final phase = _state.phase == MatchSessionPhase.userSpeaking ||
            _state.phase == MatchSessionPhase.understanding
        ? _state.phase
        : MatchSessionPhase.listening;
    _publish(_state.copyWith(phase: phase, clearTrace: true));
    return _state;
  }

  MatchSessionState serverInterrupted() {
    _pendingAudio.clear();
    _commands.add(const PauseAudioCommand());
    _commands.add(const CancelPresentationReturnCommand());
    final phase = _state.phase == MatchSessionPhase.userSpeaking ||
            _state.phase == MatchSessionPhase.understanding
        ? _state.phase
        : MatchSessionPhase.listening;
    _publish(_state.copyWith(
      phase: phase,
      clearTrace: true,
      clearPresentation: true,
      expression: phase == MatchSessionPhase.listening ? 'listening' : null,
      motion: phase == MatchSessionPhase.listening ? 'listen' : null,
      pendingAudioCount: 0,
    ));
    return _state;
  }

  MatchSessionState markFirstMeetingCompleted() {
    _publish(_state.copyWith(firstMeetingCompleted: true));
    return _state;
  }

  MatchSessionState clearPlayback() {
    _publish(_state.copyWith(clearTrace: true));
    return _state;
  }

  void queueReconnectVoiceFallback(ReconnectVoiceFallback fallback) {
    while (_reconnectVoiceFallbacks.length >= maxReconnectVoiceFallbacks) {
      _reconnectVoiceFallbacks.removeFirst();
    }
    _reconnectVoiceFallbacks.addLast(fallback);
  }

  void discardPendingSessionWork() {
    _commands.clear();
    _reconnectVoiceFallbacks.clear();
    _pendingAudio.clear();
    _manualReconnectInProgress = false;
    _awaitingSelfInterruptVerdict = false;
    _interruptedSpokenText = '';
  }

  void completeReconnectVoiceFallback(bool sent) {
    if (!sent || _reconnectVoiceFallbacks.isEmpty) return;
    _reconnectVoiceFallbacks.removeFirst();
    _requestNextReconnectVoiceFallback();
  }

  void _requestNextReconnectVoiceFallback() {
    if (!_state.connected || _reconnectVoiceFallbacks.isEmpty) return;
    _commands.add(SendReconnectVoiceCommand(_reconnectVoiceFallbacks.first));
  }

  MatchSessionState transcriptPartial(String text,
      {bool anotherUtteranceActive = false}) {
    if (anotherUtteranceActive || text.trim().isEmpty) return _state;
    _publish(_state.copyWith(
      phase: MatchSessionPhase.userSpeaking,
      userText: text.trim(),
      clearNotice: true,
      clearReplyReason: true,
    ));
    return _state;
  }

  MatchSessionState transcriptFinal(String text,
      {bool userStillSpeaking = false}) {
    if (userStillSpeaking) return _state;
    final performance = _phasePerformance(MatchSessionPhase.understanding);
    _publish(_state.copyWith(
      phase: MatchSessionPhase.understanding,
      userText: text.trim().isEmpty ? '刚刚说的话' : text.trim(),
      expression: performance?.$1,
      motion: performance?.$2,
      clearNotice: true,
    ));
    if (_awaitingSelfInterruptVerdict) _resolveSelfInterruptVerdict(text);
    return _state;
  }

  MatchSessionState transcriptRecoverableError(
      {bool anotherUtteranceActive = false}) {
    if (!anotherUtteranceActive) {
      _publish(_state.copyWith(notice: '实时转写暂时有点慢，正在继续识别…'));
    }
    return _state;
  }

  MatchSessionState transcriptFallbackUnavailable() {
    _publish(_state.copyWith(notice: '实时转写中断，句尾会自动重试。'));
    // 转写彻底失败等价「转写为空」：仍是抢断后的有效定谳信号。
    if (_awaitingSelfInterruptVerdict) _resolveSelfInterruptVerdict('');
    return _state;
  }

  MatchSessionState voiceSubmitted({
    required bool sent,
    required bool preserveCurrentCapture,
  }) {
    if (preserveCurrentCapture) {
      _publish(_state.copyWith(
        notice: sent ? null : '现在还没连上，稍后再试一次。',
        clearNotice: sent,
      ));
      return _state;
    }
    final userText =
        _state.userText.trim().isEmpty || _state.userText == '正在识别…'
            ? '刚刚说的话'
            : _state.userText;
    final performance =
        sent ? _phasePerformance(MatchSessionPhase.understanding) : null;
    _publish(_state.copyWith(
      phase: sent ? MatchSessionPhase.understanding : MatchSessionPhase.offline,
      userText: userText,
      expression: performance?.$1,
      motion: performance?.$2,
      notice: sent ? null : '现在还没连上，稍后再试一次。',
      clearNotice: sent,
    ));
    return _state;
  }

  MatchSessionState textSubmitted(String text, {required bool sent}) {
    _commands.add(const CancelPresentationReturnCommand());
    final performance =
        sent ? _phasePerformance(MatchSessionPhase.understanding) : null;
    _publish(_state.copyWith(
      userText: text,
      phase: sent ? MatchSessionPhase.understanding : MatchSessionPhase.offline,
      expression: performance?.$1,
      motion: performance?.$2,
      clearPresentation: sent,
      notice: sent ? null : '现在还没连上，文字没有发出去。',
      clearNotice: sent,
    ));
    return _state;
  }

  MatchSessionState vadListening({required bool hasPendingTranscript}) {
    _commands.add(
        const SendSocketCommand({'type': 'user_activity', 'state': 'idle'}));
    _commands.add(const StartStreamingCaptureCommand());
    if (hasPendingTranscript ||
        _state.phase == MatchSessionPhase.userSpeaking ||
        _state.phase == MatchSessionPhase.understanding ||
        _state.phase == MatchSessionPhase.speaking ||
        _state.phase == MatchSessionPhase.welcoming) {
      return _state;
    }
    _publish(_state.copyWith(
      phase: MatchSessionPhase.listening,
      expression: _state.activePresentation == null ? 'listening' : null,
      motion: _state.activePresentation == null ? 'listen' : null,
      clearNotice: true,
    ));
    return _state;
  }

  MatchSessionState vadSpeaking({required bool continuousEnabled}) {
    // 半双工降级（duplex_playback_capture=off）：播放期 VAD 事件整体
    // 忽略——user_activity speaking 会在服务端取消排程话轮，等价打断，
    // 所以连活动上报一并跳过。手动打断路径不受影响。降级满退避间隔时
    // 在这里惰性恢复（快修 P1）：本次开口直接按抢断路径走。
    if (!_duplexPlaybackCapture &&
        (_state.phase == MatchSessionPhase.speaking ||
            _state.awaitingFirstMeetingGreeting)) {
      if (!_maybeRecoverDuplex()) {
        return _state;
      }
    }
    _commands.add(const SendSocketCommand(
        {'type': 'user_activity', 'state': 'speaking'}));
    if (_state.phase == MatchSessionPhase.speaking ||
        _state.awaitingFirstMeetingGreeting) {
      _commands.add(const SendSocketCommand({'type': 'interrupt'}));
      _commands.add(const PauseAudioCommand());
      _armSelfInterruptCheck();
      _finishFirstMeetingGreeting(continuousEnabled);
    }
    _commands.add(const CancelPresentationReturnCommand());
    final performance = _phasePerformance(MatchSessionPhase.userSpeaking);
    _publish(_state.copyWith(
      phase: MatchSessionPhase.userSpeaking,
      expression: performance?.$1,
      motion: performance?.$2,
      clearPresentation: true,
      clearTrace: true,
    ));
    return _state;
  }

  /// 抢断发出即挂起定谳窗口：刚播文本留作回声比对基准。
  void _armSelfInterruptCheck() {
    _awaitingSelfInterruptVerdict = true;
    _interruptedSpokenText = _state.replyText.trim();
  }

  /// 自打断定谳（voice-duplex 1.4）：抢断后的话轮转写为空/极短且与刚播
  /// 文本高度重叠，判为回声误打断——上报遥测、恢复被停的播放并累计连击；
  /// 连续达到阈值自动降级半双工，可在设置里重新开启。
  void _resolveSelfInterruptVerdict(String transcript) {
    _awaitingSelfInterruptVerdict = false;
    final normalized = transcript.trim();
    final playedText = _interruptedSpokenText;
    _interruptedSpokenText = '';
    if (!looksLikeSelfInterrupt(
      transcript: normalized,
      playedText: playedText,
      shortTranscriptChars: selfInterruptShortTranscriptChars,
      minOverlap: selfInterruptMinOverlap,
    )) {
      _selfInterruptStreak = 0;
      return;
    }
    _selfInterruptStreak += 1;
    _commands.add(SendSocketCommand({
      'type': 'duplex_event',
      'event': 'self_interrupt_suspected',
      'transcript': normalized,
      'streak': _selfInterruptStreak,
    }));
    _commands.add(const ResumeInterruptedPlaybackCommand());
    if (_selfInterruptStreak < selfInterruptDegradeThreshold) return;
    _duplexPlaybackCapture = false;
    _selfInterruptStreak = 0;
    _duplexDegradedAt = _clock();
    _commands.add(const SendSocketCommand(
        {'type': 'duplex_event', 'event': 'duplex_degraded'}));
    _publish(_state.copyWith(notice: '连续误打断，已暂时改回半双工；稍后再开口会自动恢复抢话。'));
  }

  MatchSessionState vadSentenceStreamed() {
    final performance = _phasePerformance(MatchSessionPhase.understanding);
    _publish(_state.copyWith(
      phase: MatchSessionPhase.understanding,
      userText: _state.userText.trim().isEmpty ? '正在识别…' : _state.userText,
      expression: performance?.$1,
      motion: performance?.$2,
    ));
    return _state;
  }

  MatchSessionState vadIdle() {
    _commands.add(const CancelActiveTranscriptionCommand());
    _commands.add(
        const SendSocketCommand({'type': 'user_activity', 'state': 'idle'}));
    if (_state.phase != MatchSessionPhase.offline) {
      _publish(_state.copyWith(phase: MatchSessionPhase.idle));
    }
    return _state;
  }

  MatchSessionState vadPermissionDenied() {
    _commands.add(const CancelActiveTranscriptionCommand());
    _commands.add(const OpenTextModeCommand());
    _publish(_state.copyWith(
      phase: MatchSessionPhase.permissionDenied,
      notice: '没有麦克风权限，先打字也能继续陪看。',
    ));
    return _state;
  }

  MatchSessionState vadFailed() {
    _commands.add(const CancelActiveTranscriptionCommand());
    _publish(_state.copyWith(
      phase: MatchSessionPhase.failed,
      notice: '麦克风暂时没准备好，可以重试或打字。',
    ));
    return _state;
  }

  /// 被顶替/静音跳过：既有 voice_playback 回执之外，补一条 playback_result
  /// 实报（skipped）；缺 deliveryKey 的旧下发路径只走原回执。
  void _sendSkippedPlaybackReceipts(PendingAudio metadata,
      {required String reason}) {
    final receipt = mutedPlaybackReceipt(metadata);
    if (receipt != null) _commands.add(SendSocketCommand(receipt));
    final result = playbackResultReceipt(metadata, reason: reason);
    if (result != null) _commands.add(SendSocketCommand(result));
  }

  bool receiveReply({
    required String text,
    required String detail,
    String? source,
    String? eventId,
    String? deliveryKey,
    String? traceId,
    CompanionPresentation? presentation,
    String? reason,
  }) {
    if (source == 'match_reaction' &&
        !_seenReactions.remember(deliveryKey ?? eventId)) {
      return false;
    }
    if (source == 'match_reaction' &&
        isRetractedMatchReaction(eventId, _state.retractedFactIds)) {
      return false;
    }
    final isFirstMeeting = source == 'first_meeting';
    if (source == 'match_reaction') {
      _activeMatchReactionEventId = eventId?.trim();
    } else {
      _activeMatchReactionEventId = null;
    }
    if (presentation != null) {
      _commands.add(const CancelPresentationReturnCommand());
    }
    final fallbackPerformance = presentation == null
        ? _phasePerformance(
            isFirstMeeting
                ? MatchSessionPhase.welcoming
                : MatchSessionPhase.speaking,
          )
        : null;
    _publish(_state.copyWith(
      subtitleFallback: false,
      replyText: text,
      replyDetail: detail,
      replyReason: reason,
      phase: isFirstMeeting
          ? MatchSessionPhase.welcoming
          : MatchSessionPhase.understanding,
      firstMeetingCompleted: isFirstMeeting ? true : null,
      awaitingFirstMeetingGreeting:
          isFirstMeeting ? true : _state.awaitingFirstMeetingGreeting,
      activePresentation: presentation,
      expression: presentation?.expression ?? fallbackPerformance?.$1,
      motion: presentation?.motion ?? fallbackPerformance?.$2,
    ));
    if (isFirstMeeting) {
      _commands.add(const PersistFirstMeetingCommand());
    }
    final normalizedTraceId = traceId?.trim() ?? '';
    if (normalizedTraceId.isNotEmpty) {
      _commands.add(SendSocketCommand(
          {'type': 'reply_displayed', 'traceId': normalizedTraceId}));
    }
    return true;
  }

  bool receivePresentation({
    required CompanionPresentation presentation,
    String? source,
    String? eventId,
    String? deliveryKey,
  }) {
    if (source == 'match_reaction' &&
        !_seenPresentations.remember(deliveryKey)) {
      return false;
    }
    if (source == 'match_reaction' &&
        isRetractedMatchReaction(eventId, _state.retractedFactIds)) {
      return false;
    }
    if (source == 'match_reaction') {
      _activeMatchReactionEventId = eventId?.trim();
    }
    _commands.add(const CancelPresentationReturnCommand());
    _publish(_state.copyWith(
      activePresentation: presentation,
      expression: presentation.expression,
      motion: presentation.motion,
    ));
    _commands.add(const SchedulePresentationReturnCommand());
    return true;
  }

  void queueAudioMetadata(PendingAudio metadata, {String? source}) {
    // deliveryKey 去重覆盖两条服务端下发通道：match_reaction（回合反应，
    // 恢复重发可能重复）与 backchannel（微反应 v1.1，重连后事件再投影会
    // 重新触发）；两者都按下发键一进一出。句粒度路径（voice-streaming-
    // delivery 3.4）一个回合多帧共享同一 turn 级 deliveryKey，只有
    // sentenceIndex 逐句区分——去重键并上句序号，重发仍逐句挡，正常流
    // 的第 2..n 句不再被误标 skip（整段路径不带句序号，键不变）。
    final dedupeByDeliveryKey =
        source == 'match_reaction' || source == 'backchannel';
    final sentenceKey =
        (metadata.sentenceIndex ?? 0) > 0 ? '#s${metadata.sentenceIndex}' : '';
    final duplicate = dedupeByDeliveryKey &&
        !_seenAudio.remember('${metadata.deliveryKey}$sentenceKey');
    final retracted = source == 'match_reaction' &&
        isRetractedMatchReaction(metadata.eventId, _state.retractedFactIds);
    _pendingAudio.add(metadata.copyWith(skip: duplicate || retracted));
    _publish(_state.copyWith(pendingAudioCount: _pendingAudio.length));
  }

  void consumeAudio(
    Uint8List audioBytes, {
    required bool soundEnabled,
    required bool continuousEnabled,
  }) {
    final metadata =
        _pendingAudio.take() ?? const PendingAudio(mime: 'audio/wav');
    if (metadata.skip) {
      _sendSkippedPlaybackReceipts(metadata, reason: 'superseded');
      _publish(_state.copyWith(pendingAudioCount: _pendingAudio.length));
      return;
    }
    if (!soundEnabled) {
      _sendSkippedPlaybackReceipts(metadata, reason: 'muted');
      _publish(_state.copyWith(
        pendingAudioCount: _pendingAudio.length,
        phase: continuousEnabled
            ? MatchSessionPhase.listening
            : MatchSessionPhase.idle,
      ));
      _commands.add(const SchedulePresentationReturnCommand());
      _finishFirstMeetingGreeting(continuousEnabled);
      return;
    }
    _commands.add(PlayAudioCommand(audioBytes, metadata));
    // 微反应字幕微标注(memory-surfacing 1.8):backchannel 帧播放时在字幕区
    // 弱化展示短语,播放结束(handlePlayback 终态)由 notice 机制自然让位。
    final backchannelText = metadata.backchannelText?.trim() ?? '';
    if (backchannelText.isNotEmpty) {
      _publish(_state.copyWith(
        notice: '（小声）$backchannelText',
        clearReplyReason: true,
      ));
    }
    _publish(_state.copyWith(pendingAudioCount: _pendingAudio.length));
  }

  MatchSessionState handlePlayback(
    String status, {
    String? traceId,
    String? deliveryKey,
    required bool continuousEnabled,
    String? error,
    bool affectsSession = true,
  }) {
    final normalizedTraceId = traceId?.trim() ?? '';
    if (normalizedTraceId.isNotEmpty) {
      _commands.add(SendSocketCommand({
        'type': 'voice_playback',
        'traceId': normalizedTraceId,
        'state': status == 'failed' ? 'error' : status,
      }));
    }
    // 播放终态实报：只随下发时带 deliveryKey 的音频发送，旧下发路径不发
    // （向后兼容）；started 非终态不报。
    final normalizedDeliveryKey = deliveryKey?.trim() ?? '';
    final reportedState = playbackResultState(status);
    if (normalizedDeliveryKey.isNotEmpty && reportedState != null) {
      final reason = error?.trim() ?? '';
      _commands.add(SendSocketCommand({
        'type': 'playback_result',
        'deliveryKey': normalizedDeliveryKey,
        'state': reportedState,
        if (reason.isNotEmpty) 'reason': reason,
      }));
    }
    if (!affectsSession) return _state;
    switch (status) {
      case 'started':
        final performance = _state.activePresentation == null
            ? _phasePerformance(MatchSessionPhase.speaking)
            : null;
        _commands.add(const CancelPresentationReturnCommand());
        // 新回复开播：上一轮抢断的自打断判定窗口随之关闭。
        _awaitingSelfInterruptVerdict = false;
        _interruptedSpokenText = '';
        _publish(_state.copyWith(
          phase: MatchSessionPhase.speaking,
          activeTraceId: normalizedTraceId,
          expression: performance?.$1,
          motion: performance?.$2,
          clearNotice: true,
        ));
      case 'ended':
      case 'completed':
        _publish(_state.copyWith(
          phase: continuousEnabled
              ? MatchSessionPhase.listening
              : MatchSessionPhase.idle,
          clearTrace: true,
          expression: _state.activePresentation == null
              ? (continuousEnabled ? 'listening' : 'idle')
              : null,
          motion: _state.activePresentation == null
              ? (continuousEnabled ? 'listen' : 'idle')
              : null,
          clearNotice: true,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
      case 'interrupted':
        final preserved = _state.phase == MatchSessionPhase.userSpeaking ||
                _state.phase == MatchSessionPhase.understanding
            ? _state.phase
            : MatchSessionPhase.listening;
        _commands.add(const CancelPresentationReturnCommand());
        _publish(_state.copyWith(
          phase: preserved,
          clearTrace: true,
          clearPresentation: true,
          expression:
              preserved == MatchSessionPhase.listening ? 'listening' : null,
          motion: preserved == MatchSessionPhase.listening ? 'listen' : null,
        ));
      case 'blocked':
        _publish(_state.copyWith(
          subtitleFallback: true,
          phase: continuousEnabled
              ? MatchSessionPhase.listening
              : MatchSessionPhase.idle,
          notice: '轻触一下屏幕，我就能开口。',
          clearTrace: true,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
      case 'failed':
        _publish(_state.copyWith(
          subtitleFallback: true,
          phase: continuousEnabled
              ? MatchSessionPhase.listening
              : MatchSessionPhase.idle,
          notice: '声音暂时没播放出来，字幕还在。',
          clearTrace: true,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
    }
    return _state;
  }

  MatchSessionState handleVoiceStatus(String status,
      {required bool continuousEnabled}) {
    switch (status) {
      case 'text_fallback':
        _publish(_state.copyWith(notice: '这句没听清，已经用文字继续。'));
      case 'truncated':
        // 部分音频已播、流中断：内容已全文在字幕（文本先行），轻提示不误导。
        _publish(_state.copyWith(
          notice: '回答没播完，内容都在字幕里。',
          phase: continuousEnabled
              ? MatchSessionPhase.listening
              : MatchSessionPhase.idle,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
      case 'tts_fallback':
        _publish(_state.copyWith(
          notice: '声音暂时没出来，回答已显示在字幕里。',
          subtitleFallback: true,
          phase: continuousEnabled
              ? MatchSessionPhase.listening
              : MatchSessionPhase.idle,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
      case 'failed':
        _publish(_state.copyWith(
          notice: '这句没听清，再说一次就好。',
          phase: MatchSessionPhase.failed,
        ));
        _commands.add(const SchedulePresentationReturnCommand());
        _finishFirstMeetingGreeting(continuousEnabled);
    }
    return _state;
  }

  MatchSessionState firstMeetingRequested(
      {required bool sent, required bool continuousEnabled}) {
    if (!sent) {
      if (continuousEnabled) _commands.add(const StartVadCommand());
      return _state;
    }
    final performance = _phasePerformance(MatchSessionPhase.welcoming);
    _publish(_state.copyWith(
      awaitingFirstMeetingGreeting: true,
      phase: MatchSessionPhase.welcoming,
      expression: performance?.$1,
      motion: performance?.$2,
      replyText: '嗨，我是球球。',
      replyDetail: '第一次见面，先让我认真和你打个招呼。',
      clearNotice: true,
    ));
    if (continuousEnabled) _commands.add(const StartVadCommand());
    return _state;
  }

  bool firstMeetingStatus(String status, {required bool continuousEnabled}) {
    if (status != 'delivered' && status != 'skipped') return false;
    if (!_state.firstMeetingCompleted) {
      _publish(_state.copyWith(firstMeetingCompleted: true));
      _commands.add(const PersistFirstMeetingCommand());
    }
    if (status == 'skipped') {
      _finishFirstMeetingGreeting(continuousEnabled);
    }
    return true;
  }

  void finishFirstMeetingGreeting({required bool continuousEnabled}) {
    _finishFirstMeetingGreeting(continuousEnabled);
  }

  void _finishFirstMeetingGreeting(bool continuousEnabled) {
    if (!_state.awaitingFirstMeetingGreeting) return;
    _publish(_state.copyWith(awaitingFirstMeetingGreeting: false));
    if (_state.presence == MatchSessionPresence.active && continuousEnabled) {
      _commands.add(const StartVadCommand());
    }
  }
}

sealed class MatchSessionEvent {
  const MatchSessionEvent();
}

sealed class MatchSessionCommand {
  const MatchSessionCommand();
}

class SendSocketCommand extends MatchSessionCommand {
  final Map<String, dynamic> message;
  const SendSocketCommand(this.message);
}

class PauseAudioCommand extends MatchSessionCommand {
  const PauseAudioCommand();
}

/// 自打断兜底（voice-duplex 1.4）：被误停的那句由界面用暂存副本重新
/// 入队播放，音频字节在界面层，控制器只发意图。
class ResumeInterruptedPlaybackCommand extends MatchSessionCommand {
  const ResumeInterruptedPlaybackCommand();
}

class PlayAudioCommand extends MatchSessionCommand {
  final Uint8List audio;
  final PendingAudio metadata;
  PlayAudioCommand(Uint8List audio, this.metadata)
      : audio = Uint8List.fromList(audio);
}

class StartVadCommand extends MatchSessionCommand {
  const StartVadCommand();
}

class StartStreamingCaptureCommand extends MatchSessionCommand {
  const StartStreamingCaptureCommand();
}

class CancelActiveTranscriptionCommand extends MatchSessionCommand {
  const CancelActiveTranscriptionCommand();
}

class SchedulePresentationReturnCommand extends MatchSessionCommand {
  const SchedulePresentationReturnCommand();
}

class CancelPresentationReturnCommand extends MatchSessionCommand {
  const CancelPresentationReturnCommand();
}

class PersistFirstMeetingCommand extends MatchSessionCommand {
  const PersistFirstMeetingCommand();
}

class OpenTextModeCommand extends MatchSessionCommand {
  const OpenTextModeCommand();
}

class RequestSessionReconnectCommand extends MatchSessionCommand {
  const RequestSessionReconnectCommand();
}

class SendReconnectVoiceCommand extends MatchSessionCommand {
  final ReconnectVoiceFallback fallback;
  const SendReconnectVoiceCommand(this.fallback);
}

class SocketSessionEvent extends MatchSessionEvent {
  final bool connected;
  final bool failed;
  const SocketSessionEvent({required this.connected, this.failed = false});
}

class PlaybackSessionEvent extends MatchSessionEvent {
  final String status;
  final String? traceId;
  final String? deliveryKey;
  final bool continuousEnabled;
  final String? error;
  const PlaybackSessionEvent(
    this.status, {
    this.traceId,
    this.deliveryKey,
    this.continuousEnabled = false,
    this.error,
  });
}

class TranscriptSessionEvent extends MatchSessionEvent {
  final bool finalTranscript;
  const TranscriptSessionEvent({required this.finalTranscript});
}

class FirstMeetingSessionEvent extends MatchSessionEvent {
  const FirstMeetingSessionEvent();
}

class MatchFactSessionEvent extends MatchSessionEvent {
  final String factId;
  final int revision;
  final bool retracted;
  final Set<String> relatedIds;
  final bool continuousEnabled;
  const MatchFactSessionEvent(this.factId, this.revision,
      {this.retracted = false,
      this.relatedIds = const {},
      this.continuousEnabled = false});
}

class PresentationSessionEvent extends MatchSessionEvent {
  final String expression;
  final String motion;
  const PresentationSessionEvent(
      {required this.expression, required this.motion});
}

class AudioQueueClearedSessionEvent extends MatchSessionEvent {
  const AudioQueueClearedSessionEvent();
}

class MatchSnapshotSessionEvent extends MatchSessionEvent {
  final Map<String, dynamic> snapshot;
  final DateTime now;
  MatchSnapshotSessionEvent(Map<String, dynamic> snapshot, this.now)
      : snapshot = Map.unmodifiable(snapshot);
}

class MatchClockSessionEvent extends MatchSessionEvent {
  final Map<String, dynamic> clock;
  final DateTime now;
  MatchClockSessionEvent(Map<String, dynamic> clock, this.now)
      : clock = Map.unmodifiable(clock);
}

class MatchEventProjectionSessionEvent extends MatchSessionEvent {
  final Map<String, dynamic>? event;
  final Map<String, dynamic>? snapshot;
  final bool? isNewEvent;
  final String? deliveryKey;
  final DateTime now;

  MatchEventProjectionSessionEvent({
    Map<String, dynamic>? event,
    Map<String, dynamic>? snapshot,
    this.isNewEvent,
    this.deliveryKey,
    required this.now,
  })  : event = event == null ? null : Map.unmodifiable(event),
        snapshot = snapshot == null ? null : Map.unmodifiable(snapshot);
}

class LegacyMatchSessionEvent extends MatchSessionEvent {
  final String? score;
  final Object? minute;
  const LegacyMatchSessionEvent({this.score, this.minute});
}

class PendingAudio {
  final String mime;
  final String? traceId;
  final String? eventId;
  final String? deliveryKey;

  /// 句粒度帧的句序号（voice-streaming-delivery 3.4，0 基；服务端 wire 层
  /// 对 0 省略，整段路径不带）。只参与去重键区分同回合的各句帧，
  /// FIFO 配对仍按到达序。
  final int? sentenceIndex;
  final int? byteLength;
  final bool skip;

  /// 微反应短语(memory-surfacing 1.8):backchannel 帧携带,播放时作字幕
  /// 微标注;不进对话流。
  final String? backchannelText;

  /// 口播文本与词级时间戳（BreezeBlue / lipsync-text.js 优先级 1 口型驱动）。
  final String? spokenText;
  final List<Map<String, dynamic>>? wordTimestamps;

  const PendingAudio({
    required this.mime,
    this.traceId,
    this.eventId,
    this.deliveryKey,
    this.sentenceIndex,
    this.byteLength,
    this.skip = false,
    this.backchannelText,
    this.spokenText,
    this.wordTimestamps,
  });

  PendingAudio copyWith({bool? skip}) => PendingAudio(
        mime: mime,
        traceId: traceId,
        eventId: eventId,
        deliveryKey: deliveryKey,
        sentenceIndex: sentenceIndex,
        byteLength: byteLength,
        skip: skip ?? this.skip,
        backchannelText: backchannelText,
        spokenText: spokenText,
        wordTimestamps: wordTimestamps,
      );
}

class PendingAudioQueue {
  final Queue<PendingAudio> _items = Queue<PendingAudio>();

  int get length => _items.length;
  void add(PendingAudio metadata) => _items.addLast(metadata);
  PendingAudio? take() => _items.isEmpty ? null : _items.removeFirst();

  void removeForEvent(String eventId) {
    final normalized = eventId.trim();
    if (normalized.isEmpty) return;
    _items.removeWhere((item) => item.eventId?.trim() == normalized);
  }

  void clear() => _items.clear();
}

class DeliveryDeduplicator {
  final int capacity;
  final LinkedHashSet<String> _seen = LinkedHashSet<String>();

  DeliveryDeduplicator({this.capacity = 256});

  bool remember(String? deliveryKey) {
    final normalized = deliveryKey?.trim() ?? '';
    if (normalized.isEmpty) return true;
    if (!_seen.add(normalized)) return false;
    if (_seen.length > capacity) _seen.remove(_seen.first);
    return true;
  }
}

class ReconnectVoiceFallback {
  final Uint8List audio;
  final String? signalId;

  ReconnectVoiceFallback({required Uint8List audio, this.signalId})
      : audio = Uint8List.fromList(audio);
}

Map<String, dynamic>? mutedPlaybackReceipt(PendingAudio metadata) {
  final traceId = metadata.traceId?.trim();
  if (traceId == null || traceId.isEmpty) return null;
  return {
    'type': 'voice_playback',
    'traceId': traceId,
    'state': 'skipped',
  };
}

/// 播放终态到 playback_result 实报态的映射：播完=completed、停播=
/// interrupted、被顶替或静音=skipped、失败=failed；started 非终态不报。
String? playbackResultState(String status) => switch (status) {
      'ended' || 'completed' => 'completed',
      'interrupted' => 'interrupted',
      'blocked' => 'skipped',
      'failed' => 'failed',
      _ => null,
    };

/// 静音/顶替跳过时的 playback_result 实报：仅当下发带 deliveryKey 才生成，
/// 旧下发路径不发（向后兼容）。
Map<String, dynamic>? playbackResultReceipt(PendingAudio metadata,
    {String? reason}) {
  final deliveryKey = metadata.deliveryKey?.trim();
  if (deliveryKey == null || deliveryKey.isEmpty) return null;
  final normalizedReason = reason?.trim() ?? '';
  return {
    'type': 'playback_result',
    'deliveryKey': deliveryKey,
    'state': 'skipped',
    if (normalizedReason.isNotEmpty) 'reason': normalizedReason,
  };
}

/// 自打断疑似判定（纯函数）：抢断后的话轮转写为空，或长度不足
/// shortTranscriptChars 且过半字符落在刚播文本里，即视为回声。
bool looksLikeSelfInterrupt({
  required String transcript,
  required String playedText,
  int shortTranscriptChars = 4,
  double minOverlap = 0.5,
}) {
  final normalized = transcript.trim();
  if (normalized.isEmpty) return true;
  if (normalized.length >= shortTranscriptChars) return false;
  return textOverlapRatio(normalized, playedText) >= minOverlap;
}

/// 字符重叠率：转写中有多少字符出现在刚播文本里（按字符集合去重）。
double textOverlapRatio(String transcript, String playedText) {
  final characters = transcript.trim().runes.toSet();
  if (characters.isEmpty) return 0;
  final played = playedText.trim().runes.toSet();
  final hits = characters.where(played.contains).length;
  return hits / characters.length;
}

bool isRetractedMatchReaction(String? eventId, Set<String> retractedEventIds) {
  final normalized = eventId?.trim() ?? '';
  return normalized.isNotEmpty && retractedEventIds.contains(normalized);
}

String? matchEventDeliveryKey(Map<String, dynamic>? event) {
  final eventId = event?['id']?.toString().trim() ?? '';
  if (eventId.isEmpty) return null;
  final revision = event?['factRevision']?.toString() ?? '0';
  final status = event?['factStatus']?.toString() ?? '';
  return '$eventId:$revision:$status';
}

Map<String, dynamic>? _map(dynamic value) {
  if (value is Map<String, dynamic>) return value;
  if (value is Map) return value.cast<String, dynamic>();
  return null;
}
