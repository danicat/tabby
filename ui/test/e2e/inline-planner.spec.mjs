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
import { mountTabbyApp, startAppServer } from './harness.mjs';

let server;

test.beforeAll(async () => {
  server = await startAppServer();
});

test.afterAll(async () => {
  await server.close();
});

function buildPlanPayload() {
  const now = '2026-12-31T12:00:00Z';
  const mkCard = (id, title, column, extra = {}) => ({
    id,
    title,
    column,
    revision: 1,
    created_at: now,
    updated_at: now,
    ...extra,
  });
  return {
    surface: 'plan',
    title: 'Sprint Planning',
    prompt: 'Select cards to move into Ready or Discuss.',
    settings: { theme: 'system' },
    backlog_column_id: 'backlog',
    backlog_column_label: 'Backlog',
    ready_column_id: 'ready',
    ready_column_label: 'Ready',
    cards: [
      mkCard('T-201', 'Add Playwright smoke suite', 'backlog', { tldr: 'Cover core surfaces.' }),
      mkCard('T-202', 'Audit dark mode contrast', 'backlog'),
      mkCard('T-203', 'Polish inline planner sizing', 'ready'),
      mkCard('T-204', 'Refine attachment preview', 'backlog'),
      mkCard('T-205', 'Clarify retry semantics', 'backlog'),
      mkCard('T-206', 'Investigate queue ordering', 'backlog'),
      mkCard('T-207', 'Review webhook schema', 'backlog'),
    ],
    total_matching: 7,
    recommended_ready: ['T-201'],
    recommended_discuss: ['T-204', 'T-205', 'T-206', 'T-207'],
    revision: 9,
  };
}

test.describe('InlinePlanner', () => {
  test.use({ viewport: { width: 720, height: 900 } });

  test('3-tab moves, Discuss pagination with new items, and [Tabby · Plan] envelope', async ({ page }) => {
    const payload = buildPlanPayload();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: payload,
      autoResizeIframe: true,
    });

    await expect(frame.locator('.tabby-inline-plan')).toBeVisible();

    const backlogTab = frame.getByRole('tab', { name: /Backlog/ });
    const readyTab = frame.getByRole('tab', { name: /Ready/ });
    const discussTab = frame.getByRole('tab', { name: /Discuss/ });

    // Initial recommended buckets: Backlog=1 (T-202), Ready=2 (T-201, T-203), Discuss=4 (T-204..T-207).
    await expect(backlogTab).toContainText('1');
    await expect(readyTab).toContainText('2');
    await expect(discussTab).toContainText('4');

    // Move T-202 from Backlog -> Ready.
    const row202 = frame.locator('li.tabby-inline-row', { hasText: 'T-202' });
    await row202.getByRole('button', { name: 'Ready' }).click();
    await expect(backlogTab).toContainText('0');
    await expect(readyTab).toContainText('3');

    // Switch to Ready tab and move T-203 back to Backlog.
    await readyTab.click();
    const row203 = frame.locator('li.tabby-inline-row', { hasText: 'T-203' });
    await row203.getByRole('button', { name: 'Backlog' }).click();
    await expect(backlogTab).toContainText('1');
    await expect(readyTab).toContainText('2');

    // Add 3 new draft ideas into Discuss -> total Discuss = 4 existing + 3 new = 7 items (2 pages of 5).
    const ideaInput = frame.getByLabel('New card idea to discuss');
    for (const idea of ['Idea Alpha', 'Idea Beta', 'Idea Gamma']) {
      await ideaInput.fill(idea);
      await frame.getByRole('button', { name: 'Add to Discuss' }).click();
    }

    await expect(discussTab).toHaveAttribute('aria-selected', 'true');
    await expect(discussTab).toContainText('7');
    await expect(frame.locator('.tabby-inline-page-info')).toHaveText('1/2');
    // Page 1 holds 4 existing cards + 1st new draft item ("Idea Alpha").
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(5);
    await expect(frame.getByText('Idea Alpha')).toBeVisible();
    await expect(frame.getByText('Idea Beta')).toHaveCount(0);

    // Page 2 holds the remaining 2 new draft items ("Idea Beta", "Idea Gamma").
    await frame.getByRole('button', { name: 'Next' }).click();
    await expect(frame.locator('.tabby-inline-page-info')).toHaveText('2/2');
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(2);
    await expect(frame.getByText('Idea Beta')).toBeVisible();
    await expect(frame.getByText('Idea Gamma')).toBeVisible();

    // Remove one draft item -> count drops to 6, still 2 pages with 1 item on page 2.
    await frame.getByRole('button', { name: 'Remove Idea Gamma' }).click();
    await expect(discussTab).toContainText('6');
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(1);

    // Add optional note and submit plan -> verifies [Tabby · Plan] envelope and locked receipt.
    await frame.getByLabel('Optional planning note').fill('Start with T-201 first.');
    await frame.getByRole('button', { name: /Send Plan/ }).click();
    await expect(frame.locator('.tabby-inline-receipt')).toContainText('Plan sent');

    const log = await getHostLog();
    expect(log.messages).toHaveLength(1);
    const envelope = log.messages[0].text;
    expect(envelope).toContain('[Tabby · Plan]');
    expect(envelope).toContain('Move to Ready (ready) (2):');
    expect(envelope).toContain('- T-201: Add Playwright smoke suite');
    expect(envelope).toContain('- T-202: Audit dark mode contrast');
    expect(envelope).toContain('Move to Backlog (backlog) (1):');
    expect(envelope).toContain('- T-203: Polish inline planner sizing');
    expect(envelope).toContain('Discuss / Refine (4):');
    expect(envelope).toContain('New cards to discuss / refine (2):');
    expect(envelope).toContain('- Idea Alpha');
    expect(envelope).toContain('- Idea Beta');
    expect(envelope).toContain('Note: Start with T-201 first.');
  });

  test('height sizing reports accurately without ratcheting upward', async ({ page }) => {
    const payload = buildPlanPayload();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: payload,
      autoResizeIframe: true,
      initialIframeHeight: 280,
    });

    await expect(frame.locator('.tabby-inline-plan')).toBeVisible();

    // Wait for initial size-changed notification and layout settle.
    await expect.poll(async () => (await getHostLog()).sizeChanges.length).toBeGreaterThan(0);

    // Cycle tabs back and forth and verify height stabilizes without ratcheting.
    const discussTab = frame.getByRole('tab', { name: /Discuss/ });
    const backlogTab = frame.getByRole('tab', { name: /Backlog/ });
    await discussTab.click();
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(4);
    await backlogTab.click();
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(1);
    await discussTab.click();
    await expect(frame.locator('li.tabby-inline-row')).toHaveCount(4);

    // Allow the tab switch's own rAF + ResizeObserver report to settle.
    await page.evaluate(
      () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    );
    const settledLog = await getHostLog();
    const countAfterSettle = settledLog.sizeChanges.length;
    const settledHeight = settledLog.sizeChanges[settledLog.sizeChanges.length - 1].height;

    // Wait an additional settle window and verify height does NOT ratchet upward.
    await page.waitForTimeout(150);
    const logAfter = await getHostLog();
    const lastHeight = logAfter.sizeChanges[logAfter.sizeChanges.length - 1].height;

    expect(settledHeight).toBeGreaterThan(150);
    expect(settledHeight).toBeLessThan(700);
    expect(lastHeight).toBe(settledHeight);
    expect(logAfter.sizeChanges.length).toBe(countAfterSettle);
  });
});
