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

interface IconProps {
  size?: number;
  class?: string;
}

const baseProps = (size: number, cls?: string) => ({
  viewBox: '0 0 24 24',
  width: size,
  height: size,
  fill: 'none',
  stroke: 'currentColor',
  'stroke-width': '1.75',
  'stroke-linecap': 'round' as const,
  'stroke-linejoin': 'round' as const,
  'aria-hidden': 'true' as const,
  class: cls ? `kit-icon ${cls}` : 'kit-icon',
});

/**
 * Exact Cat-Verse Tabby logo (`assets/logo.svg`) with a unique filter ID per inline copy
 * and `overflow: visible` so the Cream vinyl sticker rim never clips in Dark UI.
 */
export function TabbyLogo({ filterId, size = 24 }: { filterId: string; size?: number }): JSX.Element {
  return (
    <svg
      viewBox="0 0 128 128"
      width={size}
      height={size}
      fill="none"
      aria-hidden="true"
      style={{ overflow: 'visible', flexShrink: 0 }}
    >
      <defs>
        <filter id={filterId} x="-15%" y="-15%" width="130%" height="130%">
          <feMorphology in="SourceAlpha" operator="dilate" radius="4" result="expanded" />
          <feFlood flood-color="#FFFBF5" result="haloColor" />
          <feComposite in="haloColor" in2="expanded" operator="in" result="whiteRim" />
          <feMerge>
            <feMergeNode in="whiteRim" />
            <feMergeNode in="SourceGraphic" />
          </feMerge>
        </filter>
      </defs>
      <g filter={`url(#${filterId})`}>
        <rect x="13" y="16" width="102" height="96" rx="16" fill="#FDBA74" stroke="#4A355E" stroke-width="5.2" stroke-linejoin="round" />
        <rect x="21" y="24" width="86" height="80" rx="10" fill="#FFFBF5" stroke="#4A355E" stroke-width="3.6" stroke-linejoin="round" />
        <line x1="49.5" y1="26" x2="49.5" y2="102" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
        <line x1="78.5" y1="26" x2="78.5" y2="102" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
        <rect x="25.5" y="29" width="19.5" height="26" rx="4.5" fill="#C7D2FE" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <rect x="25.5" y="75" width="19.5" height="24" rx="4.5" fill="#FDA4AF" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <rect x="54.2" y="29" width="19.6" height="22" rx="4.5" fill="#FEF08A" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <rect x="54.2" y="77" width="19.6" height="22" rx="4.5" fill="#FEF08A" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <rect x="83" y="29" width="19.5" height="27" rx="4.5" fill="#86EFAC" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <rect x="83" y="76" width="19.5" height="23" rx="4.5" fill="#C7D2FE" stroke="#4A355E" stroke-width="3" stroke-linejoin="round" />
        <g transform="translate(64, 65)">
          <path d="M-24 -15 L-28 -36 L-9 -25 C-3 -26.5 3 -26.5 9 -25 L28 -36 L24 -15 C29 -10 31 -3 30 4 C29 19 17 28 0 28 C-17 28 -29 19 -30 4 C-31 -3 -29 -10 -24 -15 Z" fill="#FFFBF5" stroke="#FFFBF5" stroke-width="11" stroke-linejoin="round" />
          <path d="M-24 -15 L-28 -36 L-9 -25 C-3 -26.5 3 -26.5 9 -25 L28 -36 L24 -15 C29 -10 31 -3 30 4 C29 19 17 28 0 28 C-17 28 -29 19 -30 4 C-31 -3 -29 -10 -24 -15 Z" fill="#FDBA74" />
          <path d="M-21 -18 L-23 -30 L-12 -23.5 Z" fill="#FDA4AF" />
          <path d="M21 -18 L23 -30 L12 -23.5 Z" fill="#FDA4AF" />
          <path d="M-27 6 C-22 -1 -11 -1 0 -1 C11 -1 22 -1 27 6 C24 19 13 26.5 0 26.5 C-13 26.5 -24 19 -27 6 Z" fill="#FFFBF5" />
          <path d="M0 -25 L0 -13" stroke="#E0863B" stroke-width="4.2" stroke-linecap="round" />
          <path d="M-8 -23.5 L-6.5 -14.5" stroke="#E0863B" stroke-width="3.6" stroke-linecap="round" />
          <path d="M8 -23.5 L6.5 -14.5" stroke="#E0863B" stroke-width="3.6" stroke-linecap="round" />
          <path d="M-28 -4 L-20 -2.5" stroke="#E0863B" stroke-width="3.2" stroke-linecap="round" />
          <path d="M28 -4 L20 -2.5" stroke="#E0863B" stroke-width="3.2" stroke-linecap="round" />
          <path d="M-24 -15 L-28 -36 L-9 -25 C-3 -26.5 3 -26.5 9 -25 L28 -36 L24 -15 C29 -10 31 -3 30 4 C29 19 17 28 0 28 C-17 28 -29 19 -30 4 C-31 -3 -29 -10 -24 -15 Z" stroke="#4A355E" stroke-width="4.8" stroke-linejoin="round" />
          <ellipse cx="-16.5" cy="11" rx="5.2" ry="3" fill="#FDA4AF" />
          <ellipse cx="16.5" cy="11" rx="5.2" ry="3" fill="#FDA4AF" />
          <path d="M-16 3 L-11 -3 L-6 3" stroke="#4A355E" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" />
          <path d="M6 3 L11 -3 L16 3" stroke="#4A355E" stroke-width="4" stroke-linecap="round" stroke-linejoin="round" />
          <ellipse cx="0" cy="6.5" rx="2.6" ry="1.8" fill="#FDA4AF" />
          <path d="M-5.5 11 Q-2.8 14.5 0 11.2 Q2.8 14.5 5.5 11" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" stroke-linejoin="round" />
          <line x1="-35" y1="2" x2="-26" y2="3.5" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
          <line x1="-35" y1="9.5" x2="-26" y2="9" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
          <line x1="26" y1="3.5" x2="35" y2="2" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
          <line x1="26" y1="9" x2="35" y2="9.5" stroke="#4A355E" stroke-width="3.2" stroke-linecap="round" />
        </g>
      </g>
    </svg>
  );
}

