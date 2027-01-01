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

import type { JSX } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  buildCanvasEnvelope,
  formatCanvasReceipt,
  getPointer,
  isSafeMediaURI,
  resolveArrayProp,
  resolveBindableNumber,
  resolveBindableString,
  setPointerImmutable,
  type CanvasComponent,
} from '../canvas';
import { IconCheck, IconFolder, TabbyLogo } from '../icons';
import type { TabbyClient } from '../mcp';
import { buildTagMap, renderTagPill } from '../tags';
import type { CanvasPayload } from '../types';

interface InlineCanvasProps {
  client: TabbyClient;
  payload: CanvasPayload;
}

const CHART_PALETTE = [
  'var(--tabby-canvas-chart-1, #7c3aed)',
  'var(--tabby-canvas-chart-2, #0d9488)',
  'var(--tabby-canvas-chart-3, #d97706)',
  'var(--tabby-canvas-chart-4, #e11d48)',
  'var(--tabby-canvas-chart-5, #2563eb)',
  'var(--tabby-canvas-chart-6, #059669)',
];

function cloneModel(model: Record<string, unknown> | undefined): Record<string, unknown> {
  if (!model) return {};
  try {
    return JSON.parse(JSON.stringify(model)) as Record<string, unknown>;
  } catch {
    return { ...model };
  }
}

function findRootIds(components: CanvasComponent[]): string[] {
  const childIds = new Set<string>();
  for (const comp of components) {
    if (Array.isArray(comp.children)) {
      for (const id of comp.children) {
        if (typeof id === 'string') childIds.add(id);
      }
    }
    if (comp.component === 'Tabs' && Array.isArray(comp.tabs)) {
      for (const rawTab of comp.tabs) {
        const tab = rawTab as { children?: unknown };
        if (Array.isArray(tab.children)) {
          for (const id of tab.children) {
            if (typeof id === 'string') childIds.add(id);
          }
        }
      }
    }
  }
  const roots = components.filter((c) => !childIds.has(c.id)).map((c) => c.id);
  if (roots.length === 0 && components.length > 0) {
    return [components[0].id];
  }
  return roots;
}

interface ChartPoint {
  label: string;
  value: number;
}

interface ChartSeries {
  name: string;
  points: ChartPoint[];
}

function normalizeChartPoints(raw: unknown[]): ChartPoint[] {
  const out: ChartPoint[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const rec = item as Record<string, unknown>;
    const label = typeof rec.label === 'string' ? rec.label : '';
    const value = Number(rec.value);
    if (label && Number.isFinite(value)) {
      out.push({ label, value });
    }
  }
  return out;
}

function formatNum(v: number, unit?: string): string {
  const rounded = Number.isInteger(v) ? String(v) : v.toFixed(1);
  return unit ? `${rounded}${unit}` : rounded;
}

function polarToCartesian(cx: number, cy: number, r: number, angleDeg: number): { x: number; y: number } {
  const rad = ((angleDeg - 90) * Math.PI) / 180;
  return { x: cx + r * Math.cos(rad), y: cy + r * Math.sin(rad) };
}

function describeArcSlice(
  cx: number,
  cy: number,
  outerR: number,
  innerR: number,
  startDeg: number,
  endDeg: number,
): string {
  const sweep = Math.min(359.99, Math.max(0.01, endDeg - startDeg));
  const largeArc = sweep > 180 ? 1 : 0;
  const oStart = polarToCartesian(cx, cy, outerR, startDeg);
  const oEnd = polarToCartesian(cx, cy, outerR, startDeg + sweep);
  if (innerR <= 0) {
    return `M ${cx} ${cy} L ${oStart.x} ${oStart.y} A ${outerR} ${outerR} 0 ${largeArc} 1 ${oEnd.x} ${oEnd.y} Z`;
  }
  const iStart = polarToCartesian(cx, cy, innerR, startDeg + sweep);
  const iEnd = polarToCartesian(cx, cy, innerR, startDeg);
  return [
    `M ${oStart.x} ${oStart.y}`,
    `A ${outerR} ${outerR} 0 ${largeArc} 1 ${oEnd.x} ${oEnd.y}`,
    `L ${iStart.x} ${iStart.y}`,
    `A ${innerR} ${innerR} 0 ${largeArc} 0 ${iEnd.x} ${iEnd.y}`,
    'Z',
  ].join(' ');
}

