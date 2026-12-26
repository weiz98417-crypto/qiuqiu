import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';
import 'package:flutter/foundation.dart' show debugPrint, kIsWeb, kReleaseMode;
import 'package:flutter/material.dart';
import 'package:lottie/lottie.dart';
import 'package:vibration/vibration.dart';

export '../services/match_view_data.dart';

import '../services/audio_player.dart';
import '../services/idle_tier_picker.dart';
import '../services/lipsync_health_reporter.dart';
import '../services/preferences_service.dart';
import '../services/recorder_stub.dart';
import '../services/session_service.dart';
import '../services/session_execution.dart';
import '../services/match_session_controller.dart';
import '../services/match_view_data.dart';
import '../services/journal_service.dart';
import '../services/moments_service.dart';
import '../services/match_overview_service.dart';
import '../services/portrait_service.dart';
import '../services/reply_reason.dart';
import '../services/threads_service.dart';
import '../services/streaming_transcription.dart';
import '../services/turn_detector.dart';
import '../services/wake_engine.dart';
import '../services/wake_service.dart';
import '../services/websocket_service.dart';
import '../theme/app_theme.dart';
import '../widgets/live2d_view.dart';
import '../widgets/match_actions_menu.dart';
import '../widgets/mobile_theme_canvas.dart';
import '../widgets/reply_subtitle_card.dart';
import 'match_dock.dart';
import '../widgets/connection_mark.dart';
import 'match_lobby.dart';
import 'journal_screen.dart';
import 'portrait_screen.dart';
import 'reply_display.dart';
import 'settings_screen.dart';

class MatchScreen extends StatefulWidget {
  final String? matchId;
  final VoidCallback? onExit;
  final bool autoEnter;
  final MatchViewData? initialMatch;

  const MatchScreen({
    super.key,
    this.matchId,
    this.onExit,
    this.autoEnter = false,
    this.initialMatch,
  });

  @override
  State<MatchScreen> createState() => _MatchScreenState();
}

class _MatchScreenState extends State<MatchScreen> {
  static const _configuredSocketUrl = String.fromEnvironment('QIUQIU_WS_URL');

  final WebSocketService _socket = WebSocketService();
  final LipSyncHealthReporter _lipSyncHealth = LipSyncHealthReporter();
  final AudioPlayerService _audio = AudioPlayerService();
  final PreferencesService _preferences = PreferencesService();
  final SessionService _sessions = SessionService();
  final MatchOverviewService _overviewService = MatchOverviewService();
  late final MatchSessionController _sessionController;
  late final SessionExecution _sessionExecution;
  final VADService _vad = VADService();
  // 远程轮次模型插槽（voice-turn-detection 决策 c）：提前问经既有 WS
  // turn_query 上行、turn_result 下行回填，挂入 VAD 判定链的 model 阶段。
  late final RemoteTurnModel _remoteTurn;
  final StreamingTranscription _streamingTranscription =
      StreamingTranscription();
  final TextEditingController _textController = TextEditingController();
  final GlobalKey<Live2dViewState> _live2dKey = GlobalKey<Live2dViewState>();
  final List<StreamSubscription<dynamic>> _subscriptions = [];
  final IdleTierPicker _idlePicker = IdleTierPicker();
  late final Future<void> _profileLoad;
  late final MatchConnectionConfig _connectionConfig;
  MatchOverviewData _overview = const MatchOverviewData();
  bool _overviewLoading = true;
  String? _overviewError;

  UserProfile _profile = const UserProfile(
    nickname: '',
    favoriteTeam: '利物浦',
    talkativeness: 'normal',
  );
  bool _sessionRefreshScheduled = false;
  bool _sessionRefreshDirty = false;
  bool _textMode = false;
  bool _isHoldingToTalk = false;
  String _userId = '';
  int _signalSequence = 0;
  Timer? _idleTicker;
  Timer? _clockTicker;
  String _deviceId = '';
  SocketStatus _lastSocketStatus = SocketStatus.connecting;

  /// 唤醒词服务（wake-word-kws 10.3）：设置开启且平台支持时实例化。
  /// 麦克风与 VAD 互斥——空闲态 KWS 持麦监听「你好球球」，VAD 收音即挂起，
  /// VAD 停麦恢复；唤醒→与麦克风同路的 freeTalk 会话起路径。
  WakeService? _wake;

  /// 唤醒打开的会话：用户一直不说话的回静默兜底（proposal「无后续语音
  /// 超时回静默」）；首句出口或会话结束即解除。
  Timer? _wakeConversationTimer;
  bool _wakeOpenSession = false;

  bool get _continuousEnabled => _profile.continuousConversation;
  bool get _insideMatch =>
      _sessionController.state.presence == MatchSessionPresence.active;
  bool get _allowPop =>
      _sessionController.state.presence == MatchSessionPresence.left;

  MatchSessionPhase get _phase => _sessionController.state.phase;

  bool get _firstMeetingCompleted =>
      _sessionController.state.firstMeetingCompleted;

  String get _expression => _sessionController.state.expression;

  String? get _motion => _sessionController.state.motion;

  /// live2d-engine-swap 6.3: true while the active presentation comes from an
  /// acts row carrying the holdLastFrame slot; the rendering surfaces freeze
  /// the motion's last frame until the ReturnMode decay (which drops
  /// activePresentation, so the flag falls back to false) or the next apply.
  bool get _holdLastFrame => _activePresentation?.holdLastFrame ?? false;
  Duration get _presentationHold => _activePresentation?.hold ?? Duration.zero;

  String? get _notice => _sessionController.state.notice;

  String get _qiuqiuLine => _sessionController.state.replyText;
  String? get _replyReason => _sessionController.state.replyReason;
  String get _qiuqiuDetail => _sessionController.state.replyDetail;
  String get _userLine => _sessionController.state.userText;
  bool get _forceSubtitleFallback => _sessionController.state.subtitleFallback;
  MatchViewData get _match => _sessionController.state.match;
  CompanionPresentation? get _activePresentation =>
      _sessionController.state.activePresentation;

  SocketStatus get _socketStatus => SocketStatus.values.firstWhere(
        (status) => status.name == _sessionController.state.transportStatus,
        orElse: () => SocketStatus.connecting,
      );

  String _nextSignalId() {
    _signalSequence += 1;
    return 'turn_${_userId}_${DateTime.now().microsecondsSinceEpoch}_$_signalSequence';
  }

  @override
  void initState() {
    super.initState();
    // release 构建缺失显式配置时不得静默使用 dev 兜底（'test' 比赛 /
    // 模拟器回环地址）——解析结果缺失则整个页面进入错误空态。
    _connectionConfig = resolveMatchConnectionConfig(
      requestedMatchId: widget.matchId,
      configuredSocketUrl: _configuredSocketUrl,
      isWeb: kIsWeb,
      pageUri: kIsWeb ? Uri.base : null,
      releaseMode: kReleaseMode,
    );
    _sessionController = MatchSessionController(
      initialMatch: widget.initialMatch ?? const MatchViewData(),
    );
    _sessionExecution = SessionExecution(
      controller: _sessionController,
      ports: SessionExecutionPorts(
        send: _socket.send,
        afterDisplay: (send) =>
            WidgetsBinding.instance.addPostFrameCallback((_) => send()),
        play: (audio, metadata, cancellation) async {
          if (!mounted || cancellation.isCancelled) return;
          final spoken = metadata.spokenText?.trim() ?? '';
          final words = metadata.wordTimestamps ?? const <Map<String, dynamic>>[];
          if (spoken.isNotEmpty || words.isNotEmpty) {
            _live2dKey.currentState?.queueLipSyncWords(spoken, words);
          }
          _live2dKey.currentState
              ?.queueLipSyncAudio(audio, mime: metadata.mime);
          await _audio.playEncoded(
            audio,
            mime: metadata.mime,
            traceId: metadata.traceId,
            deliveryKey: metadata.deliveryKey,
            cancellation: cancellation,
          );
        },
        pause: () async {
          _vad.notifyPlaybackEnded();
          _live2dKey.currentState?.stopLipSync();
          await _audio.pause();
        },
        startCapture: (pushToTalk, cancellation) async {
          await _wake?.notifySessionStarted();
          if (mounted && !cancellation.isCancelled) {
            await _vad.startListening(
                pushToTalk ? VADMode.pushToTalk : VADMode.freeTalk);
          }
        },
        stopCapture: _vad.stopListening,
        startTranscription: _startStreamingCapture,
        cancelTranscription: () =>
            _streamingTranscription.cancelActive(_socket.send),
        discardTranscriptions: () =>
            _streamingTranscription.cancelAll(_socket.send),
        persistFirstMeeting: _preferences.markFirstMeetingCompleted,
        openTextMode: () {
          if (mounted) setState(() => _textMode = true);
        },
        reconnect: _reconnectWithFreshSession,
        sendFallback: (fallback) => _submitLegacyVoice(
          fallback.audio,
          queueIfOffline: false,
          signalId: fallback.signalId,
        ),
        release: () async {
          Future<void> release(FutureOr<void> Function() action) async {
            try {
              await action();
            } catch (_) {}
          }

          for (final subscription in _subscriptions) {
            await release(subscription.cancel);
          }
          await release(() => _streamingTranscription.cancelAll(_socket.send));
          await release(_remoteTurn.dispose);
          await release(_vad.dispose);
          await release(() async => _wake?.dispose());
          await release(_audio.dispose);
          await release(_socket.dispose);
        },
      ),
    );
    // 远程轮次模型：发送器绑既有 WS，插槽挂入 VAD 判定链（null 结果/断线
    // 时插槽自动下探静默档，无需独立开关）。
    _remoteTurn = RemoteTurnModel(send: _socket.send);
    _vad.attachTurnModel(_remoteTurn.call);
    _sessionController.addListener(_onSessionStateChanged);
    // 表演映射单一源（ADR-0007）：相位行从 presentation-map.json 解析。
    unawaited(_sessionController.ensurePresentationMapLoaded());
    _bindServices();
    if (!_connectionConfig.isMissing) {
      unawaited(_loadMatchOverview());
      _profileLoad = _initialize();
      unawaited(_profileLoad);
    }
    _clockTicker = Timer.periodic(const Duration(milliseconds: 250), (_) {
      if (!mounted) return;
      _sessionController.tickClock(DateTime.now().toUtc());
    });
    _idleTicker = Timer.periodic(const Duration(seconds: 30), (_) {
      _repickIdleMotion();
    });
  }

