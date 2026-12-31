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

/**
 * Evaluates WCAG 2.1 contrast ratios for a list of CSS selectors inside the app iframe.
 * Walks ancestor backgrounds and composites translucent layers so real rendered colors are measured.
 */
async function measureContrastInFrame(page, selectors) {
  const frameEl = await page.locator('#app-frame').elementHandle();
  const contentFrame = await frameEl.contentFrame();
  return contentFrame.evaluate((selList) => {
    function parseRgba(raw) {
      const m = raw && raw.match(/rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:[\s,/]+([\d.]+))?\s*\)/i);
      if (!m) return null;
      return {
        r: Number(m[1]),
        g: Number(m[2]),
        b: Number(m[3]),
        a: m[4] === undefined ? 1 : Number(m[4]),
      };
    }

    function composite(fg, bg) {
      const a = fg.a + bg.a * (1 - fg.a);
      if (a === 0) return { r: 255, g: 255, b: 255, a: 1 };
      return {
        r: (fg.r * fg.a + bg.r * bg.a * (1 - fg.a)) / a,
        g: (fg.g * fg.a + bg.g * bg.a * (1 - fg.a)) / a,
        b: (fg.b * fg.a + bg.b * bg.a * (1 - fg.a)) / a,
        a,
      };
    }

    function effectiveBg(el) {
      const layers = [];
      let cur = el;
      while (cur && cur.nodeType === 1) {
        const bg = parseRgba(getComputedStyle(cur).backgroundColor);
        if (bg && bg.a > 0) {
          layers.push(bg);
          if (bg.a >= 0.999) break;
        }
        cur = cur.parentElement;
      }
      let result = { r: 255, g: 255, b: 255, a: 1 };
      for (let i = layers.length - 1; i >= 0; i--) {
        result = composite(layers[i], result);
      }
      return result;
    }

    function luminance(c) {
      const toLinear = (v) => {
        const s = v / 255;
        return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
      };
      return 0.2126 * toLinear(c.r) + 0.7152 * toLinear(c.g) + 0.0722 * toLinear(c.b);
    }

    function contrastRatio(c1, c2) {
      const l1 = luminance(c1);
      const l2 = luminance(c2);
      const hi = Math.max(l1, l2);
      const lo = Math.min(l1, l2);
      return (hi + 0.05) / (lo + 0.05);
    }

    const rootBg = effectiveBg(document.body);
    const theme = document.documentElement.getAttribute('data-theme');
    const results = [];

    for (const sel of selList) {
      const el = document.querySelector(sel);
      if (!el) {
        results.push({ selector: sel, found: false });
        continue;
      }
      const fg = parseRgba(getComputedStyle(el).color);
      const bg = effectiveBg(el);
      const effectiveFg = fg && fg.a < 1 ? composite(fg, bg) : fg;
      results.push({
        selector: sel,
        found: true,
        ratio: effectiveFg ? Number(contrastRatio(effectiveFg, bg).toFixed(2)) : 0,
      });
    }

    return {
      theme,
      rootLuminance: Number(luminance(rootBg).toFixed(3)),
      results,
    };
  }, selectors);
}

