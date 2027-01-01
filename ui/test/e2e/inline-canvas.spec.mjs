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

const SAFE_SVG_URI =
  'data:image/svg+xml;utf8,' +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 64"><rect x="4" y="8" width="64" height="44" rx="8" fill="#C7D2FE" stroke="#4A355E" stroke-width="2"/><text x="36" y="34" text-anchor="middle" font-size="11" fill="#2C2038">Express</text><path d="M72 30 H100" stroke="#4A355E" stroke-width="2"/><rect x="104" y="8" width="128" height="44" rx="8" fill="#86EFAC" stroke="#4A355E" stroke-width="2"/><text x="168" y="34" text-anchor="middle" font-size="11" fill="#2C2038">A2UI v1.0 Surface</text></svg>',
  );

function buildCanvasPayload() {
  return {
    surface: 'canvas',
    settings: { theme: 'system' },
    tags: [
      { name: 'project:tabby', color: '#4a356e', background: '#f0ecfa' },
      { name: 'feature', color: '#205c3f', background: '#ebf6f0' },
    ],
    revision: 12,
    canvas: {
      surfaceId: 'sprint-canvas-1',
      catalogId: 'https://tabby.danicat.dev/catalog/v1',
      title: 'Sprint Release Canvas',
      mode: 'inline',
      lockOnSend: true,
      locked: false,
      components: [
        {
          id: 'root',
          component: 'Column',
          gap: 'sm',
          children: ['hdr', 'task1', 'det1', 'tabs1', 'formCard', 'dec1', 'bar1'],
        },
        { id: 'hdr', component: 'Heading', text: { path: '/meta/headline' }, level: 2 },
        {
          id: 'task1',
          component: 'TaskCard',
          cardId: 'T-0469',
          title: 'Build tabby_canvas A2UI v1.0 inline mini-app with full wrapping title and zero 1-line ellipsis clipping',
          status: 'Approval',
          statusTone: 'info',
          workspace: 'tabby',
          tags: ['project:tabby', 'feature'],
          badges: [{ label: 'WCAG AA', tone: 'success' }],
          summary: 'Flexible inline A2UI surface for skill-driven layouts.',
          detailsSummary: 'Verification log',
          reasons: ['go test -race passed', 'Zero inner scrollboxes'],
        },
        {
          id: 'det1',
          component: 'Details',
          summary: 'View bounce notes',
          text: 'All checks passed cleanly on the first pass without clipped ellipses.',
        },
        {
          id: 'tabs1',
          component: 'Tabs',
          tabs: [
            { id: 'metrics', label: 'Metrics', children: ['chart1'] },
            { id: 'diagram', label: 'Architecture', children: ['img1', 'badImg'] },
          ],
        },
        {
          id: 'chart1',
          component: 'Chart',
          chartType: 'bar',
          title: 'Weekly Throughput',
          unit: ' cards',
          dataPath: '/metrics/weekly',
        },
        {
          id: 'img1',
          component: 'Image',
          src: SAFE_SVG_URI,
          alt: 'Express to A2UI flow diagram',
          caption: 'Sanitized inline SVG architecture sketch',
        },
        {
          id: 'badImg',
          component: 'Image',
          src: 'https://evil.example.com/tracker.png',
          alt: 'Blocked remote image',
        },
        {
          id: 'formCard',
          component: 'Card',
          title: 'Rollout Controls',
          variant: 'elevated',
          children: ['ownerField', 'pctSlider', 'pctProg'],
        },
        {
          id: 'ownerField',
          component: 'TextField',
          label: 'Release Owner',
          valuePath: '/meta/headline',
        },
        {
          id: 'pctSlider',
          component: 'Slider',
          label: 'Canary Traffic',
          valuePath: '/form/pct',
          min: 0,
          max: 100,
          step: 5,
          unit: '%',
        },
        {
          id: 'pctProg',
          component: 'Progress',
          label: 'Target Rollout',
          value: { path: '/form/pct' },
          max: 100,
          tone: 'success',
        },
        {
          id: 'dec1',
          component: 'DecisionCard',
          title: 'Rollout Strategy',
          selectionPath: '/decision/strategy',
          options: [
            {
              id: 'canary',
              label: 'Canary',
              summary: 'Roll out to 20% first',
              pros: ['Lower blast radius'],
              cons: ['Extra step'],
            },
            {
              id: 'full',
              label: 'Full Release',
              summary: 'Ship to 100% immediately',
              pros: ['Single step'],
              cons: ['Higher exposure'],
            },
          ],
        },
        {
          id: 'bar1',
          component: 'ActionBar',
          align: 'end',
          gap: 'sm',
          children: ['btnDryRun', 'btnApprove'],
        },
        {
          id: 'btnDryRun',
          component: 'Button',
          label: 'Dry Run',
          actionName: 'dry_run',
          variant: 'secondary',
          submit: false,
        },
        {
          id: 'btnApprove',
          component: 'Button',
          label: 'Approve Release',
          actionName: 'approve_release',
          variant: 'primary',
          submit: true,
        },
      ],
      dataModel: {
        meta: { headline: 'Canary Release Gate' },
        form: { pct: 25 },
        decision: { strategy: 'canary' },
        metrics: {
          weekly: [
            { label: 'W1', value: 4 },
            { label: 'W2', value: 7 },
            { label: 'W3', value: 9 },
          ],
        },
      },
    },
  };
}