  void _bindServices() {
    _socket.setRefreshTokenCallback(_refreshSessionToken);
    _subscriptions.addAll([
      _sessions.onLogout.listen((_) {
        _rejectAuthentication();
        _socket.invalidateAuthentication();
      }),
      _socket.onMessage.listen(_handleSocketMessage),
      _socket.onBinary.listen(_handleAudioBytes),
      _socket.statusStream.listen(_handleSocketStatus),
      _vad.events.listen(_handleVadEvent),
      _vad.audioChunks.listen(_handleAudioChunk),
      _vad.inputDevices.listen(_handleAudioInputDevices),
      _audio.stateStream.listen(_handleAudioState),
    ]);
  }

  void _handleAudioInputDevices(List<AudioInputDevice> devices) {
    if (!mounted) return;
    _sessionController.setAudioInputs(
      devices
          .map((device) =>
              AudioInputViewData(id: device.id, label: device.label))
          .toList(growable: false),
      selectedId: _vad.selectedInputDeviceId,
      activeId: _vad.activeInputDeviceId,
    );
  }

  String get _audioInputLabel => _sessionController.audioInputLabel;
  String get _selectedAudioInputId =>
      _sessionController.state.selectedAudioInputId;

  String _socketUrl() => _connectionConfig.socketUrl;

  Future<void> _loadMatchOverview() async {
    try {
      final overview = await _overviewService.fetch(
        baseUrl: normalizeAPIBaseURL(_socketUrl()),
        matchId: _connectionConfig.matchId,
      );
      if (!mounted) return;
      setState(() {
        _overview = overview;
        _overviewLoading = false;
        _overviewError = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _overviewLoading = false;
        _overviewError = error.toString();
      });
    }
  }

  /// duplex_playback_capture 同步（voice-duplex）：设置页开关落到控制器
  /// 与 VAD 两侧；自动降级后在此重新打开即可恢复抢话。
  void _applyDuplexPlaybackCapture(UserProfile profile) {
    _sessionController.setDuplexPlaybackCapture(profile.duplexPlaybackCapture);
    _vad.setPlaybackCaptureEnabled(profile.duplexPlaybackCapture);
  }

  /// 唤醒词开关同步（wake-word-kws 10.3）：设置页开关（默认关）落到
  /// WakeService；web/不支持平台一律不开（web 排除，iOS 留配置位）。
  Future<void> _syncWakeService(UserProfile profile) async {
    if (!_sessionExecution.captureAllowed ||
        kIsWeb ||
        !isWakePlatformSupported ||
        !profile.wakeWordEnabled) {
      await _wake?.setEnabled(false);
      return;
    }
    final wake = _wake ??= WakeService(engineFactory: createDefaultKwsEngine);
    wake.onWake = _handleWake;
    await wake.setEnabled(true);
    if (_vad.isListening) {
      // 进入页面时语音会话已在跑：KWS 落地即挂起。
      await wake.notifySessionStarted();
    }
    if (wake.phase == WakePhase.armed) {
      await _maybeShowWakeIntro();
    }
  }

  /// 首启一句话引导（proposal opt-in 纪律）：首次 armed 只提示一次。
  Future<void> _maybeShowWakeIntro() async {
    if (await _preferences.hasShownWakeIntro()) return;
    await _preferences.markWakeIntroShown();
    if (!mounted) return;
    _sessionController.setNotice(
      '喊「你好球球」就能叫醒我；麦克风只在页面前台监听，音频不保存。',
    );
  }

  /// 唤醒命中：presentation events 表 wake 行（ADR-0007 单一源，球球抬头
  /// 看你）→ 先让 KWS 放麦 → 走与麦克风按钮同一条 freeTalk 会话起路径
  /// （asr_start 既有链路），8s 无后续语音回静默（复用静默兜底语义）。
  Future<void> _handleWake(KwsHit hit) async {
    if (!mounted || !_insideMatch) return;
    final performance =
        (await loadPresentationMap()).eventFor(PresentationMap.wakeEventClass);
    if (performance != null) {
      _sessionController.setExpression(performance.$1);
      _sessionController.setMotion(performance.$2);
    }
    // 先还麦克风（挂起 KWS）再起会话：两端Android 不得双持收音。
    await _wake?.notifySessionStarted();
    if (!mounted) return;
    await _sessionExecution.startCapture();
    _wakeOpenSession = true;
    _wakeConversationTimer?.cancel();
    _wakeConversationTimer = Timer(const Duration(seconds: 8), () {
      if (!mounted || !_wakeOpenSession) return;
      _wakeOpenSession = false;
      if (_vad.isListening) {
        // 无后续语音：停麦回静默；VAD idle 事件会把 KWS 恢复回 armed。
        _sessionExecution.stopCapture();
      }
    });
  }

  Future<void> _initialize() async {
    final profile = await _preferences.load();
    final deviceId = await _preferences.loadOrCreateAnonymousUserId();
    _deviceId = deviceId;
    final firstMeetingCompleted = await _preferences.hasCompletedFirstMeeting();
    await _audio.setMuted(!profile.soundEnabled);
    if (!mounted) return;
    _applyDuplexPlaybackCapture(profile);
    await _syncWakeService(profile);
    if (!mounted) return;
    setState(() {
      _profile = profile;
    });
    _sessionController.setFirstMeetingCompleted(firstMeetingCompleted);
    try {
      final session = await _sessions.ensureSession(
        baseUrl: normalizeAPIBaseURL(_socketUrl()),
        deviceId: deviceId,
      );
      if (!mounted) return;
      setState(() {
        _userId = session.userId;
        _pendingAccessToken = session.accessToken;
      });
      unawaited(_loadOpenThreads());
      _socket.connect(_socketUrl(), token: session.accessToken);
    } on SessionException catch (error) {
      if (error.statusCode != 409) {
        if (!mounted) return;
        _sessionController.initializationFailed();
        return;
      }
      // 后端 409 ErrIdentityUnavailable：隐私删除/映射过期——如实重置后
      // 以全新匿名身份开始一次（不重试旧身份、不降级）。
      final token = await _restartAsNewIdentity();
      if (!mounted) return;
      if (token == null) {
        _sessionController.initializationFailed();
        return;
      }
      _socket.connect(_socketUrl(), token: token);
    } catch (_) {
      if (!mounted) return;
      _sessionController.initializationFailed();
    }
  }

  /// 409 ErrIdentityUnavailable（隐私删除/映射过期）：清除本地 deviceId，
  /// 生成全新匿名身份后重建一次会话；再次失败则交回初始化失败路径。
  Future<String?> _restartAsNewIdentity() async {
    await _preferences.resetAnonymousIdentity();
    final freshDeviceId = await _preferences.loadOrCreateAnonymousUserId();
    if (!mounted) return null;
    setState(() {
      _deviceId = freshDeviceId;
    });
    try {
      final session = await _sessions.ensureSession(
        baseUrl: normalizeAPIBaseURL(_socketUrl()),
        deviceId: freshDeviceId,
      );
      if (mounted) {
        setState(() {
          _userId = session.userId;
        });
      }
      return session.accessToken;
    } on SessionException catch (error) {
      if (error.statusCode == 401 ||
          error.statusCode == 403 ||
          error.statusCode == 409) {
        return null;
      }
      throw SessionRefreshUnavailable(error);
    } catch (error) {
      throw SessionRefreshUnavailable(error);
    }
  }

