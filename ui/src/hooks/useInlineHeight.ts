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

import type { RefObject } from 'preact';
import { useEffect, useRef } from 'preact/hooks';
import type { TabbyClient } from '../mcp';

/**
 * Reports exact outer height of an inline mini-app without inner scrollboxes or ratcheting.
 */
export function useInlineHeight(
  rootRef: RefObject<HTMLElement>,
  client: TabbyClient,
  deps: readonly unknown[],
): void {
  const lastReportedHeightRef = useRef<number>(0);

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
  }, [rootRef, client, ...deps]);
}
