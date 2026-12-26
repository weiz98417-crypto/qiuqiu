import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:qiuqiu/services/websocket_service.dart';
import 'package:web_socket_channel/web_socket_channel.dart';

void main() {
  test('send returns false after the active socket starts closing', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final accepted = Completer<WebSocket>();
    server.listen((request) async {
      accepted.complete(await WebSocketTransformer.upgrade(request));
    });
    final service = WebSocketService();
    addTearDown(service.dispose);
    addTearDown(() => server.close(force: true));

    final connected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    service.connect('ws://127.0.0.1:${server.port}');
    await connected;
    final socket = await accepted.future;

    expect(service.send({'type': 'ping'}), isTrue);
    expect(jsonDecode(await socket.first as String), {'type': 'ping'});

    final reconnecting = service.statusStream.firstWhere(
      (status) => status == SocketStatus.reconnecting,
    );
    await socket.close();
    await reconnecting;
    expect(service.send({'type': 'ping'}), isFalse);
  });

  test('refreshes the access token before reconnecting', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final firstAccepted = Completer<WebSocket>();
    final secondAccepted = Completer<WebSocket>();
    var acceptedCount = 0;
    final acceptedTwice = Completer<void>();
    server.listen((request) async {
      final socket = await WebSocketTransformer.upgrade(request);
      acceptedCount++;
      if (acceptedCount == 1) {
        firstAccepted.complete(socket);
      } else if (acceptedCount == 2) {
        secondAccepted.complete(socket);
        acceptedTwice.complete();
      }
    });
    final service = WebSocketService();
    addTearDown(service.dispose);
    addTearDown(() async {
      if (firstAccepted.isCompleted) {
        await firstAccepted.future.then((socket) => socket.close());
      }
      if (secondAccepted.isCompleted) {
        await secondAccepted.future.then((socket) => socket.close());
      }
      await server.close(force: true);
    });

    var refreshCount = 0;
    service.setRefreshTokenCallback(() async {
      refreshCount++;
      return 'new-access-token';
    });
    final firstConnected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    final allConnected = service.statusStream
        .where((status) => status == SocketStatus.connected)
        .take(2)
        .toList();
    service.connect('ws://127.0.0.1:${server.port}', token: 'old-token');
    await firstConnected;
    await (await firstAccepted.future).close();
    await acceptedTwice.future.timeout(const Duration(seconds: 5));
    await allConnected;

    expect(refreshCount, 1);
  });

  test('stops reconnecting when the refresh token is revoked', () async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    var acceptedCount = 0;
    final accepted = Completer<WebSocket>();
    server.listen((request) async {
      final socket = await WebSocketTransformer.upgrade(request);
      acceptedCount++;
      if (!accepted.isCompleted) accepted.complete(socket);
    });
    final service = WebSocketService();
    addTearDown(service.dispose);
    addTearDown(() => server.close(force: true));
    service.setRefreshTokenCallback(() async => null);

    final connected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    final failed = service.statusStream.firstWhere(
      (status) => status == SocketStatus.failed,
    );
    service.connect('ws://127.0.0.1:${server.port}', token: 'expired-token');
    await connected;
    await (await accepted.future).close();
    await failed.timeout(const Duration(seconds: 3));

    await Future<void>.delayed(const Duration(milliseconds: 1200));
    expect(acceptedCount, 1);
  });

  test('a broken old channel cannot kill the reconnect flow', () async {
    final broken = _StubChannel(
      onClose: () => Future<void>.error(StateError('socket closed')),
    );
    final healthy = _StubChannel();
    var served = 0;
    final service = WebSocketService(
      connectionFactory: (_, __) => served++ == 0 ? broken : healthy,
    );
    addTearDown(service.dispose);
    final firstConnected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    final twiceConnected = service.statusStream
        .where((status) => status == SocketStatus.connected)
        .take(2)
        .toList();

    service.connect('ws://stub/first');
    await firstConnected;
    // 第二次 _open：旧 channel 的 sink.close() 抛错——重连流程必须照常重建。
    service.connect('ws://stub/second');
    await twiceConnected;

    expect(served, 2);
    expect(broken.sink.closeCalls, 1);
  });

  test('temporary refresh failure retries without rejecting identity',
      () async {
    final old = _StubChannel();
    final fresh = _StubChannel();
    var served = 0;
    var refreshCount = 0;
    final service = WebSocketService(
      connectionFactory: (_, __) => served++ == 0 ? old : fresh,
    );
    addTearDown(service.dispose);
    final received = <Map<String, dynamic>>[];
    final subscription = service.onMessage.listen(received.add);
    addTearDown(subscription.cancel);
    service.setRefreshTokenCallback(() async {
      if (++refreshCount == 1) throw const SessionRefreshUnavailable('503');
      return 'refreshed-token';
    });
    final connected = service.statusStream
        .where((status) => status == SocketStatus.connected)
        .take(2)
        .toList();
    service.connect('ws://stub/transient-refresh', token: 'old-token');
    await Future<void>.delayed(Duration.zero);
    await old._incoming.close();
    await connected.timeout(const Duration(seconds: 6));

    expect(refreshCount, 2);
    expect(served, 2);
    expect(received.where((message) => message['type'] == 'auth_invalid'),
        isEmpty);
    expect(service.send({'type': 'ping'}), isTrue);
  });

  test('send failure schedules a reconnect', () async {
    final service = WebSocketService(
      connectionFactory: (_, __) => _StubChannel(
        onAdd: (_) => throw StateError('broken pipe'),
      ),
    );
    addTearDown(service.dispose);
    final connected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    final reconnecting = service.statusStream.firstWhere(
      (status) => status == SocketStatus.reconnecting,
    );

    service.connect('ws://stub/half-open');
    await connected;

    // 半开连接：写失败必须立刻进入可见的重连状态。
    expect(service.send({'type': 'ping'}), isFalse);
    await reconnecting;
  });

  test('a delayed old close cannot overwrite a newer connection', () async {
    final closing = Completer<void>();
    final old = _StubChannel(onClose: () => closing.future);
    final fresh = _StubChannel();
    var served = 0;
    final service = WebSocketService(
      connectionFactory: (_, __) => served++ == 0 ? old : fresh,
    );
    addTearDown(service.dispose);
    final firstConnected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    service.connect('ws://stub/old');
    await firstConnected;

    service.connect('ws://stub/stale-open');
    await Future<void>.delayed(Duration.zero);
    final newestConnected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    service.connect('ws://stub/newest');
    await newestConnected;
    closing.complete();
    await Future<void>.delayed(Duration.zero);

    expect(served, 2);
    expect(fresh.sink.closeCalls, 0);
    expect(service.send({'type': 'ping'}), isTrue);
  });

  test('a delayed ready cannot close or publish over the current socket',
      () async {
    final ready = Completer<void>();
    final old = _StubChannel(ready: ready.future);
    final fresh = _StubChannel();
    var served = 0;
    final service = WebSocketService(
      connectionFactory: (_, __) => served++ == 0 ? old : fresh,
    );
    addTearDown(service.dispose);
    service.connect('ws://stub/late-ready');
    await Future<void>.delayed(Duration.zero);
    final connected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    service.connect('ws://stub/current');
    await connected;
    ready.complete();
    await Future<void>.delayed(Duration.zero);

    expect(fresh.sink.closeCalls, 0);
    expect(service.send({'type': 'ping'}), isTrue);
  });

  test('server revocation closes the socket and rejects later frames',
      () async {
    final channel = _StubChannel();
    var served = 0;
    final service = WebSocketService(
      connectionFactory: (_, __) {
        served++;
        return channel;
      },
    );
    addTearDown(service.dispose);
    final received = <Map<String, dynamic>>[];
    final subscription = service.onMessage.listen(received.add);
    addTearDown(subscription.cancel);
    final connected = service.statusStream.firstWhere(
      (status) => status == SocketStatus.connected,
    );
    final failed = service.statusStream.firstWhere(
      (status) => status == SocketStatus.failed,
    );
    service.connect('ws://stub/revoked');
    await connected;
    channel.emit({'type': 'auth_error'});
    await failed;
    channel.emit({'type': 'reply', 'text': 'old connection'});
    await Future<void>.delayed(const Duration(milliseconds: 1200));

    expect(channel.sink.closeCalls, 1);
    expect(served, 1);
    expect(received.where((message) => message['type'] == 'reply'), isEmpty);
    expect(service.send({'type': 'ping'}), isFalse);
  });

  for (final reason in ['access_expired', 'session_validation_unavailable']) {
    test('$reason refreshes the mounted connection and fences old frames',
        () async {
      final oldChannel = _StubChannel();
      final newChannel = _StubChannel();
      var opened = 0;
      var refreshes = 0;
      final protocols = <Iterable<String>?>[];
      final service = WebSocketService(connectionFactory: (_, supplied) {
        protocols.add(supplied);
        return opened++ == 0 ? oldChannel : newChannel;
      });
      addTearDown(service.dispose);
      service.setRefreshTokenCallback(() async {
        refreshes++;
        return 'renewed-token';
      });
      final messages = <Map<String, dynamic>>[];
      final subscription = service.onMessage.listen(messages.add);
      addTearDown(subscription.cancel);
      final connected = service.statusStream
          .where((status) => status == SocketStatus.connected)
          .take(2)
          .toList();
      final first = service.statusStream
          .firstWhere((status) => status == SocketStatus.connected);
      service.connect('ws://stub/renew', token: 'old-token');
      await first;
      oldChannel.emit({'type': 'auth_error', 'reasonCode': reason});
      oldChannel.emit({'type': 'reply', 'text': 'stale'});
      await connected.timeout(const Duration(seconds: 3));
      newChannel.emit({'type': 'reply', 'text': 'current'});
      await Future<void>.delayed(Duration.zero);

      expect(refreshes, 1);
      expect(opened, 2);
      expect(oldChannel.sink.closeCalls, 1);
      expect(protocols.last?.single,
          'qiuqiu-auth.${base64Url.encode(utf8.encode('renewed-token')).replaceAll('=', '')}');
      expect(messages.where((message) => message['type'] == 'reply'), [
        {'type': 'reply', 'text': 'current'}
      ]);
    });
  }

  test('local logout closes immediately and fences an in-flight renewal',
      () async {
    final oldChannel = _StubChannel();
    final freshChannel = _StubChannel();
    final refreshStarted = Completer<void>();
    final refreshToken = Completer<String?>();
    var opened = 0;
    final service = WebSocketService(connectionFactory: (_, __) {
      return opened++ == 0 ? oldChannel : freshChannel;
    });
    addTearDown(service.dispose);
    service.setRefreshTokenCallback(() {
      refreshStarted.complete();
      return refreshToken.future;
    });
    final first = service.statusStream
        .firstWhere((status) => status == SocketStatus.connected);
    service.connect('ws://stub/logout', token: 'old-token');
    await first;
    oldChannel.emit({'type': 'auth_error', 'reasonCode': 'access_expired'});
    await refreshStarted.future.timeout(const Duration(seconds: 3));
    final invalid = service.onMessage
        .firstWhere((message) => message['type'] == 'auth_invalid');
    service.invalidateAuthentication();
    await invalid;
    refreshToken.complete('late-token');
    await Future<void>.delayed(const Duration(milliseconds: 1200));
    expect(opened, 1);
    expect(oldChannel.sink.closeCalls, 1);
    expect(service.send({'type': 'ping'}), isFalse);

    final newConnected = service.statusStream
        .firstWhere((status) => status == SocketStatus.connected);
    service.connect('ws://stub/new-login', token: 'new-token');
    await newConnected;
    expect(opened, 2);
    expect(service.send({'type': 'ping'}), isTrue);
  });

  test('speech protocol messages carry the client timezone', () {
    expect(
      withClientContext(
        {'type': 'user_speech', 'text': '明天有什么比赛？'},
        'Asia/Shanghai',
      ),
      {
        'type': 'user_speech',
        'text': '明天有什么比赛？',
        'timezone': 'Asia/Shanghai',
      },
    );
    expect(
      withClientContext(
        {'type': 'asr_start', 'timezone': 'Europe/Berlin'},
        'Asia/Shanghai',
      )['timezone'],
      'Europe/Berlin',
    );
    expect(
      withClientContext({'type': 'ping'}, 'Asia/Shanghai'),
      {'type': 'ping'},
    );
  });
}

