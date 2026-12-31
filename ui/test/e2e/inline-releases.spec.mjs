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

function buildSingleWorkbenchPayload() {
  return {
    surface: 'releases',
    mode: 'workbench',
    title: 'Tabby Release',
    prompt: 'Review scope and start the next release.',
    settings: { theme: 'system' },
    revision: 12,
    pending: [],
    in_progress: [],
    released: [],
    workbench: [
      {
        key: '/ws/tabby',
        name: 'tabby',
        path: '/ws/tabby',
        latest_tag: 'v0.2.0',
        ahead_count: 14,
        dirty_count: 0,
        suggested_bump: 'minor',
        suggested_version: 'v0.3.0',
        patch_version: 'v0.2.1',
        minor_version: 'v0.3.0',
        major_version: 'v1.0.0',
        target_version: 'v0.3.0',
        composing_cards: [
          { card_id: 'T-0451', title: 'Redesign release workbench', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0452', title: 'Add wave tabs', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0453', title: 'Filter non-semver tags', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0454', title: 'Persist hidden repos', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0455', title: 'Add stage steering controls', column_id: 'done', column_label: 'Done', done: true, selected: true },
          { card_id: 'T-0456', title: 'Polish dark mode tokens', column_id: 'qa', column_label: 'QA', done: false, selected: true },
        ],
        checklist: {
          working_tree_clean: true,
          dirty_count: 0,
          total_cards: 6,
          done_cards: 5,
          open_cards: 1,
          has_changelog: true,
          has_release_notes: true,
          has_visual_proof: false,
          missing_count: 1,
        },
      },
    ],
  };
}

function buildWavePayload() {
  return {
    surface: 'releases',
    mode: 'workbench',
    title: 'Cat-Verse Release Wave',
    prompt: 'Plan the next wave across three apps.',
    settings: { theme: 'system' },
    revision: 15,
    pending: [],
    in_progress: [],
    released: [],
    workbench: [
      {
        key: '/ws/tabby',
        name: 'tabby',
        path: '/ws/tabby',
        latest_tag: 'v0.2.0',
        ahead_count: 12,
        dirty_count: 0,
        suggested_bump: 'minor',
        suggested_version: 'v0.3.0',
        patch_version: 'v0.2.1',
        minor_version: 'v0.3.0',
        major_version: 'v1.0.0',
        target_version: 'v0.3.0',
        composing_cards: [
          { card_id: 'T-0461', title: 'Release Control Center', column_id: 'done', column_label: 'Done', done: true, selected: true },
        ],
        checklist: {
          working_tree_clean: true,
          dirty_count: 0,
          total_cards: 1,
          done_cards: 1,
          open_cards: 0,
          has_changelog: true,
          has_release_notes: true,
          has_visual_proof: false,
          missing_count: 0,
        },
      },
      {
        key: '/ws/speedgrapher',
        name: 'speedgrapher',
        path: '/ws/speedgrapher',
        latest_tag: 'v0.4.0',
        ahead_count: 5,
        dirty_count: 0,
        suggested_bump: 'patch',
        suggested_version: 'v0.4.1',
        patch_version: 'v0.4.1',
        minor_version: 'v0.5.0',
        major_version: 'v1.0.0',
        target_version: 'v0.4.1',
        active_card: {
          card_id: 'T-0442',
          title: 'Release speedgrapher v0.4.1',
          column_id: 'approval',
          column_label: 'Approval',
          stage: 'approval',
          needs_action: true,
          summary: 'QA passed. Narrated showcase attached.',
          media_count: 1,
          media_names: ['showcase.mp4'],
        },
        composing_cards: [
          { card_id: 'T-0439', title: 'Tighten headline scorer', column_id: 'done', column_label: 'Done', done: true, selected: true },
        ],
        checklist: {
          working_tree_clean: true,
          dirty_count: 0,
          total_cards: 1,
          done_cards: 1,
          open_cards: 0,
          has_changelog: true,
          has_release_notes: true,
          attachments: ['showcase.mp4'],
          has_visual_proof: true,
          missing_count: 0,
        },
      },
      {
        key: '/ws/ghostwriter',
        name: 'ghostwriter',
        path: '/ws/ghostwriter',
        latest_tag: 'v0.2.0',
        ahead_count: 3,
        dirty_count: 2,
        suggested_bump: 'patch',
        suggested_version: 'v0.2.1',
        patch_version: 'v0.2.1',
        minor_version: 'v0.3.0',
        major_version: 'v1.0.0',
        target_version: 'v0.2.1',
        composing_cards: [],
        checklist: {
          working_tree_clean: false,
          dirty_count: 2,
          total_cards: 0,
          done_cards: 0,
          open_cards: 0,
          has_changelog: false,
          has_release_notes: false,
          has_visual_proof: false,
          missing_count: 2,
        },
      },
    ],
  };
}