test.describe('Light and Dark theme contrast smoke checks', () => {
  test('BoardView and CardDrawer maintain WCAG AA contrast in Light and Dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 860 });
    const mock = createBoardState();
    const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
      theme: 'light',
    });

    await frame.locator('.tabby-card', { hasText: 'T-101' }).locator('.tabby-card-title').click();
    await expect(frame.locator('aside.tabby-drawer')).toBeVisible();

    const selectors = [
      '.tabby-card-title',
      '.tabby-drawer-title',
      '.tabby-drawer .tabby-card-id',
      '.tabby-run-banner strong',
      '.tabby-drawer .md h2',
    ];

    const light = await measureContrastInFrame(page, selectors);
    expect(light.theme).toBe('light');
    expect(light.rootLuminance).toBeGreaterThan(0.7);
    for (const item of light.results) {
      expect(item.found, `missing selector in light theme: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in light theme for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }

    // Switch host theme dynamically to dark and wait for CSS transitions to settle.
    await setHostTheme('dark');
    await expect
      .poll(async () => {
        const rep = await measureContrastInFrame(page, selectors);
        return (
          rep.theme === 'dark' &&
          rep.rootLuminance < 0.15 &&
          rep.results.every((r) => r.found && r.ratio >= 4.5)
        );
      })
      .toBe(true);
  });

  test('SidePaneView maintains WCAG AA contrast in Light and Dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 420, height: 820 });
    const mock = createBoardState();
    const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: mock.buildBootPayload(),
      onToolCall: mock.handleToolCall,
      theme: 'light',
    });

    await expect(frame.locator('.tabby-sidepane')).toBeVisible();

    const sidePaneSelectors = [
      '.tabby-sp-lane-title',
      '.tabby-sp-card-name',
      '.tabby-sp-col-pill',
      '.tabby-sp-search-input',
    ];

    const light = await measureContrastInFrame(page, sidePaneSelectors);
    expect(light.theme).toBe('light');
    expect(light.rootLuminance).toBeGreaterThan(0.7);
    for (const item of light.results) {
      expect(item.found, `missing selector in light: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in light for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }

    await setHostTheme('dark');
    await expect
      .poll(async () => {
        const rep = await measureContrastInFrame(page, sidePaneSelectors);
        return (
          rep.theme === 'dark' &&
          rep.rootLuminance < 0.15 &&
          rep.results.every((r) => r.found && r.ratio >= 4.5)
        );
      })
      .toBe(true);
  });

  test('InlinePlanner maintains WCAG AA contrast in Light and Dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 720, height: 800 });
    const now = '2026-12-31T12:00:00Z';
    const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
      theme: 'light',
      autoResizeIframe: true,
      initialPayload: {
        surface: 'plan',
        title: 'Sprint Planning',
        prompt: 'Choose cards for this sprint.',
        settings: { theme: 'system' },
        backlog_column_id: 'backlog',
        backlog_column_label: 'Backlog',
        ready_column_id: 'ready',
        ready_column_label: 'Ready',
        cards: [
          {
            id: 'T-301',
            title: 'Verify contrast across inline planner',
            column: 'backlog',
            tldr: 'Check title, tabs, and row contrast.',
            revision: 1,
            created_at: now,
            updated_at: now,
          },
        ],
        total_matching: 1,
        revision: 1,
      },
    });

    await expect(frame.locator('.tabby-inline-plan')).toBeVisible();

    const plannerSelectors = [
      '.tabby-inline-title',
      '.tabby-inline-tab.is-active',
      '.tabby-inline-card-title',
      '.tabby-inline-tldr',
    ];

    const light = await measureContrastInFrame(page, plannerSelectors);
    expect(light.theme).toBe('light');
    for (const item of light.results) {
      expect(item.found, `missing selector in light: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in light for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }

    await setHostTheme('dark');
    await expect
      .poll(async () => {
        const rep = await measureContrastInFrame(page, plannerSelectors);
        return (
          rep.theme === 'dark' &&
          rep.results.every((r) => r.found && r.ratio >= 4.5)
        );
      })
      .toBe(true);
  });

  test('InlineReleases Workbench maintains WCAG AA contrast in Light and Dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 760, height: 860 });
    const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
      theme: 'light',
      autoResizeIframe: true,
      initialPayload: {
        surface: 'releases',
        mode: 'workbench',
        title: 'Release Wave',
        prompt: 'Verify readiness across projects.',
        settings: { theme: 'system' },
        revision: 3,
        pending: [],
        in_progress: [],
        released: [],
        workbench: [
          {
            key: '/ws/tabby',
            name: 'tabby',
            path: '/ws/tabby',
            latest_tag: 'v0.2.0',
            ahead_count: 8,
            dirty_count: 0,
            suggested_bump: 'minor',
            suggested_version: 'v0.3.0',
            patch_version: 'v0.2.1',
            minor_version: 'v0.3.0',
            major_version: 'v1.0.0',
            target_version: 'v0.3.0',
            composing_cards: [
              {
                card_id: 'T-0461',
                title: 'Redesign Release Control Center',
                column_id: 'done',
                column_label: 'Done',
                done: true,
                selected: true,
              },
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
            key: '/ws/dreams',
            name: 'dreams',
            path: '/ws/dreams',
            latest_tag: 'v0.1.0',
            ahead_count: 2,
            dirty_count: 1,
            suggested_bump: 'patch',
            suggested_version: 'v0.1.1',
            patch_version: 'v0.1.1',
            minor_version: 'v0.2.0',
            major_version: 'v1.0.0',
            target_version: 'v0.1.1',
            composing_cards: [],
            checklist: {
              working_tree_clean: false,
              dirty_count: 1,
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
      },
    });

    await expect(frame.locator('.tabby-rel-workbench')).toBeVisible();

    const releaseSelectors = [
      '.tabby-inline-title',
      '.tabby-rel-wave-tab.is-active',
      '.tabby-rel-wb-name',
      '.tabby-rel-ver-btn.is-selected',
      '.tabby-rel-check-item strong',
      '.tabby-rel-comp-title',
    ];

    const light = await measureContrastInFrame(page, releaseSelectors);
    expect(light.theme).toBe('light');
    for (const item of light.results) {
      expect(item.found, `missing selector in light: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in light for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }

    await setHostTheme('dark');
    await expect
      .poll(async () => {
        const rep = await measureContrastInFrame(page, releaseSelectors);
        return (
          rep.theme === 'dark' &&
          rep.results.every((r) => r.found && r.ratio >= 4.5)
        );
      })
      .toBe(true);
  });
});