  Future<String?> _refreshSessionToken() async {
    if (_deviceId.isEmpty) return null;
    try {
      final session = await _sessions.ensureSession(
        baseUrl: normalizeAPIBaseURL(_socketUrl()),
        deviceId: _deviceId,
      );
      if (mounted) {
        setState(() {
          _userId = session.userId;
        });
      }
      return session.accessToken;
    } on SessionException catch (error) {
      if (error.statusCode == 409) return _restartAsNewIdentity();
      if (error.statusCode == 401 || error.statusCode == 403) return null;
      throw SessionRefreshUnavailable(error);
    } catch (error) {
      throw SessionRefreshUnavailable(error);
    }
  }

  void _handleSocketStatus(SocketStatus status) {
    if (!mounted) return;
    if (status != SocketStatus.connected) {
      _sessionExecution.connectionLost();
      for (final fallback in _streamingTranscription.cancelAll(_socket.send)) {
        _sessionController.queueReconnectVoiceFallback(
          ReconnectVoiceFallback(
            audio: fallback.audio,
            signalId: fallback.signalId,
          ),
        );
      }
    }
    _sessionController.dispatch(SocketSessionEvent(
      connected: status == SocketStatus.connected,
      failed: status == SocketStatus.failed,
    ));
    _runSessionCommands();
    if (status == SocketStatus.connected) {
      if (_sessionExecution.restoreAuthentication()) {
        unawaited(_syncWakeService(_profile));
        if (_insideMatch && _continuousEnabled) {
          unawaited(_sessionExecution.startCapture());
        }
      }
      if (widget.autoEnter && !_insideMatch) {
        unawaited(_enterMatch());
      }
      // 重连后补一次概览拉取（幂等 GET、非轮询）：WS 快照仍是实时比分
      // 的主通道，这里只把断线期间错过的状态再同步一次。
      if (shouldRefetchMatchOverview(
        status: status,
        previousStatus: _lastSocketStatus,
      )) {
        unawaited(_loadMatchOverview());
      }
    }
    _lastSocketStatus = status;
  }

  void _rejectAuthentication() {
    _wakeOpenSession = false;
    _wakeConversationTimer?.cancel();
    unawaited(_wake?.setEnabled(false));
    _sessionExecution.rejectAuthentication();
  }

  void _handleSocketMessage(Map<String, dynamic> message) {
    if (!mounted) return;
    final type = message['type'] as String? ?? '';
    switch (type) {
      case 'auth_invalid':
        _rejectAuthentication();
        break;
      case 'transcript_partial':
      case 'transcript_final':
      case 'transcript_error':
        _handleTranscriptMessage(message);
        break;
      case 'turn_result':
        // 轮次检测结论回填（voice-turn-detection 决策 c）：isComplete 可为
        // null（服务端未配置 sidecar/转发失败），插槽按未决下探静默档。
        _remoteTurn.acceptResult(
          utteranceId: message['utteranceId'] as String? ?? '',
          queryId: message['queryId'] is String
              ? message['queryId'] as String
              : null,
          isComplete: message['isComplete'] is bool
              ? message['isComplete'] as bool
              : null,
        );
        break;
      case 'match_snapshot':
        final snapshot = _map(message['data']);
        if (snapshot != null) {
          _overview = _overview.withSnapshot(snapshot);
          _sessionController.dispatch(
            MatchSnapshotSessionEvent(snapshot, DateTime.now().toUtc()),
          );
        }
        break;
      case 'match_clock':
        final clock = MatchClockViewData.tryParse(_map(message['data']));
        if (clock != null) {
          _sessionController.dispatch(MatchClockSessionEvent(
            _map(message['data'])!,
            DateTime.now().toUtc(),
          ));
        }
        break;
      case 'match_event':
        final event = _map(message['data']);
        final snapshot = _map(message['snapshot']);
        if (snapshot != null) _overview = _overview.withSnapshot(snapshot);
        final deliveryKey =
            message['deliveryKey']?.toString() ?? matchEventDeliveryKey(event);
        _sessionController.dispatch(MatchEventProjectionSessionEvent(
          event: event,
          snapshot: snapshot,
          deliveryKey: deliveryKey,
          now: DateTime.now().toUtc(),
        ));
        if (event != null) {
          _vibrateForMatchEvent(event['eventType']?.toString());
          _sessionController.dispatch(MatchFactSessionEvent(
            event['factId']?.toString() ?? event['id']?.toString() ?? '',
            _integer(event['factRevision']) ?? 0,
          ));
        }
        break;
      case 'match_fact_retracted':
        _handleMatchFactRetracted(message);
        break;
      case 'presentation':
        final presentation = CompanionPresentation.fromReplyData({
          'presentation': _map(message['data']),
        });
        if (presentation != null) {
          _idlePicker.updateAffect(
            valence: presentation.valence,
            arousal: presentation.arousal,
          );
          _sessionController.receivePresentation(
            presentation: presentation,
            source: message['source']?.toString(),
            eventId: message['eventId']?.toString(),
            deliveryKey: message['deliveryKey']?.toString(),
          );
          _runSessionCommands();
        }
        break;
      case 'event':
        _handleLegacyEvent(message);
        break;
      case 'voice_audio':
        final rawTimestamps = message['wordTimestamps'];
        final wordTimestamps = rawTimestamps is List
            ? rawTimestamps
                .whereType<Map>()
                .map((item) => item.cast<String, dynamic>())
                .toList(growable: false)
            : null;
        _sessionController.queueAudioMetadata(
            PendingAudio(
              mime: message['mime'] as String? ?? 'audio/wav',
              traceId: message['traceId'] as String?,
              eventId: message['eventId']?.toString(),
              deliveryKey: message['deliveryKey']?.toString(),
              sentenceIndex: _integer(message['sentenceIndex']),
              byteLength: _integer(message['byteLength']),
              backchannelText: message['text']?.toString(),
              spokenText: message['spokenText']?.toString(),
              wordTimestamps: wordTimestamps,
            ),
            source: message['source']?.toString());
        break;
      case 'voice_status':
        _handleVoiceStatus(message);
        break;
      case 'first_meeting_status':
        _handleFirstMeetingStatus(message);
        break;
      case 'interrupt':
        _sessionController.serverInterrupted();
        _runSessionCommands();
        break;
      case 'reconnecting':
        _sessionController.setNotice('正在回到比赛现场…');
        break;
    }
  }

  void _handleLegacyEvent(Map<String, dynamic> message) {
    final eventType = message['event'] as String? ?? '';
    final data = _map(message['data']);
    if (eventType == 'qiuqiu_reply') {
      final reply = data?['text'] as String? ?? '';
      final source = data?['source']?.toString();
      final eventId = data?['eventId']?.toString();
      final traceId = data?['traceId'] as String?;
      final presentation = CompanionPresentation.fromReplyData(data);
      final trimmed = reply.trim();
      if (trimmed.isEmpty && presentation == null) return;
      if (presentation != null) {
        _idlePicker.updateAffect(
          valence: presentation.valence,
          arousal: presentation.arousal,
        );
      }
      if (trimmed.isEmpty) {
        // 会话开场 hello（后端 delivery.go 的 Text:"" + presentation）：
        // 只上表演并走保持期，不进对话流。
        _sessionController.receivePresentation(
          // 上方已保证二者不同时为空，此处非空。
          presentation: presentation!,
          source: source,
          eventId: eventId,
          deliveryKey: data?['deliveryKey']?.toString(),
        );
        _runSessionCommands();
        return;
      }
      final parts = splitReplyForDisplay(trimmed);
      // 主动回合理由(memory-surfacing 1.6):服务端 reason.codes → 用户话术。
      final reasonLine = replyReasonLine(
        (data?['reason'] as Map<String, dynamic>?)?['codes'] as List<dynamic>?,
      );
      _sessionController.receiveReply(
        text: parts.$1,
        detail: parts.$2,
        source: source,
        eventId: eventId,
        deliveryKey: data?['deliveryKey']?.toString(),
        traceId: traceId,
        presentation: presentation,
        reason: reasonLine,
      );
      _runSessionCommands();
      return;
    }

    _sessionController.dispatch(LegacyMatchSessionEvent(
      score: data?['score'] is String ? data!['score'] as String : null,
      minute: data?['minute'],
    ));
    _vibrateForMatchEvent(eventType);
    if (eventType == 'match_end') {
      // 全场结束走相位表 match_end 行（一次性 happy/wave 告别）。
      _sessionController.applyMatchEnd();
    }
  }

  void _vibrateForMatchEvent(String? eventType) {
    if (!kIsWeb &&
        (eventType == 'goal' ||
            eventType == 'penalty' ||
            eventType == 'red_card')) {
      unawaited(Vibration.vibrate(duration: 90));
    }
  }

  void _handleMatchFactRetracted(Map<String, dynamic> message) {
    final data = _map(message['data']);
    final eventIds = [
      data?['eventId']?.toString(),
      data?['factId']?.toString(),
    ]
        .whereType<String>()
        .map((value) => value.trim())
        .where((value) => value.isNotEmpty)
        .toSet();
    if (eventIds.isEmpty) return;
    final factId = data?['factId']?.toString().trim() ?? '';
    if (factId.isNotEmpty) {
      _sessionController.dispatch(MatchFactSessionEvent(
        factId,
        _integer(data?['factRevision']) ??
            (_sessionController.state.factRevisions[factId] ?? 0),
        retracted: true,
        relatedIds: eventIds,
        continuousEnabled: _continuousEnabled,
      ));
      _runSessionCommands();
    }
  }