async function measureContrastInFrame(page, selectors) {
  const frameEl = await page.locator('#app-frame').elementHandle();
  const contentFrame = await frameEl.contentFrame();
  return contentFrame.evaluate((selList) => {
    function parseRgba(raw) {
      const m = raw && raw.match(/rgba?\(\s*([\d.]+)[,\s]+([\d.]+)[,\s]+([\d.]+)(?:[\s,/]+([\d.]+))?\s*\)/i);
      if (!m) return null;
      return { r: Number(m[1]), g: Number(m[2]), b: Number(m[3]), a: m[4] === undefined ? 1 : Number(m[4]) };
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
      return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
    }

    const theme = document.documentElement.getAttribute('data-theme');
    const results = selList.map((sel) => {
      const el = document.querySelector(sel);
      if (!el) return { selector: sel, found: false, ratio: 0 };
      const fg = parseRgba(getComputedStyle(el).color);
      const bg = effectiveBg(el);
      const effectiveFg = fg && fg.a < 1 ? composite(fg, bg) : fg;
      return {
        selector: sel,
        found: true,
        ratio: effectiveFg ? Number(contrastRatio(effectiveFg, bg).toFixed(2)) : 0,
      };
    });
    const scrollboxes = Array.from(document.querySelectorAll('.tabby-inline-canvas *')).filter((el) => {
      const cs = getComputedStyle(el);
      return (cs.overflowY === 'auto' || cs.overflowY === 'scroll') && el.scrollHeight > el.clientHeight + 2;
    }).length;
    return { theme, results, scrollboxes };
  }, selectors);
}

