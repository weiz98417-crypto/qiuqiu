import { expect, test } from '@playwright/test';
import { openTextMode } from './support/open-text-mode.mjs';

const token = process.env.APP_TOKEN || 'qiuqiu-dev-token';
const matchId = 'test';

function memory(id, kind, kindLabel, summary) {
  return {
    id,
    kind,
    kindLabel,
    summary,
    createdAt: '2026-07-15T20:00:00Z',
    source: 'match',
  };
}

async function enableAccessibility(page) {
  const button = page.getByRole('button', { name: 'Enable accessibility' });
  try {
    await button.waitFor({ state: 'visible', timeout: 3000 });
    await button.evaluate((element) => element.click());
  } catch {}
}

test.beforeEach(async ({ page, request }) => {
  await page.addInitScript((value) => {
    localStorage.setItem('qiuqiu.app.token', value);
    localStorage.setItem('flutter.first_meeting_completed', 'true');
  }, token);
  const reset = await request.post(`/api/matches/${matchId}/reset`, {
    data: {},
    headers: {
      Authorization: `Bearer ${token}`,
      'Idempotency-Key': `memory-settings-${Date.now()}-${Math.random().toString(16).slice(2)}`,
    },
  });
  expect(reset.ok()).toBeTruthy();
});

test('设置页查看、单条删除与清空全部记忆且不暴露内部字段', async ({ page }) => {
  const state = {
    deleted: false,
    cleared: false,
    deleteRequests: 0,
    clearBodies: [],
  };
  await page.route('**/api/me/memories**', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (request.method() === 'DELETE' && url.pathname === '/api/me/memories') {
      state.clearBodies.push(request.postDataJSON());
      state.cleared = true;
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ deletedCount: 3 }) });
    }
    if (request.method() === 'DELETE' && url.pathname.startsWith('/api/me/memories/')) {
      state.deleteRequests += 1;
      state.deleted = true;
      return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ deleted: true, id: 'memory_secret_1' }) });
    }
    const memories = state.cleared
      ? []
      : state.deleted
        ? [
            memory('memory_secret_2', 'open_thread', '未完话题', '定位球防守'),
            memory('memory_secret_3', 'match_episode', '比赛回忆', '和你看的西班牙 2-1 德国'),
            memory('memory_secret_4', 'boundary', '相处规则', '不打听工作细节'),
          ]
        : [
            memory('memory_secret_1', 'taste_evidence', '偏好', '喜欢高位压迫'),
            memory('memory_secret_2', 'open_thread', '未完话题', '定位球防守'),
            memory('memory_secret_3', 'match_episode', '比赛回忆', '和你看的西班牙 2-1 德国'),
            memory('memory_secret_4', 'boundary', '相处规则', '不打听工作细节'),
          ];
    return route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ memories, total: memories.length, updatedAt: '2026-07-15T20:00:00Z' }),
    });
  });

  await page.goto(`/?matchId=${encodeURIComponent(matchId)}`);
  await enableAccessibility(page);
  await openTextMode(page);
  await page.getByRole('button', { name: '比赛选项' }).click();
  await page.getByRole('menuitem', { name: '陪看设置' }).click();
  await expect(page.getByText('陪看设置')).toBeVisible();

  await page.mouse.move(400, 300);
  await page.mouse.wheel(0, 1600);
  const entry = page.getByText('看看球球记住了什么，也可以随时忘掉');
  await expect(entry).toBeVisible({ timeout: 5000 });
  await entry.click();

  await expect(page.getByText('你的偏好')).toBeVisible();
  await expect(page.getByRole('group', { name: /喜欢高位压迫/ })).toBeVisible();
  await expect(page.getByText('聊到一半的事')).toBeVisible();
  await expect(page.getByText('一起看过的比赛')).toBeVisible();
  await expect(page.getByText('相处约定')).toBeVisible();
  await expect(page.getByText('memory_secret_1')).toHaveCount(0);
  await expect(page.getByText('taste_evidence')).toHaveCount(0);
  await expect(page.getByText('embedding')).toHaveCount(0);

  // Cancel single deletion: no request is sent.
  await page.getByRole('button', { name: '删除' }).first().click();
  await expect(page.getByText('删除这条记忆？')).toBeVisible();
  await page.getByRole('button', { name: '取消' }).click();
  await expect(page.getByText('删除这条记忆？')).toBeHidden();
  expect(state.deleteRequests).toBe(0);
  await expect(page.getByRole('group', { name: /喜欢高位压迫/ })).toBeVisible();

  // Confirm single deletion: request sent and list refreshes.
  await page.getByRole('button', { name: '删除' }).first().click();
  await expect(page.getByText('删除这条记忆？')).toBeVisible();
  await page.getByRole('button', { name: '删除', exact: true }).last().click();
  await expect.poll(() => state.deleteRequests).toBe(1);
  await expect(page.getByRole('group', { name: /喜欢高位压迫/ })).toHaveCount(0);
  await expect(page.getByRole('group', { name: /定位球防守/ })).toBeVisible();

  // Clear all requires explicit confirmation and then shows empty state.
  await page.getByRole('button', { name: '清空全部' }).click();
  await expect(page.getByText('清空全部记忆？')).toBeVisible();
  await page.getByRole('button', { name: '清空', exact: true }).click();
  await expect.poll(() => state.clearBodies.length).toBe(1);
  expect(state.clearBodies[0]).toEqual({ confirm: true });
  await expect(page.getByText('球球还没记住什么，一起看场球吧')).toBeVisible();
});