  void _handleVoiceStatus(Map<String, dynamic> message) {
    final state = message['state'] as String? ?? '';
    _sessionController.handleVoiceStatus(
      state,
      continuousEnabled: _continuousEnabled,
    );
    _runSessionCommands();
  }

  void _handleFirstMeetingStatus(Map<String, dynamic> message) {
    final state = message['state'] as String? ?? '';
    _sessionController.firstMeetingStatus(
      state,
      continuousEnabled: _continuousEnabled,
    );
    _runSessionCommands();
  }

  void _handleAudioBytes(Uint8List audioBytes) {
    _sessionController.consumeAudio(
      audioBytes,
      soundEnabled: _profile.soundEnabled,
      continuousEnabled: _continuousEnabled,
    );
    _runSessionCommands();
  }

  void _startStreamingCapture() {
    if (_userId.trim().isEmpty) return;
    final signalId = _nextSignalId();
    final utteranceId = 'utterance_$signalId';
    if (_streamingTranscription.startCapture(
      utteranceId: utteranceId,
      signalId: signalId,
      userId: _userId,
      send: _socket.send,
    )) {
      // 模型插槽绑定本话轮（voice-turn-detection 决策 c）：提前问与
      // turn_result 回填都挂这个 utteranceId，绑定即清上一话轮的在途状态。
      _remoteTurn.beginUtterance(utteranceId);
    }
  }

  void _handleAudioChunk(Uint8List audio) {
    if (!_sessionExecution.captureAllowed) return;
    _streamingTranscription.append(audio, _socket.send);
  }

  void _handleTranscriptMessage(Map<String, dynamic> message) {
    final update = _streamingTranscription.accept(message);
    if (update == null || !mounted) return;
    final activeUtteranceId = _streamingTranscription.activeUtteranceId;
    final anotherUtteranceIsBeingSpoken =
        _phase == MatchSessionPhase.userSpeaking &&
            activeUtteranceId != null &&
            activeUtteranceId != update.utteranceId;
    switch (update.kind) {
      case TranscriptUpdateKind.partialTranscript:
        // 模型插槽文本源（voice-turn-detection 决策 c）：提前问用最近一次
        // partial 文本；文本更新会作废插槽里未消费的旧结论。
        _remoteTurn.noteText(
          utteranceId: update.utteranceId,
          text: update.text,
        );
        _sessionController.transcriptPartial(
          update.text,
          anotherUtteranceActive: anotherUtteranceIsBeingSpoken,
        );
        break;
      case TranscriptUpdateKind.finalTranscript:
        _sessionController.transcriptFinal(
          update.text,
          userStillSpeaking: _phase == MatchSessionPhase.userSpeaking,
        );
        break;
      case TranscriptUpdateKind.recoverableError:
        _sessionController.transcriptRecoverableError(
          anotherUtteranceActive: anotherUtteranceIsBeingSpoken,
        );
        break;
      case TranscriptUpdateKind.fallback:
        final fallbackAudio = update.fallbackAudio;
        if (fallbackAudio != null && fallbackAudio.isNotEmpty) {
          _submitLegacyVoice(
            fallbackAudio,
            preserveCurrentCapture: _phase == MatchSessionPhase.userSpeaking,
            signalId: update.fallbackSignalId,
          );
        } else {
          _sessionController.transcriptFallbackUnavailable();
        }
        break;
    }
  }

  bool _submitLegacyVoice(
    Uint8List audio, {
    bool preserveCurrentCapture = false,
    bool queueIfOffline = true,
    String? signalId,
  }) {
    if (audio.isEmpty || !_sessionExecution.captureAllowed) return false;
    final turnSignalId = signalId ?? _nextSignalId();
    final sent = _socket.send({
      'type': 'user_speech',
      'userId': _userId,
      'signalId': turnSignalId,
      'text': '',
      'mode': 'voice',
      'audio': base64Encode(audio),
      'talkativeness': _profile.talkativeness,
    });
    _sessionController.voiceSubmitted(
      sent: sent,
      preserveCurrentCapture: preserveCurrentCapture,
    );
    if (!sent && queueIfOffline) {
      _sessionController.queueReconnectVoiceFallback(
        ReconnectVoiceFallback(audio: audio, signalId: turnSignalId),
      );
    }
    return sent;
  }

  void _handleVadEvent(VADEvent event) {
    if (!mounted) return;
    if (!_sessionExecution.captureAllowed) {
      _vad.drainAudio();
      return;
    }
    switch (event.state) {
      case VADState.listening:
        // 麦克风互斥（wake-word-kws 10.3）：VAD 收音起，KWS 挂起
        // （唤醒路径已在起会话前先让麦，这里幂等兜底）。
        unawaited(_wake?.notifySessionStarted());
        _sessionController.vadListening(
          hasPendingTranscript: _streamingTranscription.hasPendingFinal,
        );
        _runSessionCommands();
        break;
      case VADState.speaking:
        // 唤醒开的会话出了声：解除「无后续语音回静默」兜底，转常态会话。
        _wakeOpenSession = false;
        _wakeConversationTimer?.cancel();
        _wake?.notifyUserSpoke();
        _sessionController.vadSpeaking(
          continuousEnabled: _continuousEnabled,
        );
        _runSessionCommands();
        break;
      case VADState.sentenceEnd:
        final audio = _vad.drainAudio();
        final finish = _streamingTranscription.finish(audio, _socket.send);
        if (finish.streamed) {
          _sessionController.vadSentenceStreamed();
        } else if (finish.fallbackAudio case final fallbackAudio?) {
          _submitLegacyVoice(
            fallbackAudio,
            signalId: finish.fallbackSignalId,
          );
        }
        break;
      case VADState.idle:
        // VAD 停麦（stopListening 唯一发射点）：KWS 恢复空闲监听。
        _wakeOpenSession = false;
        _wakeConversationTimer?.cancel();
        unawaited(_wake?.notifySessionEnded());
        _sessionController.vadIdle();
        _runSessionCommands();
        break;
      case VADState.permissionDenied:
        _wakeOpenSession = false;
        _wakeConversationTimer?.cancel();
        unawaited(_wake?.notifySessionEnded());
        _sessionController.vadPermissionDenied();
        _runSessionCommands();
        break;
      case VADState.failure:
        _wakeOpenSession = false;
        _wakeConversationTimer?.cancel();
        unawaited(_wake?.notifySessionEnded());
        _sessionController.vadFailed();
        _runSessionCommands();
        break;
    }
  }

  void _handleAudioState(AudioState state) {
    if (!mounted) return;
    if (state.status == AudioPlaybackStatus.failed) {
      debugPrint('Audio playback failed: ${state.error}');
    }
    final current = _sessionExecution.handlePlayback(
      state.status.name,
      traceId: state.traceId,
      deliveryKey: state.deliveryKey,
      continuousEnabled: _continuousEnabled,
      error: state.error,
      cancellation: state.cancellation,
    );
    if (!current) return;
    // 播放起止回报给 VAD：抢断门以播放开始为 squash 窗锚点（voice-duplex）。
    if (state.status == AudioPlaybackStatus.started) {
      _vad.notifyPlaybackStarted();
    } else {
      _vad.notifyPlaybackEnded();
    }
    // Lip sync follows the platform audio playback lifecycle.
    final live2d = _live2dKey.currentState;
    if (live2d != null) {
      if (state.status == AudioPlaybackStatus.started) {
        live2d.startLipSync();
      } else {
        live2d.stopLipSync();
      }
    }
  }

  Future<void> _enterMatch() async {
    if (!_sessionController.beginEntry()) return;
    await _profileLoad;
    if (!mounted || _socketStatus != SocketStatus.connected) {
      _sessionController.cancelEntry();
      return;
    }
    _sessionController.entered();
    _sessionController.openSession(_userId);
    _runSessionCommands();
    if (!_firstMeetingCompleted) {
      final sent = _socket.send({
        'type': 'first_meeting',
        'userId': _userId,
        'nickname': _profile.nickname,
        'favoriteTeam': _profile.favoriteTeam,
      });
      _sessionController.firstMeetingRequested(
        sent: sent,
        continuousEnabled: _continuousEnabled,
      );
      _runSessionCommands();
      if (sent) return;
    } else if (_continuousEnabled) {
      await _sessionExecution.startCapture();
    }
  }

  Future<void> _leaveMatch({bool confirm = true}) async {
    final requiresConfirmation =
        _sessionController.leaveRequiresConfirmation(confirm);
    if (!mounted || !_sessionController.beginLeaving()) return;
    final leave =
        requiresConfirmation ? await showMatchExitDialog(context) : true;
    if (leave != true || !mounted) {
      _sessionController.cancelLeaving();
      return;
    }
    _sessionExecution.stopCapture();
    if (_sessionController.leavingActiveSession) {
      _socket.send({
        'type': 'session_closed',
        'userId': _userId,
        'reason': 'user_left',
      });
    }
    _sessionController.dispatch(const AudioQueueClearedSessionEvent());
    _runSessionCommands();
    await _sessionExecution.dispose();
    _sessionController.left();
    await _returnToCatalog();
  }