export function InlineCanvas({ client, payload }: InlineCanvasProps): JSX.Element {
  const rootRef = useRef<HTMLDivElement>(null);
  const lastReportedHeightRef = useRef<number>(0);

  const surface = payload.canvas;
  const [dataModel, setDataModel] = useState<Record<string, unknown>>(() =>
    cloneModel(surface.dataModel),
  );
  const [localTabs, setLocalTabs] = useState<Record<string, string>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const [locked, setLocked] = useState<boolean>(Boolean(surface.locked));
  const [receipt, setReceipt] = useState<string | null>(null);
  const [actionNotice, setActionNotice] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  useEffect(() => {
    setDataModel(cloneModel(payload.canvas.dataModel));
    setLocalTabs({});
    setCopiedId(null);
    setSending(false);
    setLocked(Boolean(payload.canvas.locked));
    setReceipt(null);
    setActionNotice(null);
    setErrorMsg(null);
  }, [payload]);

  const tagMap = useMemo(() => buildTagMap(payload.tags ?? []), [payload.tags]);

  const compById = useMemo(() => {
    const map = new Map<string, CanvasComponent>();
    for (const c of surface.components ?? []) {
      map.set(c.id, c);
    }
    return map;
  }, [surface.components]);

  const rootIds = useMemo(() => findRootIds(surface.components ?? []), [surface.components]);

  const canSend = client.canSendMessage();

  // Report dynamic height cleanly to the host without inner scrollboxes.
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const report = () => {
      const target = el.parentElement ?? el;
      const measured = Math.ceil(target.getBoundingClientRect().height);
      const nextHeight = measured > 0 ? measured + 4 : 0;
      if (nextHeight > 0 && nextHeight !== lastReportedHeightRef.current) {
        lastReportedHeightRef.current = nextHeight;
        client.reportInlineHeight(nextHeight);
      }
    };
    report();
    const raf = window.requestAnimationFrame(report);
    const ro = new ResizeObserver(report);
    ro.observe(el);
    return () => {
      window.cancelAnimationFrame(raf);
      ro.disconnect();
    };
  }, [client, payload, dataModel, localTabs, locked, receipt, actionNotice, errorMsg]);

  const updatePointer = (path: string, value: unknown) => {
    if (locked || sending) return;
    setDataModel((prev) => setPointerImmutable(prev, path, value));
    setErrorMsg(null);
  };

  const handleDispatch = async (opts: {
    actionName: string;
    payload?: Record<string, unknown> | null;
    isSubmit: boolean;
    lockOverride?: boolean;
  }) => {
    if (locked || sending) return;
    if (!canSend) {
      setErrorMsg('Chat messaging is unavailable on this surface.');
      return;
    }
    setErrorMsg(null);
    setSending(true);
    try {
      const envelope = buildCanvasEnvelope(surface, dataModel, {
        actionName: opts.actionName,
        payload: opts.payload ?? null,
        isSubmit: opts.isSubmit,
      });
      await client.sendMessage(envelope);
      const shouldLock = opts.isSubmit && (opts.lockOverride ?? surface.lockOnSend ?? true);
      if (shouldLock) {
        setLocked(true);
        setReceipt(formatCanvasReceipt(opts.actionName, true));
        setActionNotice(null);
      } else {
        setActionNotice(formatCanvasReceipt(opts.actionName, false));
      }
    } catch (err) {
      setErrorMsg(
        err instanceof Error ? err.message : 'Could not send action to chat. Try again.',
      );
    } finally {
      setSending(false);
    }
  };

  const renderChart = (comp: CanvasComponent): JSX.Element => {
    const chartType = String(comp.chartType ?? 'bar');
    const title = resolveBindableString(dataModel, comp.title);
    const subtitle = resolveBindableString(dataModel, comp.subtitle);
    const unit = typeof comp.unit === 'string' ? comp.unit : '';
    const showValues = comp.showValues !== false;
    const showLegend = comp.showLegend !== false;
    const height = typeof comp.height === 'number' ? Math.max(140, Math.min(360, comp.height)) : 200;
    const emptyText = typeof comp.emptyText === 'string' ? comp.emptyText : 'No data available.';

    const seriesList: ChartSeries[] = [];
    if (Array.isArray(comp.series)) {
      for (const rawS of comp.series) {
        if (!rawS || typeof rawS !== 'object') continue;
        const sm = rawS as Record<string, unknown>;
        const name = typeof sm.name === 'string' ? sm.name : 'Series';
        const pts = Array.isArray(sm.points) ? normalizeChartPoints(sm.points) : [];
        if (pts.length > 0) seriesList.push({ name, points: pts });
      }
    } else {
      const pts = normalizeChartPoints(resolveArrayProp(dataModel, comp.data, comp.dataPath));
      if (pts.length > 0) seriesList.push({ name: title || 'Value', points: pts });
    }

    if (seriesList.length === 0) {
      return (
        <div class="tabby-canvas-chart" data-component="Chart" data-id={comp.id}>
          {title && <div class="tabby-canvas-chart-title">{title}</div>}
          <div class="tabby-inline-empty">{emptyText}</div>
        </div>
      );
    }

    const primaryPoints = seriesList[0].points;
    const ariaLabel = `${title || chartType} chart with ${primaryPoints.length} data points`;

    if (chartType === 'pie' || chartType === 'donut') {
      const total = primaryPoints.reduce((acc, p) => acc + Math.max(0, p.value), 0) || 1;
      const size = Math.min(height, 190);
      const cx = size / 2;
      const cy = size / 2;
      const outerR = size / 2 - 10;
      const innerR = chartType === 'donut' ? outerR * 0.56 : 0;
      let cursor = 0;

      return (
        <div class="tabby-canvas-chart" data-component="Chart" data-id={comp.id}>
          {title && <div class="tabby-canvas-chart-title">{title}</div>}
          {subtitle && <div class="tabby-canvas-chart-subtitle">{subtitle}</div>}
          <div class="tabby-canvas-pie-wrap">
            <svg
              class="tabby-canvas-chart-svg tabby-canvas-pie-svg"
              viewBox={`0 0 ${size} ${size}`}
              width={size}
              height={size}
              role="img"
              aria-label={ariaLabel}
            >
              {primaryPoints.map((pt, i) => {
                const angle = (Math.max(0, pt.value) / total) * 360;
                const d = describeArcSlice(cx, cy, outerR, innerR, cursor, cursor + angle);
                cursor += angle;
                return (
                  <path
                    key={`${pt.label}-${i}`}
                    d={d}
                    fill={CHART_PALETTE[i % CHART_PALETTE.length]}
                    stroke="var(--kit-bg-elevated, #ffffff)"
                    stroke-width="2"
                  >
                    <title>{`${pt.label}: ${formatNum(pt.value, unit)}`}</title>
                  </path>
                );
              })}
              {chartType === 'donut' && (
                <text
                  x={cx}
                  y={cy + 4}
                  text-anchor="middle"
                  class="tabby-canvas-chart-center"
                >
                  {formatNum(total, unit)}
                </text>
              )}
            </svg>
            {showLegend && (
              <ul class="tabby-canvas-chart-legend" role="list">
                {primaryPoints.map((pt, i) => {
                  const pct = Math.round((Math.max(0, pt.value) / total) * 100);
                  return (
                    <li key={`${pt.label}-${i}`} class="tabby-canvas-legend-item">
                      <span
                        class="tabby-canvas-legend-swatch"
                        style={{ backgroundColor: CHART_PALETTE[i % CHART_PALETTE.length] }}
                      />
                      <span class="tabby-canvas-legend-label">{pt.label}</span>
                      <span class="tabby-canvas-legend-val">
                        {formatNum(pt.value, unit)} ({pct}%)
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        </div>
      );
    }

    if (chartType === 'horizontalBar') {
      const maxVal = Math.max(1, ...primaryPoints.map((p) => Math.abs(p.value)));
      const rowH = 30;
      const svgH = Math.max(100, primaryPoints.length * rowH + 16);
      const vbW = 480;
      const labelW = 120;
      const valueW = 60;
      const plotW = vbW - labelW - valueW - 12;

      return (
        <div class="tabby-canvas-chart" data-component="Chart" data-id={comp.id}>
          {title && <div class="tabby-canvas-chart-title">{title}</div>}
          {subtitle && <div class="tabby-canvas-chart-subtitle">{subtitle}</div>}
          <svg
            class="tabby-canvas-chart-svg"
            viewBox={`0 0 ${vbW} ${svgH}`}
            role="img"
            aria-label={ariaLabel}
          >
            {primaryPoints.map((pt, i) => {
              const y = 8 + i * rowH;
              const barW = Math.max(2, (Math.max(0, pt.value) / maxVal) * plotW);
              return (
                <g key={`${pt.label}-${i}`}>
                  <text x={labelW - 8} y={y + 16} text-anchor="end" class="tabby-canvas-chart-label">
                    {pt.label}
                  </text>
                  <rect
                    x={labelW}
                    y={y + 4}
                    width={barW}
                    height={18}
                    rx={4}
                    fill={CHART_PALETTE[i % CHART_PALETTE.length]}
                  >
                    <title>{`${pt.label}: ${formatNum(pt.value, unit)}`}</title>
                  </rect>
                  {showValues && (
                    <text x={labelW + barW + 6} y={y + 16} class="tabby-canvas-chart-val">
                      {formatNum(pt.value, unit)}
                    </text>
                  )}
                </g>
              );
            })}
          </svg>
        </div>
      );
    }

    // Vertical bar or line chart (single or multi-series).
    const vbW = 480;
    const vbH = height;
    const padL = 42;
    const padR = 16;
    const padT = 22;
    const padB = 30;
    const plotW = vbW - padL - padR;
    const plotH = vbH - padT - padB;
    const allVals = seriesList.flatMap((s) => s.points.map((p) => p.value));
    const maxVal = Math.max(1, ...allVals);
    const minVal = Math.min(0, ...allVals);
    const span = maxVal - minVal || 1;
    const yFor = (v: number) => padT + plotH - ((v - minVal) / span) * plotH;
    const zeroY = yFor(0);
    const labels = primaryPoints.map((p) => p.label);

    return (
      <div class="tabby-canvas-chart" data-component="Chart" data-id={comp.id}>
        {title && <div class="tabby-canvas-chart-title">{title}</div>}
        {subtitle && <div class="tabby-canvas-chart-subtitle">{subtitle}</div>}
        <svg
          class="tabby-canvas-chart-svg"
          viewBox={`0 0 ${vbW} ${vbH}`}
          role="img"
          aria-label={ariaLabel}
        >
          {/* Grid lines */}
          {[0, 0.5, 1].map((frac) => {
            const val = minVal + span * frac;
            const y = yFor(val);
            return (
              <g key={frac}>
                <line x1={padL} y1={y} x2={vbW - padR} y2={y} class="tabby-canvas-chart-grid" />
                <text x={padL - 6} y={y + 4} text-anchor="end" class="tabby-canvas-chart-axis">
                  {formatNum(val)}
                </text>
              </g>
            );
          })}

          {chartType === 'line' ? (
            seriesList.map((s, si) => {
              const color = CHART_PALETTE[si % CHART_PALETTE.length];
              const step = labels.length > 1 ? plotW / (labels.length - 1) : 0;
              const coords = s.points.map((pt, pi) => ({
                x: labels.length > 1 ? padL + pi * step : padL + plotW / 2,
                y: yFor(pt.value),
                pt,
              }));
              const pathD = coords.map((c, idx) => `${idx === 0 ? 'M' : 'L'} ${c.x} ${c.y}`).join(' ');
              return (
                <g key={s.name}>
                  <path d={pathD} fill="none" stroke={color} stroke-width="2.5" stroke-linejoin="round" />
                  {coords.map((c, ci) => (
                    <g key={ci}>
                      <circle cx={c.x} cy={c.y} r="4" fill={color}>
                        <title>{`${s.name} · ${c.pt.label}: ${formatNum(c.pt.value, unit)}`}</title>
                      </circle>
                      {showValues && seriesList.length === 1 && (
                        <text x={c.x} y={c.y - 8} text-anchor="middle" class="tabby-canvas-chart-val">
                          {formatNum(c.pt.value, unit)}
                        </text>
                      )}
                    </g>
                  ))}
                </g>
              );
            })
          ) : (
            labels.map((lbl, li) => {
              const groupW = plotW / Math.max(1, labels.length);
              const innerW = Math.max(8, groupW - 12);
              const barW = Math.max(6, innerW / Math.max(1, seriesList.length) - 2);
              const groupX = padL + li * groupW + (groupW - innerW) / 2;
              return (
                <g key={`${lbl}-${li}`}>
                  {seriesList.map((s, si) => {
                    const pt = s.points[li];
                    if (!pt) return null;
                    const yTop = Math.min(zeroY, yFor(pt.value));
                    const barH = Math.max(2, Math.abs(zeroY - yFor(pt.value)));
                    const x = groupX + si * (barW + 2);
                    const color =
                      seriesList.length === 1
                        ? CHART_PALETTE[li % CHART_PALETTE.length]
                        : CHART_PALETTE[si % CHART_PALETTE.length];
                    return (
                      <g key={s.name}>
                        <rect x={x} y={yTop} width={barW} height={barH} rx={3} fill={color}>
                          <title>{`${pt.label}: ${formatNum(pt.value, unit)}`}</title>
                        </rect>
                        {showValues && seriesList.length === 1 && (
                          <text
                            x={x + barW / 2}
                            y={yTop - 5}
                            text-anchor="middle"
                            class="tabby-canvas-chart-val"
                          >
                            {formatNum(pt.value, unit)}
                          </text>
                        )}
                      </g>
                    );
                  })}
                </g>
              );
            })
          )}

          {/* X-axis labels */}
          {labels.map((lbl, li) => {
            const x =
              chartType === 'line'
                ? labels.length > 1
                  ? padL + li * (plotW / (labels.length - 1))
                  : padL + plotW / 2
                : padL + li * (plotW / Math.max(1, labels.length)) + plotW / Math.max(1, labels.length) / 2;
            return (
              <text key={`${lbl}-${li}`} x={x} y={vbH - 8} text-anchor="middle" class="tabby-canvas-chart-axis">
                {lbl}
              </text>
            );
          })}
        </svg>

        {showLegend && seriesList.length > 1 && (
          <ul class="tabby-canvas-chart-legend is-row" role="list">
            {seriesList.map((s, si) => (
              <li key={s.name} class="tabby-canvas-legend-item">
                <span
                  class="tabby-canvas-legend-swatch"
                  style={{ backgroundColor: CHART_PALETTE[si % CHART_PALETTE.length] }}
                />
                <span class="tabby-canvas-legend-label">{s.name}</span>
              </li>
            ))}
          </ul>
        )}
      </div>
    );
  };

  const renderComponent = (id: string, depth = 0): JSX.Element | null => {
    if (depth > 20) return null;
    const comp = compById.get(id);
    if (!comp) return null;

    const kind = comp.component;
    const gapClass = comp.gap ? `gap-${String(comp.gap)}` : 'gap-sm';

    switch (kind) {
      case 'Column': {
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        const align = comp.align ? `align-${String(comp.align)}` : 'align-stretch';
        return (
          <div key={id} class={`tabby-canvas-col ${gapClass} ${align}`} data-component="Column" data-id={id}>
            {children.map((cid) => renderComponent(cid, depth + 1))}
          </div>
        );
      }

      case 'Row': {
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        const wrap = comp.wrap === false ? '' : 'is-wrap';
        const align = comp.align ? `align-${String(comp.align)}` : 'align-center';
        const justify = comp.justify ? `justify-${String(comp.justify)}` : 'justify-start';
        return (
          <div
            key={id}
            class={`tabby-canvas-row ${gapClass} ${wrap} ${align} ${justify}`}
            data-component="Row"
            data-id={id}
          >
            {children.map((cid) => renderComponent(cid, depth + 1))}
          </div>
        );
      }

      case 'Grid': {
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        const cols = Math.max(1, Math.min(4, Number(comp.columns) || 2));
        return (
          <div
            key={id}
            class={`tabby-canvas-grid cols-${cols} ${gapClass}`}
            data-component="Grid"
            data-id={id}
          >
            {children.map((cid) => renderComponent(cid, depth + 1))}
          </div>
        );
      }

      case 'Card': {
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        const title = resolveBindableString(dataModel, comp.title);
        const subtitle = resolveBindableString(dataModel, comp.subtitle);
        const badge = resolveBindableString(dataModel, comp.badge);
        const variant = String(comp.variant ?? 'default');
        return (
          <section
            key={id}
            class={`tabby-canvas-card variant-${variant}`}
            data-component="Card"
            data-id={id}
          >
            {(title || subtitle || badge) && (
              <div class="tabby-canvas-card-head">
                <div class="tabby-canvas-card-head-text">
                  {title && <h3 class="tabby-canvas-card-title">{title}</h3>}
                  {subtitle && <p class="tabby-canvas-card-subtitle">{subtitle}</p>}
                </div>
                {badge && <span class="tabby-canvas-badge tone-info">{badge}</span>}
              </div>
            )}
            <div class="tabby-canvas-col gap-sm">
              {children.map((cid) => renderComponent(cid, depth + 1))}
            </div>
          </section>
        );
      }

      case 'Tabs': {
        const tabs = Array.isArray(comp.tabs)
          ? (comp.tabs as Array<{ id: string; label: string; children?: string[] }>)
          : [];
        if (tabs.length === 0) return null;
        const activeTabPath = typeof comp.activeTabPath === 'string' ? comp.activeTabPath : '';
        const boundTab = activeTabPath ? String(getPointer(dataModel, activeTabPath) ?? '') : '';
        const activeId =
          (boundTab && tabs.some((t) => t.id === boundTab) && boundTab) ||
          (localTabs[id] && tabs.some((t) => t.id === localTabs[id]) && localTabs[id]) ||
          tabs[0].id;
        const activeTab = tabs.find((t) => t.id === activeId) ?? tabs[0];

        return (
          <div key={id} class="tabby-canvas-tabs" data-component="Tabs" data-id={id}>
            <div class="tabby-inline-tabs" role="tablist">
              {tabs.map((tab) => {
                const selected = tab.id === activeTab.id;
                return (
                  <button
                    key={tab.id}
                    type="button"
                    role="tab"
                    aria-selected={selected}
                    class={`tabby-inline-tab${selected ? ' is-active' : ''}`}
                    onClick={() => {
                      if (activeTabPath && !locked) {
                        updatePointer(activeTabPath, tab.id);
                      } else {
                        setLocalTabs((prev) => ({ ...prev, [id]: tab.id }));
                      }
                    }}
                  >
                    {tab.label}
                  </button>
                );
              })}
            </div>
            <div class="tabby-canvas-tabpanel tabby-canvas-col gap-sm" role="tabpanel">
              {(activeTab.children ?? []).map((cid) => renderComponent(cid, depth + 1))}
            </div>
          </div>
        );
      }

      case 'Divider': {
        const label = typeof comp.label === 'string' ? comp.label : '';
        const spacing = String(comp.spacing ?? 'md');
        return (
          <div
            key={id}
            class={`tabby-canvas-divider spacing-${spacing}`}
            role="separator"
            data-component="Divider"
            data-id={id}
          >
            <span class="tabby-canvas-divider-line" />
            {label && <span class="tabby-canvas-divider-label">{label}</span>}
            <span class="tabby-canvas-divider-line" />
          </div>
        );
      }

      case 'Callout': {
        const title = resolveBindableString(dataModel, comp.title);
        const text = resolveBindableString(dataModel, comp.text);
        const tone = String(comp.tone ?? 'info');
        return (
          <div
            key={id}
            class={`tabby-canvas-callout tone-${tone}`}
            role="note"
            data-component="Callout"
            data-id={id}
          >
            {title && <strong class="tabby-canvas-callout-title">{title}</strong>}
            <p class="tabby-canvas-callout-text">{text}</p>
          </div>
        );
      }

      case 'Details': {
        const summary = resolveBindableString(dataModel, comp.summary);
        const text = resolveBindableString(dataModel, comp.text);
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        return (
          <details
            key={id}
            class="tabby-canvas-details"
            open={Boolean(comp.open)}
            data-component="Details"
            data-id={id}
          >
            <summary class="tabby-canvas-details-summary">{summary}</summary>
            <div class="tabby-canvas-details-body">
              {text && <p class="tabby-canvas-text variant-body">{text}</p>}
              {children.length > 0 && (
                <div class="tabby-canvas-col gap-sm">
                  {children.map((cid) => renderComponent(cid, depth + 1))}
                </div>
              )}
            </div>
          </details>
        );
      }

      case 'Heading': {
        const text = resolveBindableString(dataModel, comp.text);
        const level = Math.max(1, Math.min(4, Number(comp.level) || 2));
        const cls = `tabby-canvas-heading level-${level}`;
        if (level === 1) return <h1 key={id} class={cls} data-component="Heading" data-id={id}>{text}</h1>;
        if (level === 2) return <h2 key={id} class={cls} data-component="Heading" data-id={id}>{text}</h2>;
        if (level === 3) return <h3 key={id} class={cls} data-component="Heading" data-id={id}>{text}</h3>;
        return <h4 key={id} class={cls} data-component="Heading" data-id={id}>{text}</h4>;
      }

      case 'Text': {
        const text = resolveBindableString(dataModel, comp.text);
        const variant = String(comp.variant ?? 'body');
        const tone = String(comp.tone ?? 'default');
        return (
          <p
            key={id}
            class={`tabby-canvas-text variant-${variant} tone-${tone}`}
            data-component="Text"
            data-id={id}
          >
            {text}
          </p>
        );
      }

      case 'Badge': {
        const label = resolveBindableString(dataModel, comp.label);
        const tone = String(comp.tone ?? 'default');
        return (
          <span
            key={id}
            class={`tabby-canvas-badge tone-${tone}`}
            data-component="Badge"
            data-id={id}
          >
            {label}
          </span>
        );
      }

      case 'List': {
        const title = typeof comp.title === 'string' ? comp.title : '';
        const items = resolveArrayProp(dataModel, comp.items, comp.itemsPath);
        const ordered = Boolean(comp.ordered);
        const emptyText = typeof comp.emptyText === 'string' ? comp.emptyText : 'No items.';
        const listNodes = items.map((item, idx) => {
          if (typeof item === 'string') {
            return <li key={idx} class="tabby-canvas-list-item">{item}</li>;
          }
          const rec = item as Record<string, unknown>;
          return (
            <li key={idx} class="tabby-canvas-list-item">
              <div class="tabby-canvas-list-row">
                <span class="tabby-canvas-list-title">{String(rec.title ?? '')}</span>
                {typeof rec.badge === 'string' && rec.badge && (
                  <span class="tabby-canvas-badge tone-default">{rec.badge}</span>
                )}
              </div>
              {typeof rec.subtitle === 'string' && rec.subtitle && (
                <p class="tabby-canvas-list-sub">{rec.subtitle}</p>
              )}
            </li>
          );
        });
        return (
          <div key={id} class="tabby-canvas-list-wrap" data-component="List" data-id={id}>
            {title && <div class="tabby-canvas-section-label">{title}</div>}
            {items.length === 0 ? (
              <div class="tabby-inline-empty">{emptyText}</div>
            ) : ordered ? (
              <ol class="tabby-canvas-list is-ordered">{listNodes}</ol>
            ) : (
              <ul class="tabby-canvas-list">{listNodes}</ul>
            )}
          </div>
        );
      }

      case 'Table': {
        const title = typeof comp.title === 'string' ? comp.title : '';
        const columns = Array.isArray(comp.columns)
          ? (comp.columns as Array<{ key: string; label: string; align?: string }>)
          : [];
        const rows = resolveArrayProp(dataModel, comp.rows, comp.rowsPath) as Array<Record<string, unknown>>;
        const emptyText = typeof comp.emptyText === 'string' ? comp.emptyText : 'No rows.';
        return (
          <div key={id} class="tabby-canvas-table-wrap" data-component="Table" data-id={id}>
            {title && <div class="tabby-canvas-section-label">{title}</div>}
            {rows.length === 0 ? (
              <div class="tabby-inline-empty">{emptyText}</div>
            ) : (
              <table class="tabby-canvas-table">
                <thead>
                  <tr>
                    {columns.map((col) => (
                      <th key={col.key} class={`align-${col.align ?? 'left'}`}>
                        {col.label}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row, ri) => (
                    <tr key={ri}>
                      {columns.map((col) => {
                        const cell = row?.[col.key];
                        return (
                          <td key={col.key} class={`align-${col.align ?? 'left'}`}>
                            {cell === undefined || cell === null ? '' : String(cell)}
                          </td>
                        );
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        );
      }

      case 'KeyValue': {
        const title = typeof comp.title === 'string' ? comp.title : '';
        const layout = String(comp.layout ?? 'stacked');
        const items = resolveArrayProp(dataModel, comp.items, comp.itemsPath) as Array<Record<string, unknown>>;
        return (
          <div key={id} class="tabby-canvas-kv-wrap" data-component="KeyValue" data-id={id}>
            {title && <div class="tabby-canvas-section-label">{title}</div>}
            <dl class={`tabby-canvas-kv layout-${layout}`}>
              {items.map((item, idx) => (
                <div key={idx} class="tabby-canvas-kv-item">
                  <dt class="tabby-canvas-kv-key">{String(item?.key ?? '')}</dt>
                  <dd class="tabby-canvas-kv-val">
                    {resolveBindableString(dataModel, item?.value)}
                  </dd>
                </div>
              ))}
            </dl>
          </div>
        );
      }

      case 'Progress': {
        const label = resolveBindableString(dataModel, comp.label);
        const maxVal = Math.max(1, Number(comp.max) || 100);
        const rawVal = resolveBindableNumber(dataModel, comp.value, comp.valuePath);
        const clamped = Math.max(0, Math.min(maxVal, rawVal));
        const pct = Math.round((clamped / maxVal) * 100);
        const showValue = comp.showValue !== false;
        const tone = String(comp.tone ?? 'default');
        return (
          <div key={id} class="tabby-canvas-progress" data-component="Progress" data-id={id}>
            {(label || showValue) && (
              <div class="tabby-canvas-progress-head">
                <span class="tabby-canvas-progress-label">{label}</span>
                {showValue && <span class="tabby-canvas-progress-val">{pct}%</span>}
              </div>
            )}
            <div
              class={`tabby-canvas-progress-track tone-${tone}`}
              role="progressbar"
              aria-label={label || 'Progress'}
              aria-valuemin={0}
              aria-valuemax={maxVal}
              aria-valuenow={clamped}
            >
              <div class="tabby-canvas-progress-fill" style={{ width: `${pct}%` }} />
            </div>
          </div>
        );
      }

      case 'CodeBlock': {
        const code = resolveBindableString(dataModel, comp.code);
        const language = typeof comp.language === 'string' ? comp.language : '';
        const title = typeof comp.title === 'string' ? comp.title : '';
        const copyable = comp.copyable !== false;
        return (
          <div key={id} class="tabby-canvas-code" data-component="CodeBlock" data-id={id}>
            {(title || language || copyable) && (
              <div class="tabby-canvas-code-head">
                <span class="tabby-canvas-code-meta">
                  {title || language || 'Code'}
                </span>
                {copyable && (
                  <button
                    type="button"
                    class="tabby-inline-link-btn"
                    onClick={() => {
                      void navigator.clipboard?.writeText(code);
                      setCopiedId(id);
                      window.setTimeout(() => setCopiedId((cur) => (cur === id ? null : cur)), 1800);
                    }}
                  >
                    {copiedId === id ? 'Copied' : 'Copy'}
                  </button>
                )}
              </div>
            )}
            <pre class="tabby-canvas-code-pre">
              <code>{code}</code>
            </pre>
          </div>
        );
      }

      case 'Chart':
        return renderChart(comp);

      case 'Image': {
        const src = resolveBindableString(dataModel, comp.src);
        const alt = String(comp.alt ?? '');
        const caption = resolveBindableString(dataModel, comp.caption);
        const fit = String(comp.fit ?? 'contain');
        const safe = isSafeMediaURI(src);
        return (
          <figure key={id} class="tabby-canvas-media" data-component="Image" data-id={id}>
            {safe ? (
              <div class="tabby-canvas-media-frame">
                <img src={src} alt={alt} class={`tabby-canvas-img fit-${fit}`} />
              </div>
            ) : (
              <div class="tabby-canvas-media-blocked" role="alert">
                Blocked unsafe Image URL (only safe data:, blob:, or loopback URIs are permitted).
              </div>
            )}
            {caption && <figcaption class="tabby-canvas-caption">{caption}</figcaption>}
          </figure>
        );
      }

      case 'Video': {
        const src = resolveBindableString(dataModel, comp.src);
        const alt = String(comp.alt ?? '');
        const poster = typeof comp.poster === 'string' && isSafeMediaURI(comp.poster) ? comp.poster : '';
        const title = typeof comp.title === 'string' ? comp.title : '';
        const caption = typeof comp.caption === 'string' ? comp.caption : '';
        const safe = isSafeMediaURI(src);
        return (
          <figure key={id} class="tabby-canvas-media" data-component="Video" data-id={id}>
            {title && <div class="tabby-canvas-section-label">{title}</div>}
            {safe ? (
              <div class="tabby-canvas-media-frame">
                <video src={src} poster={poster || undefined} controls aria-label={alt} class="tabby-canvas-video" />
              </div>
            ) : (
              <div class="tabby-canvas-media-blocked" role="alert">
                Blocked unsafe Video URL.
              </div>
            )}
            {caption && <figcaption class="tabby-canvas-caption">{caption}</figcaption>}
          </figure>
        );
      }

      case 'Audio': {
        const src = resolveBindableString(dataModel, comp.src);
        const alt = String(comp.alt ?? '');
        const title = typeof comp.title === 'string' ? comp.title : '';
        const caption = typeof comp.caption === 'string' ? comp.caption : '';
        const safe = isSafeMediaURI(src);
        return (
          <figure key={id} class="tabby-canvas-media" data-component="Audio" data-id={id}>
            {title && <div class="tabby-canvas-section-label">{title}</div>}
            {safe ? (
              <audio src={src} controls aria-label={alt} class="tabby-canvas-audio" />
            ) : (
              <div class="tabby-canvas-media-blocked" role="alert">
                Blocked unsafe Audio URL.
              </div>
            )}
            {caption && <figcaption class="tabby-canvas-caption">{caption}</figcaption>}
          </figure>
        );
      }

      case 'TextField': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const raw = getPointer(dataModel, path);
        const val = raw === undefined || raw === null ? '' : String(raw);
        const inputType = String(comp.inputType ?? 'text');
        const placeholder = typeof comp.placeholder === 'string' ? comp.placeholder : '';
        const helperText = typeof comp.helperText === 'string' ? comp.helperText : '';
        return (
          <label key={id} class="tabby-canvas-field" data-component="TextField" data-id={id}>
            <span class="tabby-canvas-field-label">{label}</span>
            <input
              type={inputType}
              class="kit-input tabby-canvas-input"
              value={val}
              placeholder={placeholder}
              required={Boolean(comp.required)}
              disabled={locked || sending}
              onInput={(e) => {
                const rawVal = (e.target as HTMLInputElement).value;
                updatePointer(path, inputType === 'number' && rawVal !== '' ? Number(rawVal) : rawVal);
              }}
            />
            {helperText && <span class="tabby-canvas-helper">{helperText}</span>}
          </label>
        );
      }

      case 'TextArea': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const raw = getPointer(dataModel, path);
        const val = raw === undefined || raw === null ? '' : String(raw);
        const rows = Math.max(2, Math.min(12, Number(comp.rows) || 3));
        const placeholder = typeof comp.placeholder === 'string' ? comp.placeholder : '';
        const helperText = typeof comp.helperText === 'string' ? comp.helperText : '';
        return (
          <label key={id} class="tabby-canvas-field" data-component="TextArea" data-id={id}>
            <span class="tabby-canvas-field-label">{label}</span>
            <textarea
              class="kit-input tabby-canvas-textarea"
              rows={rows}
              value={val}
              placeholder={placeholder}
              required={Boolean(comp.required)}
              disabled={locked || sending}
              onInput={(e) => updatePointer(path, (e.target as HTMLTextAreaElement).value)}
            />
            {helperText && <span class="tabby-canvas-helper">{helperText}</span>}
          </label>
        );
      }

      case 'Select': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const raw = getPointer(dataModel, path);
        const val = raw === undefined || raw === null ? '' : String(raw);
        const placeholder = typeof comp.placeholder === 'string' ? comp.placeholder : '';
        const helperText = typeof comp.helperText === 'string' ? comp.helperText : '';
        const options = Array.isArray(comp.options) ? comp.options : [];
        return (
          <label key={id} class="tabby-canvas-field" data-component="Select" data-id={id}>
            <span class="tabby-canvas-field-label">{label}</span>
            <select
              class="kit-input tabby-canvas-select"
              value={val}
              disabled={locked || sending}
              onChange={(e) => updatePointer(path, (e.target as HTMLSelectElement).value)}
            >
              {placeholder && <option value="">{placeholder}</option>}
              {options.map((opt, idx) => {
                if (typeof opt === 'string') {
                  return <option key={idx} value={opt}>{opt}</option>;
                }
                const rec = opt as Record<string, unknown>;
                return (
                  <option key={idx} value={String(rec.value ?? '')}>
                    {String(rec.label ?? rec.value ?? '')}
                  </option>
                );
              })}
            </select>
            {helperText && <span class="tabby-canvas-helper">{helperText}</span>}
          </label>
        );
      }

      case 'Checkbox': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const checked = Boolean(getPointer(dataModel, path));
        const desc = typeof comp.description === 'string' ? comp.description : '';
        return (
          <label key={id} class="tabby-canvas-check-row" data-component="Checkbox" data-id={id}>
            <input
              type="checkbox"
              class="tabby-inline-checkbox"
              checked={checked}
              disabled={locked || sending}
              onChange={(e) => updatePointer(path, (e.target as HTMLInputElement).checked)}
            />
            <span class="tabby-canvas-check-copy">
              <span class="tabby-canvas-field-label">{label}</span>
              {desc && <span class="tabby-canvas-helper">{desc}</span>}
            </span>
          </label>
        );
      }

      case 'Switch': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const checked = Boolean(getPointer(dataModel, path));
        const desc = typeof comp.description === 'string' ? comp.description : '';
        return (
          <div key={id} class="tabby-canvas-switch-row" data-component="Switch" data-id={id}>
            <div class="tabby-canvas-check-copy">
              <span class="tabby-canvas-field-label">{label}</span>
              {desc && <span class="tabby-canvas-helper">{desc}</span>}
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={checked}
              aria-label={label}
              disabled={locked || sending}
              class={`tabby-canvas-switch${checked ? ' is-on' : ''}`}
              onClick={() => updatePointer(path, !checked)}
            >
              <span class="tabby-canvas-switch-thumb" />
            </button>
          </div>
        );
      }

      case 'Slider': {
        const label = String(comp.label ?? '');
        const path = String(comp.valuePath ?? '');
        const min = Number(comp.min) || 0;
        const max = Number(comp.max) || 100;
        const step = Number(comp.step) || 1;
        const unit = typeof comp.unit === 'string' ? comp.unit : '';
        const raw = getPointer(dataModel, path);
        const val = typeof raw === 'number' && Number.isFinite(raw) ? raw : min;
        return (
          <label key={id} class="tabby-canvas-field" data-component="Slider" data-id={id}>
            <div class="tabby-canvas-slider-head">
              <span class="tabby-canvas-field-label">{label}</span>
              <span class="tabby-canvas-slider-val">{formatNum(val, unit)}</span>
            </div>
            <input
              type="range"
              class="tabby-canvas-slider"
              min={min}
              max={max}
              step={step}
              value={val}
              disabled={locked || sending}
              onInput={(e) => updatePointer(path, Number((e.target as HTMLInputElement).value))}
            />
          </label>
        );
      }

      case 'Button': {
        const label = String(comp.label ?? '');
        const actionName = String(comp.actionName ?? 'action');
        const variant = String(comp.variant ?? 'secondary');
        const isSubmit = Boolean(comp.submit);
        const lockOverride = typeof comp.lockOnSend === 'boolean' ? comp.lockOnSend : undefined;
        const btnPayload =
          comp.payload && typeof comp.payload === 'object' && !Array.isArray(comp.payload)
            ? (comp.payload as Record<string, unknown>)
            : null;
        const variantCls =
          variant === 'primary'
            ? 'kit-btn-primary'
            : variant === 'danger'
              ? 'kit-btn-danger'
              : variant === 'ghost'
                ? 'kit-btn-ghost'
                : '';
        return (
          <button
            key={id}
            type="button"
            class={`kit-btn ${variantCls} tabby-canvas-btn`}
            disabled={locked || sending || !canSend}
            data-component="Button"
            data-id={id}
            onClick={() =>
              void handleDispatch({
                actionName,
                payload: btnPayload,
                isSubmit,
                lockOverride,
              })
            }
          >
            {label}
          </button>
        );
      }

      case 'ActionBar': {
        const children = Array.isArray(comp.children) ? (comp.children as string[]) : [];
        const align = String(comp.align ?? 'end');
        return (
          <div
            key={id}
            class={`tabby-canvas-actionbar align-${align} ${gapClass}`}
            data-component="ActionBar"
            data-id={id}
          >
            {children.map((cid) => renderComponent(cid, depth + 1))}
          </div>
        );
      }

      case 'DecisionCard': {
        const title = String(comp.title ?? '');
        const prompt = typeof comp.prompt === 'string' ? comp.prompt : '';
        const selectionPath = String(comp.selectionPath ?? '');
        const selected = String(getPointer(dataModel, selectionPath) ?? '');
        const options = Array.isArray(comp.options)
          ? (comp.options as Array<{
              id: string;
              label: string;
              summary: string;
              pros?: string[];
              cons?: string[];
            }>)
          : [];
        return (
          <section key={id} class="tabby-canvas-decision" data-component="DecisionCard" data-id={id}>
            <div class="tabby-canvas-decision-head">
              <h3 class="tabby-canvas-card-title">{title}</h3>
              {prompt && <p class="tabby-canvas-card-subtitle">{prompt}</p>}
            </div>
            <div class="tabby-canvas-decision-grid" role="radiogroup" aria-label={title}>
              {options.map((opt) => {
                const isSelected = selected === opt.id;
                return (
                  <button
                    key={opt.id}
                    type="button"
                    role="radio"
                    aria-checked={isSelected}
                    disabled={locked || sending}
                    class={`tabby-canvas-decision-opt${isSelected ? ' is-selected' : ''}`}
                    onClick={() => updatePointer(selectionPath, opt.id)}
                  >
                    <div class="tabby-canvas-decision-opt-top">
                      <span class="tabby-canvas-decision-opt-label">{opt.label}</span>
                      {isSelected && <span class="tabby-canvas-badge tone-success">Selected</span>}
                    </div>
                    <p class="tabby-canvas-decision-summary">{opt.summary}</p>
                    {Array.isArray(opt.pros) && opt.pros.length > 0 && (
                      <ul class="tabby-canvas-procon is-pro" role="list">
                        {opt.pros.map((p, pi) => (
                          <li key={pi}>+ {p}</li>
                        ))}
                      </ul>
                    )}
                    {Array.isArray(opt.cons) && opt.cons.length > 0 && (
                      <ul class="tabby-canvas-procon is-con" role="list">
                        {opt.cons.map((c, ci) => (
                          <li key={ci}>- {c}</li>
                        ))}
                      </ul>
                    )}
                  </button>
                );
              })}
            </div>
          </section>
        );
      }

      case 'CommentBox': {
        const label = String(comp.label ?? 'Comment');
        const path = String(comp.valuePath ?? '');
        const placeholder = typeof comp.placeholder === 'string' ? comp.placeholder : 'Add your note...';
        const submitLabel = typeof comp.submitLabel === 'string' ? comp.submitLabel : 'Send';
        const actionName = typeof comp.actionName === 'string' ? comp.actionName : 'comment';
        const lockOverride = typeof comp.lockOnSend === 'boolean' ? comp.lockOnSend : undefined;
        const raw = getPointer(dataModel, path);
        const val = raw === undefined || raw === null ? '' : String(raw);
        return (
          <div key={id} class="tabby-canvas-commentbox" data-component="CommentBox" data-id={id}>
            <label class="tabby-canvas-field">
              <span class="tabby-canvas-field-label">{label}</span>
              <textarea
                class="kit-input tabby-canvas-textarea"
                rows={2}
                value={val}
                placeholder={placeholder}
                disabled={locked || sending}
                onInput={(e) => updatePointer(path, (e.target as HTMLTextAreaElement).value)}
              />
            </label>
            <div class="tabby-canvas-actionbar align-end">
              <button
                type="button"
                class="kit-btn kit-btn-primary tabby-canvas-btn"
                disabled={locked || sending || !canSend}
                onClick={() =>
                  void handleDispatch({
                    actionName,
                    isSubmit: true,
                    lockOverride,
                  })
                }
              >
                {sending ? 'Sending...' : submitLabel}
              </button>
            </div>
          </div>
        );
      }

      case 'TaskCard': {
        const cardId = resolveBindableString(dataModel, comp.cardId);
        const title = resolveBindableString(dataModel, comp.title);
        const status = resolveBindableString(dataModel, comp.status);
        const statusTone = String(comp.statusTone ?? 'info');
        const summary = resolveBindableString(dataModel, comp.summary);
        const workspace = resolveBindableString(dataModel, comp.workspace);
        const tags = Array.isArray(comp.tags) ? (comp.tags as string[]) : [];
        const badges = Array.isArray(comp.badges) ? comp.badges : [];
        const detailsSummary = resolveBindableString(dataModel, comp.detailsSummary) || 'Details';
        const details = resolveBindableString(dataModel, comp.details);
        const reasons = Array.isArray(comp.reasons) ? (comp.reasons as string[]) : [];
        const hasExpandable = Boolean(details) || reasons.length > 0;

        return (
          <article key={id} class="tabby-canvas-taskcard" data-component="TaskCard" data-id={id}>
            <div class="tabby-canvas-taskcard-top">
              <div class="tabby-canvas-taskcard-title-row">
                <span class="tabby-inline-card-id">{cardId}</span>
                <span class="tabby-canvas-taskcard-title">{title}</span>
              </div>
              {status && (
                <span class={`tabby-canvas-badge tone-${statusTone}`}>{status}</span>
              )}
            </div>

            {(workspace || tags.length > 0 || badges.length > 0) && (
              <div class="tabby-canvas-taskcard-meta">
                {workspace && (
                  <span class="tabby-review-meta-item">
                    <IconFolder size={12} />
                    <span>{workspace}</span>
                  </span>
                )}
                {tags.map((tag) =>
                  renderTagPill({
                    name: tag,
                    tagMap,
                    class: 'tabby-review-tag',
                  }),
                )}
                {badges.map((b, bi) => {
                  if (typeof b === 'string') {
                    return <span key={bi} class="tabby-canvas-badge tone-default">{b}</span>;
                  }
                  const rec = b as Record<string, unknown>;
                  const tone = typeof rec.tone === 'string' ? rec.tone : 'default';
                  return (
                    <span key={bi} class={`tabby-canvas-badge tone-${tone}`}>
                      {String(rec.label ?? '')}
                    </span>
                  );
                })}
              </div>
            )}

            {summary && <p class="tabby-canvas-taskcard-summary">{summary}</p>}

            {hasExpandable && (
              <details class="tabby-canvas-details is-nested" open={Boolean(comp.open)}>
                <summary class="tabby-canvas-details-summary">{detailsSummary}</summary>
                <div class="tabby-canvas-details-body">
                  {details && <p class="tabby-canvas-text variant-body">{details}</p>}
                  {reasons.length > 0 && (
                    <ul class="tabby-canvas-list">
                      {reasons.map((r, ri) => (
                        <li key={ri} class="tabby-canvas-list-item">{r}</li>
                      ))}
                    </ul>
                  )}
                </div>
              </details>
            )}
          </article>
        );
      }

      default:
        return null;
    }
  };

  return (
    <div
      ref={rootRef}
      class={`tabby-inline-plan tabby-inline-canvas${locked ? ' is-locked' : ''}`}
      data-surface-id={surface.surfaceId}
    >
      <header class="tabby-inline-head">
        <div class="tabby-inline-brand">
          <TabbyLogo filterId="tabby-canvas-halo" size={20} />
          <h1 class="tabby-inline-title">{surface.title || 'Tabby Canvas'}</h1>
        </div>
        {locked && (
          <span class="tabby-canvas-badge tone-success">Sent</span>
        )}
      </header>

      <div class="tabby-canvas-body tabby-canvas-col gap-sm">
        {rootIds.map((id) => renderComponent(id, 0))}
      </div>

      {errorMsg && (
        <div class="kit-notice-banner kit-notice-banner-danger tabby-inline-notice" role="alert">
          <span class="kit-notice-banner-text">{errorMsg}</span>
        </div>
      )}

      {actionNotice && !receipt && (
        <div class="tabby-canvas-action-notice" role="status">
          <IconCheck size={14} />
          <span>{actionNotice}</span>
        </div>
      )}

      {receipt && (
        <div class="tabby-inline-receipt" role="status">
          <IconCheck size={14} />
          <span>{receipt}</span>
        </div>
      )}
    </div>
  );
}
