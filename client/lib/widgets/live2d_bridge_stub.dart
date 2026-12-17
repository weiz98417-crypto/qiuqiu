void configureLive2dSurface() {}

void sendLive2dState({
  required String expression,
  required bool speaking,
  String? motion,
}) {}


void sendLipsyncTimeline({
  required String traceId,
  required String deliveryKey,
  required int segmentIndex,
  required Map<String, dynamic> timeline,
}) {}

void sendLipsyncStart({
  required int segmentIndex,
  int clockOffsetMs = 0,
}) {}

void sendLipsyncPause() {}

void sendLipsyncResume({int clockOffsetMs = 0}) {}

void sendLipsyncStop() {}
