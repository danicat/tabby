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

test.describe('SidePaneView', () => {
  test.use({ viewport: { width: 420, height: 820 } });

  test('swimlane filtering, search, and workspace filter', async ({ page }) => {
    const mock = createBoardState();
    const { frame } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    // Needs Attention and Paired are open by default; Board is collapsed.
    await expect(frame.locator('.tabby-sidepane')).toBeVisible();
    const attentionLane = frame.locator('section.tabby-sp-lane[aria-label="Needs Attention"]');
    const pairedLane = frame.locator('section.tabby-sp-lane[aria-label="Paired"]');
    const boardLane = frame.locator('section.tabby-sp-lane[aria-label="Board"]');

    await expect(attentionLane.getByText('T-101')).toBeVisible();
    await expect(pairedLane.getByText('T-102')).toBeVisible();
    await expect(boardLane.locator('button.tabby-sp-lane-head')).toHaveAttribute('aria-expanded', 'false');

    // Expand Board swimlane to verify non-done cards appear (T-103, T-104) while Done (T-105) is hidden.
    await boardLane.locator('button.tabby-sp-lane-head').click();
    await expect(boardLane.getByText('T-103')).toBeVisible();
    await expect(boardLane.getByText('T-104')).toBeVisible();
    await expect(boardLane.getByText('T-105')).toHaveCount(0);

    // Search filters across cards and reveals Done cards when explicitly matched.
    const searchInput = frame.getByLabel('Filter cards');
    await searchInput.fill('scroll');
    await expect(boardLane.getByText('T-103')).toBeVisible();
    await expect(boardLane.getByText('T-104')).toBeVisible();
    await expect(attentionLane.getByText('T-101')).toHaveCount(0);

    await searchInput.fill('T-105');
    await expect(boardLane.getByText('T-105')).toBeVisible();

    await frame.getByLabel('Clear search').click();
    await expect(searchInput).toHaveValue('');

    // Project combobox filters by workspace.
    const projectCombo = frame.getByRole('combobox', { name: 'Filter by project' });
    await projectCombo.click();
    await projectCombo.fill('website');
    await projectCombo.press('Enter');
    await expect(pairedLane.getByText('T-102')).toBeVisible();
    await expect(attentionLane.getByText('T-101')).toHaveCount(0);
  });

  test('batch Attach and Send via Host AI dock', async ({ page }) => {
    const mock = createBoardState();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    await frame.getByLabel('Select T-101').check();
    await frame.getByLabel('Select T-102').check();

    await expect(frame.getByText('2 cards selected')).toBeVisible();
    const dockInput = frame.getByLabel('Message for Host AI');
    await dockInput.fill('Please compare both cards.');

    // Batch Attach updates model context with [Tabby · Context] and shows attached banner.
    await frame.getByRole('button', { name: 'Attach (2)' }).click();
    await expect(frame.locator('.tabby-sp-attached-banner')).toContainText('Attached: 2 Tabby cards (T-101, T-102)');

    let log = await getHostLog();
    expect(log.modelContextUpdates).toHaveLength(1);
    expect(log.modelContextUpdates[0].text).toContain('[Tabby · Context]');
    expect(log.modelContextUpdates[0].text).toContain('Note: Please compare both cards.');
    expect(log.modelContextUpdates[0].text).toContain('T-101: Ship automated UI tests');
    expect(log.modelContextUpdates[0].text).toContain('T-102: Pair on dark mode tokens');
    expect(log.modelContextUpdates[0].label).toBe('2 Tabby cards (T-101, T-102)');

    // Clear attached context banner sends an empty context update.
    await frame.locator('.tabby-sp-attached-banner').getByRole('button', { name: 'Clear' }).click();
    await expect(frame.locator('.tabby-sp-attached-banner')).toHaveCount(0);
    log = await getHostLog();
    expect(log.modelContextUpdates).toHaveLength(2);
    expect(log.modelContextUpdates[1].text).toBe('');

    // Batch Send emits [Tabby · Request] and clears checked batch selection.
    await frame.getByRole('button', { name: 'Send (2)' }).click();
    await expect(frame.getByText('2 cards selected')).toHaveCount(0);

    log = await getHostLog();
    expect(log.messages).toHaveLength(1);
    expect(log.messages[0].text).toContain('[Tabby · Request]');
    expect(log.messages[0].text).toContain('Please compare both cards.');
    expect(log.messages[0].text).toContain('T-101: Ship automated UI tests');
    expect(log.messages[0].text).toContain('T-102: Pair on dark mode tokens');
  });

  test('detail view renders sanitized Markdown safely', async ({ page }) => {
    const mock = createBoardState();
    const { frame } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    await frame.getByRole('button', { name: /T-101.*Ship automated UI tests/ }).click();
    const md = frame.locator('.tabby-sp-markdown');
    await expect(md.locator('h2')).toHaveText('Verification Plan');
    await expect(md.locator('strong')).toHaveText('Bold check');
    await expect(md.locator('code')).toHaveText('inline_code');
    await expect(md.locator('a[href="https://example.com/docs"]')).toHaveText('Docs link');
    await expect(md.locator('script')).toHaveCount(0);
    await expect(md).toContainText('<script>window.__xss = true;</script>');
  });

  test('running card move opens ConfirmDialog before stopping run', async ({ page }) => {
    const mock = createBoardState();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    // Click Approve on running card T-101 -> ConfirmDialog appears.
    await frame.getByRole('button', { name: 'Approve T-101' }).click();
    const dialog = frame.locator('dialog.tabby-confirm-dialog[open]');
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText('Stop active run and move?');
    await expect(dialog).toContainText('T-101 has an automated run in progress.');

    // Cancel leaves the card untouched.
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
    let log = await getHostLog();
    expect(log.toolCalls.filter((c) => c.name === 'tabby_card')).toHaveLength(0);

    // Confirming stops the run and moves T-101 with override_lease: true.
    await frame.getByRole('button', { name: 'Approve T-101' }).click();
    await expect(dialog).toBeVisible();
    await dialog.getByRole('button', { name: 'Stop Run & Move' }).click();
    await expect(dialog).toHaveCount(0);

    log = await getHostLog();
    const moveCall = log.toolCalls.find((c) => c.name === 'tabby_card' && c.arguments.action === 'move');
    expect(moveCall).toBeTruthy();
    expect(moveCall.arguments.card_ids).toEqual(['T-101']);
    expect(moveCall.arguments.column).toBe('done');
    expect(moveCall.arguments.override_lease).toBe(true);
  });

  test('Prompt delete requires inline Keep / Confirm delete guard', async ({ page }) => {
    const mock = createBoardState();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    await frame.getByRole('tab', { name: 'Prompts' }).click();
    await expect(frame.getByText('Sprint Triage')).toBeVisible();

    // Open Edit for Sprint Triage.
    const triageCard = frame.locator('article.tabby-sp-prompt-card', { hasText: 'Sprint Triage' });
    await triageCard.getByRole('button', { name: 'Edit' }).click();

    // First click on Delete opens the guard; Keep aborts deletion.
    await frame.getByRole('button', { name: 'Delete' }).click();
    const guard = frame.getByRole('group', { name: 'Confirm prompt deletion' });
    await expect(guard).toBeVisible();
    await guard.getByRole('button', { name: 'Keep' }).click();
    await expect(guard).toHaveCount(0);

    // Second click -> Confirm delete removes the prompt via tabby_config.
    await frame.getByRole('button', { name: 'Delete' }).click();
    await guard.getByRole('button', { name: 'Confirm delete' }).click();
    await expect(frame.locator('article.tabby-sp-prompt-card', { hasText: 'Sprint Triage' })).toHaveCount(0);
    await expect(frame.locator('article.tabby-sp-prompt-card', { hasText: 'Code Review' })).toBeVisible();

    const log = await getHostLog();
    const deleteCall = log.toolCalls.find(
      (c) => c.name === 'tabby_config' && c.arguments.action === 'delete_prompt',
    );
    expect(deleteCall).toBeTruthy();
    expect(deleteCall.arguments.prompt_name).toBe('Sprint Triage');
  });
});