  Future<void> _returnToCatalog() async {
    if (!mounted) return;
    await WidgetsBinding.instance.endOfFrame;
    if (!mounted) return;
    if (widget.onExit != null) {
      widget.onExit!.call();
      if (!mounted) return;
      final navigator = Navigator.of(context);
      if (ModalRoute.of(context)?.isCurrent ?? false) {
        if (navigator.canPop()) {
          navigator.pop();
        } else {
          _sessionController.cancelLeaving();
        }
      }
      return;
    }
    Navigator.of(context).pop();
  }

  void _reconnect() {
    if (!_sessionController.beginManualReconnect()) return;
    _runSessionCommands();
  }

  void _onSessionStateChanged() {
    if (!mounted) return;
    _sessionRefreshDirty = true;
    if (_sessionRefreshScheduled) return;
    _sessionRefreshScheduled = true;
    void flushSessionRefresh(Duration _) {
      _sessionRefreshScheduled = false;
      if (!mounted) {
        _sessionRefreshDirty = false;
        return;
      }
      if (!_sessionRefreshDirty) return;
      _sessionRefreshDirty = false;
      setState(() {});
      if (_sessionRefreshDirty && mounted) {
        _sessionRefreshScheduled = true;
        WidgetsBinding.instance.addPostFrameCallback(flushSessionRefresh);
        WidgetsBinding.instance.scheduleFrame();
      }
    }

    WidgetsBinding.instance.addPostFrameCallback(flushSessionRefresh);
    WidgetsBinding.instance.scheduleFrame();
  }

  Future<void> _reconnectWithFreshSession() async {
    final token = await _refreshSessionToken();
    if (!mounted) return;
    if (token == null || token.isEmpty) {
      _sessionController.manualReconnectFailed();
      return;
    }
    _socket.connect(_socketUrl(), token: token);
  }

  Future<void> _switchMatch() async {
    if (!mounted ||
        _sessionController.state.presence == MatchSessionPresence.leaving) {
      return;
    }
    final confirmed = await showMatchSwitchDialog(context);
    if (confirmed == true) await _leaveMatch(confirm: false);
  }

  Future<void> _toggleContinuous() async {
    final enabled = !_continuousEnabled;
    final updated = _profile.copyWith(continuousConversation: enabled);
    setState(() {
      _profile = updated;
    });
    _sessionController.setNotice(
      enabled ? null : '连续对话已关闭，按住麦克风仍能说话。',
    );
    await _preferences.save(updated);
    if (enabled) {
      await _sessionExecution.startCapture();
    } else {
      _sessionExecution.stopCapture();
      await _audio.pause();
    }
  }

  Future<void> _startPushToTalk() async {
    if (_isHoldingToTalk) return;
    if (_continuousEnabled) {
      if (!_vad.isListening) {
        await _sessionExecution.startCapture();
      }
      return;
    }
    _isHoldingToTalk = true;
    await _sessionExecution.startCapture(pushToTalk: true);
    _vad.onSpeechDetected();
  }

  Future<void> _chooseAudioInput() async {
    late final List<AudioInputDevice> devices;
    try {
      devices = await _vad.refreshInputDevices();
    } catch (_) {
      if (!mounted) return;
      _sessionController.setNotice('无法读取麦克风列表，请检查浏览器权限。');
      return;
    }
    if (!mounted) return;
    _handleAudioInputDevices(devices);
    final selected = await showModalBottomSheet<String>(
      context: context,
      showDragHandle: true,
      builder: (sheetContext) => SafeArea(
        top: false,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxHeight: 420),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(
                  AppSpacing.md,
                  AppSpacing.xs,
                  AppSpacing.md,
                  AppSpacing.sm,
                ),
                child: Text(
                  '语音输入',
                  style: Theme.of(sheetContext).textTheme.titleLarge,
                ),
              ),
              Flexible(
                child: ListView.builder(
                  shrinkWrap: true,
                  itemCount: devices.length,
                  itemBuilder: (_, index) {
                    final device = devices[index];
                    final selected = device.id == _selectedAudioInputId;
                    return ListTile(
                      leading: Icon(
                        selected
                            ? Icons.radio_button_checked_rounded
                            : Icons.radio_button_unchecked_rounded,
                      ),
                      title: Text(
                        device.label,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                      ),
                      onTap: () => Navigator.pop(sheetContext, device.id),
                    );
                  },
                ),
              ),
            ],
          ),
        ),
      ),
    );
    if (selected == null || !mounted) return;
    final selectedDevice = devices.firstWhere(
      (device) => device.id == selected,
      orElse: () => const AudioInputDevice(
        id: '',
        label: '系统默认麦克风',
      ),
    );
    _streamingTranscription.cancelActive(_socket.send);
    await _vad.selectInputDevice(selected);
    if (_continuousEnabled && !_vad.isListening) {
      await _sessionExecution.startCapture();
    }
    if (!mounted) return;
    _sessionController.selectAudioInput(selected);
    _sessionController.setNotice('已切换到 ${selectedDevice.label}');
  }

  void _stopPushToTalk() {
    if (!_isHoldingToTalk) return;
    _isHoldingToTalk = false;
    _vad.onManualStop();
  }

  void _sendText() {
    final text = _textController.text.trim();
    if (text.isEmpty) return;
    final sent = _socket.send({
      'type': 'user_speech',
      'userId': _userId,
      'signalId': _nextSignalId(),
      'text': text,
      'mode': 'text',
      'audio': '',
      'talkativeness': _profile.talkativeness,
    });
    _sessionController.textSubmitted(text, sent: sent);
    _runSessionCommands();
    if (shouldClearTextInput(sent)) _textController.clear();
  }

  /// 话痨档位即时通道（settings_screen onTalkativenessChanged）：走
  /// set_talkativeness 即时就地生效并由后端持久化 + ack；断线时 send
  /// 静默 false，下一条 user_speech 仍内联携带兜底。
  void _sendTalkativeness(String tier) {
    _socket.send({'type': 'set_talkativeness', 'talkativeness': tier});
  }

  // 未完话题条(memory-surfacing 1.7):入座后拉一次;点击即把话题文本
  // 作为下一句话发出(走既有 user_speech 路径),失败静默隐藏。
  OpenThreadsService? _openThreadsService;
  String _pendingAccessToken = '';
  List<OpenThreadEntry> _openThreads = const [];
  bool _openThreadsLoaded = false;

  Future<void> _loadOpenThreads() async {
    if (_openThreadsLoaded || _deviceId.isEmpty) return;
    _openThreadsLoaded = true;
    try {
      final token = _pendingAccessToken;
      final service = _openThreadsService ??= OpenThreadsService();
      final threads = await service.fetch(
        baseUrl: normalizeAPIBaseURL(_socketUrl()),
        accessToken: token,
      );
      if (!mounted) return;
      setState(() => _openThreads = threads);
    } catch (_) {
      // 拉不到就隐藏话题条——不是错误面。
    }
  }

  void _continueOpenThread(OpenThreadEntry thread) {
    final text = thread.content.trim();
    if (text.isEmpty) return;
    final sent = _socket.send({
      'type': 'user_speech',
      'userId': _userId,
      'signalId': _nextSignalId(),
      'text': text,
      'mode': 'text',
      'audio': '',
      'talkativeness': _profile.talkativeness,
    });
    _sessionController.textSubmitted(text, sent: sent);
    _runSessionCommands();
    if (mounted) {
      setState(() => _openThreads = _openThreads
          .where((candidate) => candidate.id != thread.id)
          .toList(growable: false));
    }
  }

  /// 嘴型退化上报（快修 P1）：限频后走 lipsync_event 落服务端日志/观测，
  /// 断线时静默丢（下一集比赛重触发）。
  void _reportLipSyncDegraded(String reason) {
    if (_lipSyncHealth.shouldReport(reason)) {
      _socket.send({'type': 'lipsync_event', 'reason': reason});
    }
  }

  Future<void> _openSettings() async {
    final saved = await Navigator.push<UserProfile>(
      context,
      MaterialPageRoute(
        builder: (_) => SettingsScreen(
          initialProfile: _profile,
          onSave: _preferences.save,
          onTalkativenessChanged: _sendTalkativeness,
          onOpenPortrait: _deviceId.isEmpty ? null : _openPortrait,
          sessions: _sessions,
          baseUrl: normalizeAPIBaseURL(_socketUrl()),
          deviceId: _deviceId,
        ),
      ),
    );
    if (saved == null || !mounted) return;
    final continuousChanged =
        saved.continuousConversation != _profile.continuousConversation;
    setState(() => _profile = saved);
    _applyDuplexPlaybackCapture(saved);
    await _syncWakeService(saved);
    await _audio.setMuted(!saved.soundEnabled);
    if (_insideMatch && continuousChanged) {
      if (saved.continuousConversation) {
        await _sessionExecution.startCapture();
      } else {
        _sessionExecution.stopCapture();
      }
    }
  }

  /// 球球懂我 (C3): the portrait page talks to /api/me/portrait over the same
  /// session the match transport uses, so it works with or without a live
  /// match connection.
  /// 球友手记（teammate-journal）：阅读面（手记列表+赛季记忆册），与
  /// 球球懂我同一条 session（/api/me/journal），无比赛连接也可用。
  Future<void> _openJournal() async {
    await Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => JournalScreen(
          service: JournalService(
            baseUrl: normalizeAPIBaseURL(_socketUrl()),
            sessions: _sessions,
            deviceId: _deviceId,
          ),
        ),
      ),
    );
  }

  Future<void> _openPortrait() async {
    await Navigator.push(
      context,
      MaterialPageRoute(
        builder: (_) => PortraitScreen(
          service: PortraitService(
            baseUrl: normalizeAPIBaseURL(_socketUrl()),
            sessions: _sessions,
            deviceId: _deviceId,
          ),
          moments: SharedMomentsService(
            baseUrl: normalizeAPIBaseURL(_socketUrl()),
            sessions: _sessions,
            deviceId: _deviceId,
          ),
          onOpenJournal: _deviceId.isEmpty ? null : _openJournal,
        ),
      ),
    );
  }

  /// Quiet-stretch idle re-pick: maps the last received affect vector onto a
  /// tier and replays the tier's idle motion (hysteresis in IdleTierPicker).
  void _repickIdleMotion() {
    if (!mounted) return;
    final state = _sessionController.state;
    if (state.activePresentation != null ||
        state.phase != MatchSessionPhase.idle) {
      return;
    }
    final motion = _idlePicker.maybeRepick(DateTime.now().toUtc());
    if (motion == null || motion == state.motion) return;
    _sessionController.setMotion(motion);
  }

  void _runSessionCommands() => _sessionExecution.run();

  @override
  void dispose() {
    _idleTicker?.cancel();
    _clockTicker?.cancel();
    _wakeConversationTimer?.cancel();
    unawaited(_sessionExecution.dispose());
    _textController.dispose();
    _sessionController.removeListener(_onSessionStateChanged);
    _sessionController.dispose();
    _sessions.close();
    _overviewService.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (_connectionConfig.isMissing) {
      // release 构建缺配置：如实报错，绝不静默加入 dev 兜底地址上的比赛。
      return Scaffold(
        backgroundColor: AppColors.night,
        body: MissingMatchConfigView(detail: _connectionConfig.missingReason!),
      );
    }
    return PopScope<void>(
      canPop: _allowPop,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) unawaited(_leaveMatch(confirm: _insideMatch));
      },
      child: Scaffold(
        backgroundColor: AppColors.night,
        body: MobileThemeCanvas(
          backgroundAsset: 'assets/images/stadium-stage.png',
          overlayColor:
              _insideMatch ? const Color(0x0D070B12) : const Color(0x1F0B2E68),
          child: SafeArea(
            child: LayoutBuilder(
              builder: (context, constraints) {
                final content = _insideMatch
                    ? _LiveMatchExperience(
                        key: const ValueKey('live'),
                        live2dKey: _live2dKey,
                        match: _match,
                        expression: _expression,
                        motion: _motion,
                        holdLastFrame: _holdLastFrame,
                        presentationHold: _presentationHold,
                        isSpeaking: _phase == MatchSessionPhase.speaking,
                        phase: _phase,
                        socketStatus: _socketStatus,
                        continuousEnabled: _continuousEnabled,
                        subtitlesEnabled: shouldShowReplyText(
                          subtitlesEnabled: _profile.subtitlesEnabled,
                          playbackFallback: _forceSubtitleFallback,
                        ),
                        qiuqiuLine: _qiuqiuLine,
                        replyReason: _replyReason,
                        qiuqiuDetail: _qiuqiuDetail,
                        userLine: _userLine,
                        notice: _notice,
                        textMode: _textMode,
                        textController: _textController,
                        onToggleContinuous: _toggleContinuous,
                        audioInputLabel: _audioInputLabel,
                        onChooseAudioInput: _chooseAudioInput,
                        onOpenSettings: _openSettings,
                        onLipSyncDegraded: _reportLipSyncDegraded,
                        openThreadLabel: _openThreads.isEmpty
                            ? null
                            : _openThreads.first.displayLabel,
                        openThreadContent: _openThreads.isEmpty
                            ? null
                            : _openThreads.first.content,
                        onContinueThread: _openThreads.isEmpty
                            ? null
                            : () => _continueOpenThread(_openThreads.first),
                        onLeave: _leaveMatch,
                        onSwitchMatch: _switchMatch,
                        onReturnToCatalog: () => _leaveMatch(confirm: false),
                        onReconnect: _reconnect,
                        onOpenText: () => setState(() => _textMode = true),
                        onCloseText: () => setState(() => _textMode = false),
                        onSendText: _sendText,
                        onMicDown: _startPushToTalk,
                        onMicUp: _stopPushToTalk,
                      )
                    : MatchLobby(
                        key: const ValueKey('lobby'),
                        match: _match,
                        overview: _overview,
                        overviewLoading: _overviewLoading,
                        overviewError: _overviewError,
                        socketStatus: _socketStatus,
                        onEnter: _enterMatch,
                        onReconnect: _reconnect,
                        onOpenSettings: _openSettings,
                        onLeave: () => _leaveMatch(confirm: false),
                      );
                final isCompact = constraints.maxWidth <= 720;
                return Align(
                  alignment: Alignment.topCenter,
                  child: isCompact
                      ? SizedBox.expand(child: content)
                      : ConstrainedBox(
                          constraints: const BoxConstraints(maxWidth: 520),
                          child: content,
                        ),
                );
              },
            ),
          ),
        ),
      ),
    );
  }
}

