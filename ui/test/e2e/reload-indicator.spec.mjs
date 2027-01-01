/**
 * Copyright 2026 Daniela Petruzalek
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { expect, test } from '@playwright/test';
import { createBoardState, mountTabbyApp, startAppServer } from './harness.mjs';

let server;

test.beforeAll(async () => {
  server = await startAppServer();
});

test.afterAll(async () => {
  await server.close();
});

const RELOAD_CMD = 'agy plugin disable tabby && agy plugin enable tabby';

async function assertSingleRowHeader(frame) {
  const header = frame.locator('.tabby-header');
  const headerBox = await header.boundingBox();
  expect(headerBox).not.toBeNull();
  expect(headerBox.height).toBeLessThanOrEqual(60);

  const actions = frame.locator('.tabby-header-end > *');
  const count = await actions.count();
  expect(count).toBeGreaterThanOrEqual(2);

  const centers = [];
  for (let i = 0; i < count; i += 1) {
    const box = await actions.nth(i).boundingBox();
    if (box) {
      centers.push(box.y + box.height / 2);
    }
  }
  expect(centers.length).toBeGreaterThanOrEqual(2);
  const minCenter = Math.min(...centers);
  const maxCenter = Math.max(...centers);
  expect(maxCenter - minCenter).toBeLessThanOrEqual(4);
}

async function assertCommandReadableWithoutClipping(cmdLocator) {
  await expect(cmdLocator).toHaveText(RELOAD_CMD);
  const metrics = await cmdLocator.evaluate((el) => ({
    scrollWidth: el.scrollWidth,
    clientWidth: el.clientWidth,
  }));
  expect(metrics.scrollWidth).toBeLessThanOrEqual(metrics.clientWidth + 1);
}

test('up-to-date binary renders no reload indicator and zero header height shift', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  const board = createBoardState({ reload_recommended: false });
  const { frame } = await mountTabbyApp(page, server.baseUrl, {
    theme: 'light',
    initialPayload: board.buildBootPayload(),
    onToolCall: board.handleToolCall,
  });

  await expect(frame.locator('.tabby-header')).toBeVisible();
  await expect(frame.locator('.tabby-reload-pill')).toHaveCount(0);

  // Open Settings and verify no reload card is rendered when up to date.
  await frame.getByRole('button', { name: 'Settings' }).click();
  await expect(frame.locator('.tabby-settings-dialog')).toBeVisible();
  await expect(frame.locator('.tabby-reload-card')).toHaveCount(0);
});

test('stale binary on idle board shows calm header pill, copyable command popover, and Settings card', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  const board = createBoardState({
    reload_recommended: true,
    live_runs: [],
  });
  const { frame } = await mountTabbyApp(page, server.baseUrl, {
    theme: 'light',
    initialPayload: board.buildBootPayload(),
    onToolCall: board.handleToolCall,
  });

  const pill = frame.locator('.tabby-reload-pill');
  await expect(pill).toBeVisible();
  await expect(pill).toContainText('Update ready');
  await expect(pill.locator('.tabby-reload-runs-chip')).toHaveCount(0);
  await assertSingleRowHeader(frame);

  // Clicking pill opens calm popover with copyable command and idle note.
  await pill.click();
  const popover = frame.locator('.tabby-reload-popover');
  await expect(popover).toBeVisible();
  await expect(popover).toContainText('Update ready — reload plugin');
  await expect(popover).toContainText('Board is idle — safe to reload now.');
  await assertCommandReadableWithoutClipping(popover.locator('.tabby-reload-cmd'));

  // Copy button works cleanly.
  const copyBtn = popover.getByRole('button', { name: 'Copy reload command' });
  await copyBtn.click();
  await expect(copyBtn).toContainText('Copied');

  // Escape closes popover.
  await page.keyboard.press('Escape');
  await expect(popover).toHaveCount(0);

  // Settings modal also renders the calm reload card with full readable command.
  await frame.getByRole('button', { name: 'Settings' }).click();
  const settingsCard = frame.locator('.tabby-settings-dialog .tabby-reload-card');
  await expect(settingsCard).toBeVisible();
  await expect(settingsCard).toContainText('Update ready — reload plugin');
  await expect(settingsCard).toContainText('Board is idle — safe to reload now.');
  await assertCommandReadableWithoutClipping(settingsCard.locator('.tabby-reload-cmd'));
});

test('stale binary with active runs keeps single-row header at 1280x720 and warns in Light and Dark modes', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  const now = new Date().toISOString();
  const board = createBoardState({
    reload_recommended: true,
    live_runs: [
      {
        run_id: 'run-1',
        card_id: 'T-0001',
        column_id: 'in_progress',
        started_at: now,
        last_activity_at: now,
        last_message: 'Running tests',
      },
      {
        run_id: 'run-2',
        card_id: 'T-0002',
        column_id: 'qa',
        started_at: now,
        last_activity_at: now,
        last_message: 'Verifying UI',
      },
    ],
  });

  const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
    theme: 'light',
    initialPayload: board.buildBootPayload(),
    onToolCall: board.handleToolCall,
  });

  const pill = frame.locator('.tabby-reload-pill');
  const popover = frame.locator('.tabby-reload-popover');

  for (const theme of ['light', 'dark']) {
    if (theme === 'dark') {
      await setHostTheme('dark');
    }
    await expect(pill).toBeVisible();
    await expect(pill).toContainText('Update ready');
    await expect(pill).toContainText('2 active');
    await assertSingleRowHeader(frame);

    await pill.click();
    await expect(popover).toBeVisible();
    await expect(popover).toContainText('2 active runs in progress — wait for them to finish before reloading.');
    await assertCommandReadableWithoutClipping(popover.locator('.tabby-reload-cmd'));
    await pill.click();
    await expect(popover).toHaveCount(0);
  }
});
