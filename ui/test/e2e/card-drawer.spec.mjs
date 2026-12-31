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

test.describe('CardDrawer', () => {
  test.use({ viewport: { width: 1280, height: 860 } });

  test('editing running card and Save & Stop Run', async ({ page }) => {
    const mock = createBoardState();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    // Open running card T-101 from the board.
    await frame.locator('.tabby-card', { hasText: 'T-101' }).locator('.tabby-card-title').click();
    const drawer = frame.locator('aside.tabby-drawer');
    await expect(drawer).toBeVisible();
    await expect(drawer.locator('.tabby-run-banner')).toContainText('Running in Review');

    // Edit running card and click Save Changes (updates with override_lease without cancelling run).
    await drawer.getByRole('button', { name: 'Edit card' }).click();
    const titleInput = drawer.locator('form.tabby-edit-form input[type="text"]').first();
    await titleInput.fill('Ship automated UI tests (updated)');
    await drawer.getByRole('button', { name: 'Save Changes' }).click();

    await expect(drawer.locator('.tabby-drawer-title')).toHaveText('Ship automated UI tests (updated)');
    await expect(drawer.locator('.tabby-run-banner')).toBeVisible();

    let log = await getHostLog();
    const updateCalls = log.toolCalls.filter(
      (c) => c.name === 'tabby_card' && c.arguments.action === 'update',
    );
    expect(updateCalls).toHaveLength(1);
    expect(updateCalls[0].arguments.override_lease).toBe(true);
    expect(log.toolCalls.filter((c) => c.name === 'tabby_card' && c.arguments.action === 'cancel_run')).toHaveLength(0);

    // Edit running card again and click Save & Stop Run -> updates and cancels the active run.
    await drawer.getByRole('button', { name: 'Edit card' }).click();
    await titleInput.fill('Ship automated UI tests (stopped)');
    await drawer.getByRole('button', { name: 'Save & Stop Run' }).click();

    await expect(drawer.locator('.tabby-drawer-title')).toHaveText('Ship automated UI tests (stopped)');
    await expect(drawer.locator('.tabby-run-banner')).toHaveCount(0);

    log = await getHostLog();
    const cancelCalls = log.toolCalls.filter(
      (c) => c.name === 'tabby_card' && c.arguments.action === 'cancel_run',
    );
    expect(cancelCalls).toHaveLength(1);
    expect(cancelCalls[0].arguments.card_id).toBe('T-101');
  });

  test('attachment preview and confirmed deletion', async ({ page }) => {
    const mock = createBoardState();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    await frame.locator('.tabby-card', { hasText: 'T-101' }).locator('.tabby-card-title').click();
    const drawer = frame.locator('aside.tabby-drawer');
    const attachments = drawer.locator('section.tabby-proof-section');
    await expect(attachments).toContainText('qa-notes.md');

    // Open Preview modal and verify fetched markdown content renders.
    await attachments.getByRole('button', { name: 'Preview' }).click();
    const previewDialog = frame.locator('dialog.tabby-preview-dialog[open]');
    await expect(previewDialog).toBeVisible();
    await expect(previewDialog).toContainText('QA Notes');
    await expect(previewDialog).toContainText('All smoke checks verified cleanly.');

    // Close Preview modal via Escape or Close button.
    await previewDialog.getByRole('button', { name: 'Close preview' }).click();
    await expect(previewDialog).toHaveCount(0);

    // Delete attachment -> ConfirmDialog -> remove_media tool call removes it from DOM.
    await attachments.getByRole('button', { name: 'Delete qa-notes.md' }).click();
    const confirmDialog = frame.locator('dialog.tabby-confirm-dialog[open]');
    await expect(confirmDialog).toBeVisible();
    await expect(confirmDialog).toContainText('Delete attachment');
    await confirmDialog.getByRole('button', { name: 'Delete' }).click();

    await expect(confirmDialog).toHaveCount(0);
    await expect(attachments).toHaveCount(0);

    const log = await getHostLog();
    const removeCall = log.toolCalls.find(
      (c) => c.name === 'tabby_card' && c.arguments.action === 'remove_media',
    );
    expect(removeCall).toBeTruthy();
    expect(removeCall.arguments.card_id).toBe('T-101');
    expect(removeCall.arguments.media_blob_ids).toEqual(['blob-notes-md']);
  });

  test('dependency pills show blocked vs satisfied state and navigate on click', async ({ page }) => {
    const mock = createBoardState();
    const { frame } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
    });

    await frame.locator('.tabby-card', { hasText: 'T-103' }).locator('.tabby-card-title').click();
    const drawer = frame.locator('aside.tabby-drawer');
    await expect(drawer.locator('.tabby-drawer-title')).toHaveText('Refactor sidebar scroll behavior');

    const blockedPill = drawer.locator('button.tabby-dep-badge.is-blocking', {
      hasText: 'Blocked by T-104',
    });
    const satisfiedPill = drawer.locator('button.tabby-dep-badge:not(.is-blocking)', {
      hasText: 'Depends on T-105',
    });
    await expect(blockedPill).toBeVisible();
    await expect(satisfiedPill).toBeVisible();

    // Clicking a dependency pill opens the prerequisite card in the drawer.
    await blockedPill.click();
    await expect(drawer.locator('.tabby-drawer-title')).toHaveText('Fix scroll container overflow');
  });
});