class _LiveMatchExperience extends StatelessWidget {
  final GlobalKey<Live2dViewState> live2dKey;
  final MatchViewData match;
  final String expression;
  final String? motion;
  final bool holdLastFrame;
  final Duration presentationHold;
  final bool isSpeaking;
  final MatchSessionPhase phase;
  final SocketStatus socketStatus;
  final bool continuousEnabled;
  final bool subtitlesEnabled;
  final String qiuqiuLine;
  final String qiuqiuDetail;
  final String userLine;
  final String? notice;
  // 未完话题条(memory-surfacing 1.7):_MatchScreenState 拉取后传入。
  final String? openThreadLabel;
  final String? openThreadContent;
  final VoidCallback? onContinueThread;
  final bool textMode;
  final TextEditingController textController;
  final VoidCallback onToggleContinuous;
  final String audioInputLabel;
  final VoidCallback onChooseAudioInput;
  final VoidCallback onOpenSettings;
  final VoidCallback onLeave;
  final VoidCallback onSwitchMatch;
  final VoidCallback onReturnToCatalog;
  final VoidCallback onReconnect;
  final String? replyReason;
  final void Function(String reason)? onLipSyncDegraded;
  final VoidCallback onOpenText;
  final VoidCallback onCloseText;
  final VoidCallback onSendText;
  final Future<void> Function() onMicDown;
  final VoidCallback onMicUp;

  const _LiveMatchExperience({
    super.key,
    required this.live2dKey,
    required this.match,
    required this.expression,
    required this.motion,
    required this.holdLastFrame,
    required this.presentationHold,
    required this.isSpeaking,
    required this.phase,
    required this.socketStatus,
    required this.continuousEnabled,
    required this.subtitlesEnabled,
    required this.qiuqiuLine,
    this.replyReason,
    required this.qiuqiuDetail,
    required this.userLine,
    required this.notice,
    this.openThreadLabel,
    this.openThreadContent,
    this.onContinueThread,
    required this.textMode,
    required this.textController,
    required this.onToggleContinuous,
    required this.audioInputLabel,
    required this.onChooseAudioInput,
    required this.onOpenSettings,
    required this.onLeave,
    required this.onSwitchMatch,
    required this.onReturnToCatalog,
    required this.onReconnect,
    this.onLipSyncDegraded,
    required this.onOpenText,
    required this.onCloseText,
    required this.onSendText,
    required this.onMicDown,
    required this.onMicUp,
  });