function buildPortfolioPayload() {
  return {
    surface: 'releases',
    mode: 'portfolio',
    title: 'Releases',
    prompt: 'Review active releases and pending repositories.',
    settings: { theme: 'system' },
    revision: 20,
    in_progress: [
      {
        card_id: 'T-0447',
        title: 'Release tabby v0.3.0',
        workspace_name: 'tabby',
        workspace_path: '/ws/tabby',
        target_version: 'v0.3.0',
        column_id: 'approval',
        column_label: 'Approval',
        stage: 'approval',
        needs_action: true,
        summary: 'All checks green and showcase.mp4 attached.',
        media_count: 1,
        media_names: ['showcase.mp4'],
      },
      {
        card_id: 'T-0448',
        title: 'Release dreams v0.2.0',
        workspace_name: 'dreams',
        workspace_path: '/ws/dreams',
        target_version: 'v0.2.0',
        column_id: 'ready',
        column_label: 'Ready',
        stage: 'ready',
        needs_action: true,
        summary: 'Staged in Ready.',
      },
    ],
    pending: [
      {
        name: 'paint-studio',
        path: '/ws/paint-studio',
        latest_tag: 'v0.1.0',
        ahead_count: 4,
        suggested_bump: 'minor',
        suggested_version: 'v0.2.0',
        dirty_count: 0,
        highlights: ['feat: add layer opacity slider'],
      },
      {
        name: 'sandbox-lab',
        path: '/ws/sandbox-lab',
        latest_tag: 'v0.0.1',
        ahead_count: 2,
        suggested_bump: 'patch',
        suggested_version: 'v0.0.2',
        dirty_count: 1,
        highlights: ['chore: experiment'],
      },
    ],
    released: [
      {
        name: 'kungfu',
        path: '/ws/kungfu',
        latest_tag: 'v0.9.2',
        released_at: '2026-12-20',
        ahead_count: 0,
        dirty_count: 0,
      },
    ],
  };
}