test.describe('InlineCanvas', () => {
  test.use({ viewport: { width: 760, height: 1100 } });

  test('renders catalog, live /pointer bindings, safe SVG, non-locking action, and locking submit', async ({ page }) => {
    const payload = buildCanvasPayload();
    const { frame, getHostLog } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: payload,
      autoResizeIframe: true,
    });

    await expect(frame.locator('.tabby-inline-canvas')).toBeVisible();
    await expect(frame.locator('.tabby-canvas-taskcard-title')).toContainText('zero 1-line ellipsis clipping');

    // Expand Details disclosure.
    const details = frame.locator('[data-id="det1"]');
    await expect(details).not.toHaveAttribute('open', '');
    await details.locator('summary').click();
    await expect(details).toHaveAttribute('open', '');
    await expect(details).toContainText('without clipped ellipses');

    // Chart SVG renders in Metrics tab, safe SVG + blocked remote URL render in Architecture tab.
    await expect(frame.locator('.tabby-canvas-chart-svg')).toBeVisible();
    await frame.getByRole('tab', { name: 'Architecture' }).click();
    await expect(frame.locator('[data-id="img1"] img')).toBeVisible();
    await expect(frame.locator('[data-id="badImg"] .tabby-canvas-media-blocked')).toBeVisible();

    // Live reactive /pointer binding: editing TextField updates Heading live.
    const ownerInput = frame.getByLabel('Release Owner');
    await ownerInput.fill('Updated Live Heading');
    await expect(frame.locator('[data-id="hdr"]')).toHaveText('Updated Live Heading');

    // Live reactive /pointer binding: changing Slider updates Progress bar readout.
    const slider = frame.locator('[data-id="pctSlider"] input[type="range"]');
    await slider.fill('80');
    await slider.dispatchEvent('input');
    await expect(frame.locator('[data-id="pctProg"] .tabby-canvas-progress-val')).toHaveText('80%');

    // DecisionCard selection updates bound state.
    await frame.getByRole('radio', { name: /Full Release/ }).click();

    // 1. Non-locking action button dispatches [Tabby · Canvas · Action] without locking.
    await frame.getByRole('button', { name: 'Dry Run' }).click();
    await expect(frame.locator('.tabby-canvas-action-notice')).toContainText('dry_run');
    await expect(frame.getByRole('button', { name: 'Approve Release' })).toBeEnabled();

    // 2. Locking submit button dispatches [Tabby · Canvas] and locks read-only immediately.
    await frame.getByRole('button', { name: 'Approve Release' }).click();
    await expect(frame.locator('.tabby-inline-receipt')).toContainText('locked read-only');
    await expect(frame.getByRole('button', { name: 'Approve Release' })).toBeDisabled();
    await expect(ownerInput).toBeDisabled();

    const log = await getHostLog();
    expect(log.messages).toHaveLength(2);
    expect(log.messages[0].text).toContain('[Tabby · Canvas · Action]');
    expect(log.messages[0].text).toContain('Action: dry_run');
    expect(log.messages[1].text).toContain('[Tabby · Canvas]');
    expect(log.messages[1].text).toContain('Action: approve_release');
    expect(log.messages[1].text).toContain('Decision (Rollout Strategy): Full Release');
    expect(log.messages[1].text).toContain('"pct":80');
  });

  test('maintains WCAG AA contrast and zero inner scrollboxes in Light and Dark themes', async ({ page }) => {
    const payload = buildCanvasPayload();
    const { frame, setHostTheme } = await mountTabbyApp(page, server.baseUrl, {
      initialPayload: payload,
      autoResizeIframe: true,
      theme: 'light',
    });

    await expect(frame.locator('.tabby-inline-canvas')).toBeVisible();

    const selectors = [
      '.tabby-inline-title',
      '.tabby-canvas-heading',
      '.tabby-canvas-taskcard-title',
      '.tabby-canvas-taskcard-summary',
      '.tabby-canvas-details-summary',
      '.tabby-canvas-decision-opt-label',
    ];

    const light = await measureContrastInFrame(page, selectors);
    expect(light.theme).toBe('light');
    expect(light.scrollboxes).toBe(0);
    for (const item of light.results) {
      expect(item.found, `missing selector in light theme: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in light theme for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }

    await setHostTheme('dark');
    await page.waitForTimeout(80);

    const dark = await measureContrastInFrame(page, selectors);
    expect(dark.theme).toBe('dark');
    expect(dark.scrollboxes).toBe(0);
    for (const item of dark.results) {
      expect(item.found, `missing selector in dark theme: ${item.selector}`).toBe(true);
      expect(item.ratio, `low contrast in dark theme for ${item.selector}`).toBeGreaterThanOrEqual(4.5);
    }
  });
});