  @override
  Widget build(BuildContext context) {
    final largeText = MediaQuery.textScalerOf(context).scale(16) > 22;
    return Stack(
      fit: StackFit.expand,
      children: [
        Column(
          children: [
            if (largeText)
              _HorizontalScoreBar(match: match)
            else
              const SizedBox.shrink(),
            Expanded(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (!largeText)
                    _ScoreRail(match: match, onOpenSettings: onOpenSettings),
                  Expanded(
                    child: Column(
                      children: [
                        Expanded(
                          child: _CharacterStage(
                            match: match,
                            live2dKey: live2dKey,
                            expression: expression,
                            motion: motion,
                            holdLastFrame: holdLastFrame,
                            presentationHold: presentationHold,
                            isSpeaking: isSpeaking,
                            socketStatus: socketStatus,
                            subtitlesEnabled: subtitlesEnabled,
                            qiuqiuLine: qiuqiuLine,
                            replyReason: replyReason,
                            qiuqiuDetail: qiuqiuDetail,
                            onLeave: onLeave,
                            onSwitchMatch: onSwitchMatch,
                            onReturnToCatalog: onReturnToCatalog,
                            onOpenSettings: onOpenSettings,
                            onReconnect: onReconnect,
                            onLipSyncDegraded: onLipSyncDegraded,
                          ),
                        ),
                        ConversationDock(
                          phase: phase,
                          continuousEnabled: continuousEnabled,
                          userLine: userLine,
                          notice: notice,
                          openThreadLabel: openThreadLabel,
                          openThreadContent: openThreadContent,
                          onContinueThread: onContinueThread,
                          textMode: textMode,
                          textController: textController,
                          onToggleContinuous: onToggleContinuous,
                          audioInputLabel: audioInputLabel,
                          onChooseAudioInput: onChooseAudioInput,
                          onOpenSettings: onOpenSettings,
                          onOpenText: onOpenText,
                          onCloseText: onCloseText,
                          onSendText: onSendText,
                          onMicDown: onMicDown,
                          onMicUp: onMicUp,
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ],
    );
  }
}

class _ScoreRail extends StatelessWidget {
  final MatchViewData match;
  final VoidCallback onOpenSettings;

  const _ScoreRail({required this.match, required this.onOpenSettings});

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: 76,
      child: ColoredBox(
        color: const Color(0xB30B2E68),
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: AppSpacing.md),
          child: Column(
            children: [
              Text(
                '${match.homeScore}\n—\n${match.awayScore}',
                textAlign: TextAlign.center,
                style: Theme.of(context).textTheme.displaySmall?.copyWith(
                  color: Colors.white,
                  height: 0.95,
                  fontFamily: AppFonts.scoreboard,
                  fontFeatures: const [FontFeature.tabularFigures()],
                ),
              ),
              const SizedBox(height: AppSpacing.lg),
              Expanded(
                child: RotatedBox(
                  quarterTurns: 1,
                  child: Text(
                    '${match.homeTeam} · ${match.awayTeam} · ${match.clock}',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: Theme.of(context).textTheme.labelMedium?.copyWith(
                          color: Colors.white,
                          letterSpacing: 1,
                          fontFamily: AppFonts.scoreboard,
                        ),
                  ),
                ),
              ),
              IconButton(
                tooltip: '陪看设置',
                onPressed: onOpenSettings,
                color: Colors.white,
                icon: const Icon(Icons.tune_rounded),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _HorizontalScoreBar extends StatelessWidget {
  final MatchViewData match;

  const _HorizontalScoreBar({required this.match});

  @override
  Widget build(BuildContext context) {
    return ColoredBox(
      color: const Color(0xB30B2E68),
      child: Padding(
        padding: const EdgeInsets.symmetric(
          horizontal: AppSpacing.md,
          vertical: AppSpacing.sm,
        ),
        child: Row(
          children: [
            Expanded(child: Text(match.homeTeam)),
            Text(
              '${match.homeScore} — ${match.awayScore}',
              style: Theme.of(context).textTheme.titleLarge?.copyWith(
                fontFamily: AppFonts.scoreboard,
                fontFeatures: const [FontFeature.tabularFigures()],
              ),
            ),
            Expanded(child: Text(match.awayTeam, textAlign: TextAlign.end)),
          ],
        ),
      ),
    );
  }
}

class _CharacterStage extends StatelessWidget {
  final GlobalKey<Live2dViewState> live2dKey;
  final MatchViewData match;
  final String expression;
  final String? motion;
  final bool holdLastFrame;
  final Duration presentationHold;
  final bool isSpeaking;
  final SocketStatus socketStatus;
  final bool subtitlesEnabled;
  final String qiuqiuLine;
  final String? replyReason;
  final String qiuqiuDetail;
  final VoidCallback onLeave;
  final VoidCallback onSwitchMatch;
  final VoidCallback onReturnToCatalog;
  final VoidCallback onOpenSettings;
  final VoidCallback onReconnect;
  final void Function(String reason)? onLipSyncDegraded;

  const _CharacterStage({
    required this.match,
    required this.live2dKey,
    required this.expression,
    required this.motion,
    required this.holdLastFrame,
    required this.presentationHold,
    required this.isSpeaking,
    required this.socketStatus,
    required this.subtitlesEnabled,
    required this.qiuqiuLine,
    required this.qiuqiuDetail,
    required this.onLeave,
    required this.onSwitchMatch,
    required this.onReturnToCatalog,
    required this.onOpenSettings,
    required this.onReconnect,
    this.onLipSyncDegraded,
    this.replyReason,
  });

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final subtitleMaxHeight =
            (constraints.maxHeight * 0.42).clamp(128.0, 240.0).toDouble();
        return Stack(
          fit: StackFit.expand,
          children: [
            Live2dView(
              key: live2dKey,
              expression: expression,
              isSpeaking: isSpeaking,
              motion: motion,
              holdLastFrame: holdLastFrame,
              presentationHold: presentationHold,
              onLipSyncDegraded: onLipSyncDegraded,
            ),
            // 进球爆屏：按事件 ID 边沿触发（每个新进球播一次，重建不重放）。
            Positioned.fill(
              child: IgnorePointer(
                child: _GoalBurstOverlay(
                    latestGoalEventId: match.latestGoalEventId),
              ),
            ),
            Positioned(
              top: AppSpacing.md,
              left: AppSpacing.md,
              right: AppSpacing.sm,
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(
                    child: _MatchStatusCarousel(
                      items: match.statusCarouselItems,
                      contentRevision: match.statusCarouselContentRevision,
                    ),
                  ),
                  const SizedBox(width: AppSpacing.xs),
                  ConnectionMark(status: socketStatus),
                  const SizedBox(width: AppSpacing.xs),
                  MatchActionsMenu(
                    onSelected: (action) => switch (action) {
                      MatchAction.switchMatch => onSwitchMatch(),
                      MatchAction.settings => onOpenSettings(),
                      MatchAction.leave => onLeave(),
                    },
                  ),
                ],
              ),
            ),
            if (match.liveLabel == '已结束')
              Positioned(
                top: 64,
                left: AppSpacing.md,
                child: FilledButton.icon(
                  onPressed: onReturnToCatalog,
                  icon: const Icon(Icons.list_alt_rounded),
                  label: const Text('比赛结束 · 返回比赛列表'),
                ),
              ),
            if (socketStatus == SocketStatus.failed)
              Positioned(
                top: 64,
                right: AppSpacing.md,
                child: FilledButton.icon(
                  onPressed: onReconnect,
                  icon: const Icon(Icons.refresh_rounded),
                  label: const Text('重新连接'),
                ),
              ),
            if (subtitlesEnabled)
              Positioned(
                left: AppSpacing.md,
                right: AppSpacing.sm,
                bottom: AppSpacing.md,
                child: ReplySubtitleCard(
                  primaryText: qiuqiuLine,
                  secondaryText: qiuqiuDetail,
                  maxHeight: subtitleMaxHeight,
                  reasonText: replyReason,
                ),
              ),
          ],
        );
      },
    );
  }
}

class _MatchStatusCarousel extends StatefulWidget {
  final List<String> items;
  final String contentRevision;

  const _MatchStatusCarousel({
    required this.items,
    required this.contentRevision,
  });

  @override
  State<_MatchStatusCarousel> createState() => _MatchStatusCarouselState();
}

class _MatchStatusCarouselState extends State<_MatchStatusCarousel>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller;
  Timer? _timer;
  int _index = 0;
  int _previousIndex = 0;
  bool _reduceMotion = false;

  @override
  void initState() {
    super.initState();
    _controller = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 260),
    );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final reduceMotion =
        MediaQuery.maybeOf(context)?.disableAnimations ?? false;
    if (_reduceMotion != reduceMotion) {
      _reduceMotion = reduceMotion;
      _restartTimer();
    } else if (_timer == null) {
      _restartTimer();
    }
  }

  @override
  void didUpdateWidget(_MatchStatusCarousel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.contentRevision != oldWidget.contentRevision) {
      _index = 0;
      _previousIndex = 0;
      _controller.reset();
      _restartTimer();
    }
  }

  void _restartTimer() {
    _timer?.cancel();
    _timer = null;
    if (_reduceMotion || widget.items.length < 2) return;
    _timer = Timer.periodic(const Duration(milliseconds: 4500), (_) {
      if (!mounted || widget.items.length < 2) return;
      setState(() {
        _previousIndex = _index;
        _index = (_index + 1) % widget.items.length;
      });
      _controller.forward(from: 0);
    });
  }

  @override
  Widget build(BuildContext context) {
    final items = widget.items.isEmpty ? const ['等待比赛动态'] : widget.items;
    final currentIndex = _index.clamp(0, items.length - 1);
    final previousIndex = _previousIndex.clamp(0, items.length - 1);
    final textStyle = Theme.of(context).textTheme.labelLarge?.copyWith(
          color: AppColors.ink,
          height: 1.35,
          fontWeight: FontWeight.w600,
        );

    Widget statusText(String value) => Align(
          alignment: Alignment.centerLeft,
          child: Text(
            value,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: textStyle,
          ),
        );

    return Align(
      alignment: Alignment.topLeft,
      child: Semantics(
        liveRegion: true,
        label: '比赛动态：${items[currentIndex]}',
        child: Container(
          constraints: const BoxConstraints(maxWidth: 320),
          padding: const EdgeInsets.symmetric(
            horizontal: AppSpacing.sm,
            vertical: AppSpacing.xs,
          ),
          decoration: BoxDecoration(
            color: AppColors.night.withValues(alpha: 0.78),
            border: Border.all(color: AppColors.line),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              const DecoratedBox(
                decoration: BoxDecoration(
                  color: AppColors.orange,
                  shape: BoxShape.circle,
                ),
                child: SizedBox.square(dimension: 7),
              ),
              const SizedBox(width: AppSpacing.xs),
              Flexible(
                child: SizedBox(
                  height: 38,
                  child: _reduceMotion
                      ? statusText(items[currentIndex])
                      : AnimatedBuilder(
                          animation: _controller,
                          builder: (context, child) {
                            if (_controller.isDismissed ||
                                previousIndex == currentIndex) {
                              return statusText(items[currentIndex]);
                            }
                            final progress = Curves.easeOutQuart.transform(
                              _controller.value,
                            );
                            return ClipRect(
                              child: Stack(
                                children: [
                                  Opacity(
                                    opacity: 1 - progress,
                                    child: Transform.translate(
                                      offset: Offset(0, -18 * progress),
                                      child: statusText(items[previousIndex]),
                                    ),
                                  ),
                                  Opacity(
                                    opacity: progress,
                                    child: Transform.translate(
                                      offset: Offset(0, 18 * (1 - progress)),
                                      child: statusText(items[currentIndex]),
                                    ),
                                  ),
                                ],
                              ),
                            );
                          },
                        ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  @override
  void dispose() {
    _timer?.cancel();
    _controller.dispose();
    super.dispose();
  }
}

bool shouldClearTextInput(bool sent) => sent;

bool shouldShowReplyText({
  required bool subtitlesEnabled,
  required bool playbackFallback,
}) {
  return subtitlesEnabled || playbackFallback;
}

/// 连接建立（首连或断线重连）时是否补一次比赛概览拉取。
///
/// 只在从非 connected 进入 connected 的边沿触发：幂等 GET、非轮询——
/// WS 快照仍是实时比分的主通道，这里只补齐断线期间错过的一次性状态；
/// 重复的 connected 事件不重复拉取。
bool shouldRefetchMatchOverview({
  required SocketStatus status,
  required SocketStatus previousStatus,
}) {
  return status == SocketStatus.connected &&
      previousStatus != SocketStatus.connected;
}

/// 比赛连接配置解析结果（[resolveMatchConnectionConfig]）。
class MatchConnectionConfig {
  const MatchConnectionConfig({required this.socketUrl, required this.matchId})
      : missingReason = null;

  /// release 构建缺失显式配置：UI 进入错误空态，不得据此发起连接。
  const MatchConnectionConfig.missing(this.missingReason)
      : socketUrl = '',
        matchId = '';

  final String socketUrl;
  final String matchId;
  final String? missingReason;

  bool get isMissing => missingReason != null;
}

/// 解析比赛连接配置（matchId 与 WS 地址）。
///
/// 优先级：显式传入的 matchId > web 页面参数 > dart-define 地址内嵌的比赛
/// 路径 > dev 兜底（'test' 比赛 + ws://10.0.2.2:8080）。dev 兜底仅 debug
/// 构建允许：release 构建缺失配置时返回 [MatchConnectionConfig.missing]，
/// 由 UI 进入明确的错误空态，绝不静默加入死主机。
MatchConnectionConfig resolveMatchConnectionConfig({
  String? requestedMatchId,
  String configuredSocketUrl = '',
  bool isWeb = false,
  Uri? pageUri,
  required bool releaseMode,
}) {
  final explicitMatchId = requestedMatchId?.trim();
  final hasExplicitMatchId =
      explicitMatchId != null && explicitMatchId.isNotEmpty;
  final pageMatchId =
      isWeb ? pageUri?.queryParameters['matchId']?.trim() : null;
  final configured = configuredSocketUrl.trim();

  // 非 web 且无任何地址来源：release 直接报缺地址，绝不落到模拟器
  // 回环（ws://10.0.2.2:8080）兜底去加入死主机上的比赛。
  if (configured.isEmpty && !isWeb && releaseMode) {
    return const MatchConnectionConfig.missing('缺少服务地址配置（QIUQIU_WS_URL）');
  }

  String? resolveMatchId() {
    if (hasExplicitMatchId) return explicitMatchId;
    if (pageMatchId != null && pageMatchId.isNotEmpty) return pageMatchId;
    if (configured.isNotEmpty) {
      // dart-define 的完整地址自带比赛路径时无需独立 matchId。
      const marker = '/ws/match/';
      final path = Uri.tryParse(configured)?.path ?? '';
      if (path.startsWith(marker)) {
        final embedded = Uri.decodeComponent(path.substring(marker.length));
        final trimmed = embedded.trim();
        if (trimmed.isNotEmpty) return trimmed;
      }
    }
    return releaseMode ? null : 'test';
  }

  final matchId = resolveMatchId();
  if (matchId == null) {
    return const MatchConnectionConfig.missing('缺少比赛 ID 配置（matchId）');
  }

  if (configured.isNotEmpty) {
    final socketUrl = hasExplicitMatchId
        ? Uri.parse(configured)
            .replace(path: '/ws/match/${Uri.encodeComponent(matchId)}')
            .toString()
        : configured;
    return MatchConnectionConfig(socketUrl: socketUrl, matchId: matchId);
  }
  if (isWeb && pageUri != null) {
    return MatchConnectionConfig(
      socketUrl: Uri(
        scheme: pageUri.scheme == 'https' ? 'wss' : 'ws',
        userInfo: pageUri.userInfo,
        host: pageUri.host,
        port: pageUri.hasPort ? pageUri.port : null,
        path: '/ws/match/${Uri.encodeComponent(matchId)}',
      ).toString(),
      matchId: matchId,
    );
  }
  if (releaseMode) {
    return const MatchConnectionConfig.missing('缺少服务地址配置（QIUQIU_WS_URL）');
  }
  return MatchConnectionConfig(
    socketUrl: 'ws://10.0.2.2:8080/ws/match/${Uri.encodeComponent(matchId)}',
    matchId: matchId,
  );
}

/// release 构建缺失比赛配置（matchId / QIUQIU_WS_URL）时的错误空态：
/// 如实告知缺什么、怎么补，不静默连向 dev 兜底地址。
class MissingMatchConfigView extends StatelessWidget {
  final String detail;

  const MissingMatchConfigView({super.key, required this.detail});

  @override
  Widget build(BuildContext context) {
    return ColoredBox(
      color: AppColors.night,
      child: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(AppSpacing.lg),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              const Icon(
                Icons.wifi_off_rounded,
                color: AppColors.orange,
                size: 48,
              ),
              const SizedBox(height: AppSpacing.md),
              Text(
                '缺少比赛连接配置',
                style: Theme.of(context)
                    .textTheme
                    .titleLarge
                    ?.copyWith(color: AppColors.ink),
              ),
              const SizedBox(height: AppSpacing.sm),
              Text(
                '$detail。正式构建需要用 --dart-define 指定 QIUQIU_WS_URL'
                '（可含比赛 ID），请检查打包配置。',
                textAlign: TextAlign.center,
                style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                      color: AppColors.ink.withValues(alpha: 0.72),
                    ),
              ),
            ],
          ),
        ),
      ),
    );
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

/// 进球爆屏（ADR-0007 归属修正）：进球是比赛事件可视化，按事件 ID 边沿
/// 触发——每个新进球只播一次，widget 重建不重放；不再按展示标签字符串
/// 判断内容。
class _GoalBurstOverlay extends StatefulWidget {
  final String latestGoalEventId;

  const _GoalBurstOverlay({required this.latestGoalEventId});

  @override
  State<_GoalBurstOverlay> createState() => _GoalBurstOverlayState();
}

class _GoalBurstOverlayState extends State<_GoalBurstOverlay> {
  bool _visible = false;
  Timer? _hideTimer;

  @override
  void didUpdateWidget(covariant _GoalBurstOverlay oldWidget) {
    super.didUpdateWidget(oldWidget);
    final next = widget.latestGoalEventId;
    if (next.isNotEmpty && next != oldWidget.latestGoalEventId) {
      _hideTimer?.cancel();
      setState(() => _visible = true);
      _hideTimer = Timer(const Duration(milliseconds: 2200), () {
        if (mounted) setState(() => _visible = false);
      });
    }
  }

  @override
  void dispose() {
    _hideTimer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_visible) return const SizedBox.shrink();
    return Center(
      child: SizedBox(
        width: 180,
        height: 180,
        child: Lottie.asset(
          'assets/animations/goal-burst.json',
          repeat: false,
        ),
      ),
    );
  }
}