class _StubChannel implements SocketConnection {
  _StubChannel({
    void Function(Object message)? onAdd,
    Future<void> Function()? onClose,
    Future<void>? ready,
  })  : _ready = ready ?? Future<void>.value(),
        sink = _StubSink(onAdd: onAdd, onClose: onClose);

  @override
  final _StubSink sink;
  final _incoming = StreamController<dynamic>();
  final Future<void> _ready;

  void emit(Map<String, dynamic> message) => _incoming.add(jsonEncode(message));

  @override
  Future<void> get ready => _ready;

  @override
  Stream<dynamic> get stream => _incoming.stream;
}

class _StubSink implements WebSocketSink {
  _StubSink({
    void Function(Object message)? onAdd,
    Future<void> Function()? onClose,
  })  : _onAdd = onAdd,
        _onClose = onClose;

  final void Function(Object message)? _onAdd;
  final Future<void> Function()? _onClose;
  final _done = Completer<void>();
  int closeCalls = 0;

  @override
  void add(dynamic data) {
    final hook = _onAdd;
    if (hook != null) hook(data);
  }

  @override
  void addError(Object error, [StackTrace? stackTrace]) {}

  @override
  Future<void> addStream(Stream<dynamic> stream) => Future<void>.value();

  @override
  Future<void> close([int? closeCode, String? closeReason]) {
    closeCalls++;
    final hook = _onClose;
    if (hook != null) return hook();
    if (!_done.isCompleted) _done.complete();
    return _done.future;
  }

  @override
  Future<void> get done => _done.future;
}
