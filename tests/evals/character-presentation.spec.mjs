import { expect, test } from '@playwright/test';

test('HTML demo client routes expanded presentation motions and aliases safely', async ({ page }) => {
  await page.addInitScript(() => {
    window.WebSocket = class MockWebSocket {
      static OPEN = 1;

      constructor() {
        this.readyState = MockWebSocket.OPEN;
        window.__testSocket = this;
        queueMicrotask(() => this.onopen?.());
      }

      send() {}

      close() {
        this.readyState = 3;
        this.onclose?.();
      }
    };
  });
  await page.route('**/live2d-assets/live2d.html', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'text/html',
      body: '<!doctype html><script>window.setMood=()=>{};window.performAction=()=>{};<\/script>',
    });
  });
  await page.goto('/live2d-assets/app.html');
  await expect.poll(() => page.evaluate(() => Boolean(window.__testSocket?.onmessage))).toBe(true);

  await page.evaluate(() => {
    const ws = window.__testSocket;
    window.__presentationActions = [];
    window.__presentationMoods = [];
    live2d.contentWindow.setMood = (mood) => window.__presentationMoods.push(mood);
    live2d.contentWindow.performAction = (action) => window.__presentationActions.push(action);
    const sendPresentation = (deliveryKey, data) => {
      ws.onmessage({
        data: JSON.stringify({
          type: 'presentation',
          source: 'match_reaction',
          eventId: 'evt-character-presentation',
          deliveryKey,
          data,
        }),
      });
    };
    sendPresentation('evt-character-presentation:var', {
      state: 'waiting',
      expression: 'tense',
      motion: 'tense',
      voiceStyle: 'tense',
      voiceSpeed: 0.94,
      holdMs: 2400,
      returnMode: 'decay_to_focus',
    });
    sendPresentation('evt-character-presentation:var', {
      state: 'waiting',
      expression: 'tense',
      motion: 'tense',
      voiceStyle: 'tense',
      voiceSpeed: 0.94,
      holdMs: 2400,
      returnMode: 'decay_to_focus',
    });
    sendPresentation('evt-character-presentation:analysis', {
      state: 'dialogue',
      expression: 'thinking',
      motion: 'analysis',
      voiceStyle: 'calm',
      holdMs: 1800,
      returnMode: 'decay_to_focus',
    });
    sendPresentation('evt-character-presentation:tease', {
      state: 'dialogue',
      expression: 'tease',
      motion: 'agree',
      voiceStyle: 'warm',
      holdMs: 1800,
      returnMode: 'decay_to_focus',
    });
    sendPresentation('evt-character-presentation:diagnosis', {
      expression: 'focused',
      motion: 'settle',
      voiceStyle: 'low_disappointed',
      holdMs: 2800,
      returnMode: 'decay_to_focus',
    });
  });

  await expect.poll(() => page.evaluate(() => window.__presentationActions)).toEqual([
    'tense',
    'analysis',
    'agree',
    'settle',
  ]);
  await expect.poll(() => page.evaluate(() => window.__presentationMoods)).toEqual([
    'tense',
    'thinking',
    'tease',
    'focused',
  ]);
});
