import '../services/presentation_state.dart';

void configureLive2dSurface() {}

void sendLive2dState(PresentationCommand command) {}

void sendLive2dAudio(String dataUrl) {}

void sendLive2dWords(String text, List<Map<String, dynamic>> wordTimestamps, {String? pcmBase64}) {}

void sendLive2dLipSyncCommand(String command) {}

void releaseLive2dSurface() {}

String? live2dSurfaceStatus() => null;