test.describe('InlineReleases Release Control Center', () => {
  test.use({ viewport: { width: 760, height: 900 } });

  test('Single-project Workbench omits tab strip, supports version picker, card pagination, checklist toggles, and sends envelope', async ({ page }) => {
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: buildSingleWorkbenchPayload(),
      autoResizeIframe: true,
    });

    await expect(frame.locator('.tabby-rel-workbench')).toBeVisible();
    // Single project omits project tab strip.
    await expect(frame.locator('.tabby-rel-wave-tabs')).toHaveCount(0);

    // Pagination: 6 cards -> 2 pages of 5 and 1.
    await expect(frame.locator('.tabby-rel-comp-row')).toHaveCount(5);
    await expect(frame.locator('.tabby-inline-page-info')).toHaveText('1/2');

    // Switch to page 2 and uncheck T-0456 (the open QA card) -> checklist & missing_count update live!
    await expect(frame.locator('.tabby-rel-wb-section').first()).toContainText('1 item to check');
    await frame.getByRole('button', { name: 'Next' }).click();
    await expect(frame.locator('.tabby-rel-comp-row')).toHaveCount(1);
    await frame.locator('.tabby-rel-comp-row input[type="checkbox"]').uncheck();
    await expect(frame.locator('.tabby-rel-checklist')).toContainText('All 5 Done');
    await expect(frame.locator('.tabby-rel-wb-section').first()).toContainText('All checks green');

    // Enter custom version, toggle showcase requirement, pick Start release now, and send.
    await frame.getByLabel('Custom version for tabby').fill('v0.3.0-rc1');
    await frame.getByLabel('Record narrated showcase video').check();
    await frame.getByRole('button', { name: 'Start release now' }).click();
    await frame.getByRole('button', { name: /Send release plan \(1\)/ }).click();

    await expect(frame.locator('.tabby-inline-receipt')).toContainText('Release plan sent');
    const log = await getHostLog();
    expect(log.messages).toHaveLength(1);
    const env = log.messages[0].text;
    expect(env).toContain('[Tabby · Releases]');
    expect(env).toContain('- tabby: Start release now (v0.2.0 -> v0.3.0-rc1, 14 commits) [/ws/tabby]');
    expect(env).toContain('Requirements: Record narrated showcase video');
    expect(env).not.toContain('T-0456');
  });

  test('Multi-project Wave renders one tab per project, preserves selections across tabs, and submits batch envelope', async ({ page }) => {
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: buildWavePayload(),
      autoResizeIframe: true,
    });

    const waveTabs = frame.locator('.tabby-rel-wave-tab');
    await expect(waveTabs).toHaveCount(3);

    // Tab 1 (tabby): pick Start release now.
    await frame.getByRole('button', { name: 'Start release now' }).click();

    // Tab 2 (speedgrapher, in Approval): pick Ship (Deploy), verify Reset is scoped to active tab only, then re-pick.
    await waveTabs.nth(1).click();
    await expect(frame.locator('.tabby-rel-stage-banner')).toContainText('showcase.mp4');
    await frame.getByRole('button', { name: 'Ship (Deploy)' }).click();
    await expect(frame.getByRole('button', { name: 'Send release plan (2)' })).toBeVisible();
    await frame.getByRole('button', { name: 'Reset' }).click();
    // Tab 1's decision must remain intact (1 action left).
    await expect(frame.getByRole('button', { name: 'Send release plan (1)' })).toBeVisible();
    await frame.getByRole('button', { name: 'Ship (Deploy)' }).click();

    // Tab 3 (ghostwriter, dirty tree): pick Discuss.
    await waveTabs.nth(2).click();
    await expect(frame.locator('.tabby-rel-checklist')).toContainText('Dirty (2 files)');
    await frame.getByRole('button', { name: 'Discuss' }).click();

    // Batch submit all 3 decisions at once.
    await frame.getByRole('button', { name: 'Send release plan (3)' }).click();
    await expect(frame.locator('.tabby-inline-receipt')).toContainText('Release plan sent');

    const log = await getHostLog();
    expect(log.messages).toHaveLength(1);
    const env = log.messages[0].text;
    expect(env).toContain('Release Wave (3 projects):');
    expect(env).toContain('- tabby: Start release now');
    expect(env).toContain('- speedgrapher: Ship (Deploy)');
    expect(env).toContain('- ghostwriter: Discuss');
  });

  test('Portfolio Snapshot defaults to In Progress when action needed, supports stage-aware steering, Hide, and Light/Dark themes', async ({ page }) => {
    const { frame, setHostTheme, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: buildPortfolioPayload(),
      autoResizeIframe: true,
      theme: 'light',
    });

    // Defaults to In Progress because T-0447 is in Approval and T-0448 is in Ready.
    const inProgressTab = frame.getByRole('tab', { name: /In Progress/ });
    await expect(inProgressTab).toHaveAttribute('aria-selected', 'true');

    // Request rework on T-0447 -> Send stays disabled until inline reason is entered.
    const row447 = frame.locator('li.tabby-inline-row', { hasText: 'T-0447' });
    await row447.getByRole('button', { name: 'Rework' }).click();
    const sendBtn = frame.getByRole('button', { name: /Send release plan/ });
    await expect(sendBtn).toBeDisabled();
    await row447.getByLabel('Rework reason for T-0447').fill('Refresh release notes.');
    await expect(sendBtn).toBeEnabled();

    // Switch to Pending tab, pick Minor on paint-studio and Hide on sandbox-lab.
    await frame.getByRole('tab', { name: /Pending/ }).click();
    await frame.locator('li.tabby-inline-row', { hasText: 'paint-studio' }).getByRole('button', { name: 'Minor' }).click();
    await frame.locator('li.tabby-inline-row', { hasText: 'sandbox-lab' }).getByRole('button', { name: 'Hide' }).click();

    // Verify Dark theme switches cleanly without errors.
    await setHostTheme('dark');
    await expect(frame.locator('html')).toHaveAttribute('data-theme', 'dark');

    await sendBtn.click();
    await expect(frame.locator('.tabby-inline-receipt')).toContainText('Release plan sent');

    const log = await getHostLog();
    expect(log.messages).toHaveLength(1);
    const env = log.messages[0].text;
    expect(env).toContain('Request rework (1):');
    expect(env).toContain('Reason: Refresh release notes.');
    expect(env).toContain('Minor release (1):');
    expect(env).toContain('Hide from Releases (1):');
    expect(env).toContain('- sandbox-lab [/ws/sandbox-lab]');
  });

  test('Settings modal displays and unhides excluded_release_workspaces with 1:1 parity', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 860 });
    const mock = createBoardState();
    const boot = mock.buildBootPayload();
    boot.settings.excluded_release_workspaces = ['sandbox-lab', 'legacy-fork'];

    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: boot,
      onToolCall: mock.handleToolCall,
      theme: 'light',
    });

    await frame.getByRole('button', { name: 'Settings' }).click();
    const dialog = frame.locator('dialog.tabby-settings-dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText('Hidden release repositories');
    await expect(dialog).toContainText('sandbox-lab');
    await expect(dialog).toContainText('legacy-fork');

    // Unhide sandbox-lab, add demo-scratch via Enter key (must not submit/close modal), then save.
    await dialog.locator('.tabby-settings-excluded-item', { hasText: 'sandbox-lab' }).getByRole('button', { name: 'Unhide' }).click();
    await expect(dialog.locator('.tabby-settings-excluded-item')).toHaveCount(1);
    const hideInput = dialog.getByLabel('Hide repository from Releases');
    await hideInput.fill('demo-scratch');
    await hideInput.press('Enter');
    await expect(dialog).toBeVisible();
    await expect(dialog.locator('.tabby-settings-excluded-item')).toHaveCount(2);
    await expect(dialog).toContainText('demo-scratch');
    await dialog.getByRole('button', { name: 'Save' }).click();
    await expect(dialog).not.toBeVisible();

    await expect
      .poll(async () => {
        const log = await getHostLog();
        return log.toolCalls.find((c) => c.name === 'tabby_config' && c.arguments?.action === 'update');
      })
      .toBeTruthy();

    const log = await getHostLog();
    const cfgCall = log.toolCalls.find((c) => c.name === 'tabby_config' && c.arguments?.action === 'update');
    expect(cfgCall.arguments.excluded_release_workspaces).toEqual(['legacy-fork', 'demo-scratch']);
  });
});