export function IconPlus({ size = 16, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <line x1="12" y1="5" x2="12" y2="19" />
      <line x1="5" y1="12" x2="19" y2="12" />
    </svg>
  );
}

export function IconSettings({ size = 16, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.604.852.997 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </svg>
  );
}

export function IconClose({ size = 16, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <line x1="18" y1="6" x2="6" y2="18" />
      <line x1="6" y1="6" x2="18" y2="18" />
    </svg>
  );
}

export function IconPlay({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polygon points="6 4 20 12 6 20 6 4" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconPause({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="6" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none" />
      <rect x="14" y="4" width="4" height="16" rx="1" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconStop({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="5" y="5" width="14" height="14" rx="2" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconCheck({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="20 6 9 17 4 12" />
    </svg>
  );
}

export function IconAlert({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
      <line x1="12" y1="9" x2="12" y2="13" />
      <line x1="12" y1="17" x2="12.01" y2="17" />
    </svg>
  );
}

export function IconRefresh({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M21 12a9 9 0 1 1-2.64-6.36" />
      <polyline points="21 3 21 9 15 9" />
    </svg>
  );
}

export function IconEdit({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M12 20h9" />
      <path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z" />
    </svg>
  );
}

export function IconTrash({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="3 6 5 6 21 6" />
      <path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6" />
      <path d="M10 11v6" />
      <path d="M14 11v6" />
      <path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2" />
    </svg>
  );
}

export function IconBoard({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="3" y="4" width="18" height="16" rx="2" />
      <line x1="9" y1="4" x2="9" y2="20" />
      <line x1="15" y1="4" x2="15" y2="20" />
    </svg>
  );
}

export function IconFocus({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <circle cx="12" cy="12" r="9" />
      <circle cx="12" cy="12" r="4" />
      <circle cx="12" cy="12" r="1" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconWorkflows({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="4" y="3" width="16" height="18" rx="2" />
      <line x1="8" y1="8" x2="16" y2="8" />
      <line x1="8" y1="12" x2="16" y2="12" />
      <line x1="8" y1="16" x2="13" y2="16" />
    </svg>
  );
}

export function IconFolder({ size = 13, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z" />
    </svg>
  );
}

export function IconArrowRight({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <line x1="5" y1="12" x2="19" y2="12" />
      <polyline points="12 5 19 12 12 19" />
    </svg>
  );
}

export function IconPaperclip({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48" />
    </svg>
  );
}

export function IconFilm({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="2" y="4" width="20" height="16" rx="2" />
      <polygon points="10 9 15 12 10 15 10 9" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconImage({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="3" y="3" width="18" height="18" rx="2" />
      <circle cx="8.5" cy="8.5" r="1.5" />
      <polyline points="21 15 16 10 5 21" />
    </svg>
  );
}

export function IconAudio({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" />
      <path d="M15.54 8.46a5 5 0 0 1 0 7.07" />
      <path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
    </svg>
  );
}

export function IconFile({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
      <polyline points="14 2 14 8 20 8" />
    </svg>
  );
}

export function IconDownload({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
      <polyline points="7 10 12 15 17 10" />
      <line x1="12" y1="15" x2="12" y2="3" />
    </svg>
  );
}

export function IconExpand({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="15 3 21 3 21 9" />
      <polyline points="9 21 3 21 3 15" />
      <line x1="21" y1="3" x2="14" y2="10" />
      <line x1="3" y1="21" x2="10" y2="14" />
    </svg>
  );
}

export function IconShrink({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="4 14 10 14 10 20" />
      <polyline points="20 10 14 10 14 4" />
      <line x1="14" y1="10" x2="21" y2="3" />
      <line x1="3" y1="21" x2="10" y2="14" />
    </svg>
  );
}

export function IconLock({ size = 13, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="4" y="11" width="16" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 8 0v4" />
    </svg>
  );
}

export function IconUnlock({ size = 13, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="4" y="11" width="16" height="10" rx="2" />
      <path d="M8 11V7a4 4 0 0 1 7.8-1.2" />
    </svg>
  );
}

export function IconGrip({ size = 13, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <circle cx="9" cy="6" r="1" fill="currentColor" stroke="none" />
      <circle cx="15" cy="6" r="1" fill="currentColor" stroke="none" />
      <circle cx="9" cy="12" r="1" fill="currentColor" stroke="none" />
      <circle cx="15" cy="12" r="1" fill="currentColor" stroke="none" />
      <circle cx="9" cy="18" r="1" fill="currentColor" stroke="none" />
      <circle cx="15" cy="18" r="1" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconTerminal({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="4 17 10 11 4 5" />
      <line x1="12" y1="19" x2="20" y2="19" />
    </svg>
  );
}

export function IconSearch({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <circle cx="11" cy="11" r="7" />
      <line x1="21" y1="21" x2="16.65" y2="16.65" />
    </svg>
  );
}

export function IconChevronRight({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="9 18 15 12 9 6" />
    </svg>
  );
}

export function IconTag({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" />
      <circle cx="7" cy="7" r="1.25" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconClock({ size = 13, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <circle cx="12" cy="12" r="9" />
      <polyline points="12 7 12 12 15.5 14" />
    </svg>
  );
}

export function IconActivity({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <polyline points="22 12 18 12 15 20 9 4 6 12 2 12" />
    </svg>
  );
}

export function IconArchive({ size = 15, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="3" y="4" width="18" height="4" rx="1" />
      <path d="M5 8v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8" />
      <line x1="10" y1="12" x2="14" y2="12" />
    </svg>
  );
}

export function IconRestore({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
      <polyline points="3 3 3 8 8 8" />
    </svg>
  );
}

export function IconEye({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7-10-7-10-7Z" />
      <circle cx="12" cy="12" r="3" />
    </svg>
  );
}

export function IconCopy({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <rect x="9" y="9" width="13" height="13" rx="2" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}

export function IconUsers({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" />
      <circle cx="9" cy="7" r="4" />
      <path d="M22 21v-2a4 4 0 0 0-3-3.87" />
      <path d="M16 3.13a4 4 0 0 1 0 7.75" />
    </svg>
  );
}

export function IconMessage({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
    </svg>
  );
}

export function IconSend({ size = 14, class: cls }: IconProps): JSX.Element {
  return (
    <svg {...baseProps(size, cls)}>
      <line x1="22" y1="2" x2="11" y2="13" />
      <polygon points="22 2 15 22 11 13 2 9 22 2" />
    </svg>
  );
}
