import type React from 'react';
import type { IconName } from '../ui';

export type SlotZone = 'center' | 'bottom' | 'right';

export interface WidgetProps<TState = unknown> {
  state: TState | undefined;
  pcConnected: boolean;
  hubConnected: boolean;
  invoke: (action: string, payload?: unknown) => Promise<unknown>;
  navigate: (target: string) => void;
}

export interface SlotRegistration<TState = unknown> {
  /** Unique slot key, e.g. "media-smtc:bottom" */
  slotId: string;
  /** Target layout zone */
  zone: SlotZone;
  /** Short uppercase label shown in nav/editor */
  label: string;
  /** Short 1-3 char badge/symbol fallback for the left rail */
  shortCode: string;
  /** Optional SVG icon name shown on the left rail tab instead of shortCode */
  icon?: IconName;
  /** Whether enabled by default before user customization */
  defaultEnabled?: boolean;
  /** Widget component rendered inside the zone */
  Component: React.FC<WidgetProps<TState>>;
}

export interface BackgroundSettingsProps<TState = unknown> extends WidgetProps<TState> {
  /** Whether this background service is currently enabled */
  enabled: boolean;
  /** Toggle this background service on or off */
  setEnabled: (next: boolean) => void;
}

export interface BackgroundRegistration<TState = unknown> {
  /** Short uppercase label shown in the Background Services section */
  label?: string;
  /** Short description shown in the Layout Editor */
  description?: string;
  /** Whether enabled by default before user customization (defaults to true) */
  defaultEnabled?: boolean;
  /** Headless (or overlay) component mounted outside .sc-deck while enabled */
  Component: React.FC<WidgetProps<TState>>;
  /** Optional settings page rendered inside the Layout Drawer for this background service */
  SettingsComponent?: React.FC<BackgroundSettingsProps<TState>>;
}

export interface WebPlugin<TState = unknown> {
  id: string;
  name: string;
  slots: SlotRegistration<TState>[];
  /** Optional background service that can keep running even when all UI slots are hidden */
  background?: BackgroundRegistration<TState>;
}

export interface ResolvedBackground {
  pluginId: string;
  pluginName: string;
  label: string;
  description: string;
  defaultEnabled: boolean;
  Component: React.FC<WidgetProps<any>>;
  SettingsComponent?: React.FC<BackgroundSettingsProps<any>>;
}

export interface ResolvedSlot {
  slotId: string;
  pluginId: string;
  pluginName: string;
  zone: SlotZone;
  label: string;
  shortCode: string;
  icon?: IconName;
  defaultEnabled: boolean;
  Component: React.FC<WidgetProps<any>>;
}

export interface NotifyAction {
  label?: string;
  plugin?: string;
  action?: string;
  payload?: unknown;
  /** Target center slotId (e.g. "media-smtc:center") or pluginId to switch to */
  navigateSlot?: string;
}

export interface NotificationItem {
  id: string;
  plugin?: string;
  source?: string;
  title: string;
  body?: string;
  level?: 'info' | 'ok' | 'warn' | 'danger' | string;
  durationMs?: number;
  click?: NotifyAction;
  actions?: NotifyAction[];
  ts?: number;
}

export type KeepAwakeMode = 'off' | 'wakelock' | 'video';
export type CenterLayoutMode = 'auto' | 'single' | 'grid';

export interface LayoutConfig {
  /** Ordered list of enabled center slotIds */
  center: string[];
  /** Ordered list of enabled right-rail slotIds */
  right: string[];
  /** Active bottom-bar slotId, or "" to hide bottom bar */
  bottom: string;
  /** Currently active center tab slotId */
  activeCenter: string;
  /** Pure black (#000000) OLED display mode */
  oled: boolean;
  /** OLED burn-in protection: periodic pixel shift + gentle brightness reduction */
  burnInGuard: boolean;
  /** Minimum viewport inset (px) for rounded full-screen phone displays (0 = CSS env safe-area only) */
  safeInset: number;
  /** Screen keep-awake strategy for desk-side phone/tablet displays */
  keepAwake: KeepAwakeMode;
  /** Center stage layout: auto (grid on wide screens, single on phones), single, or grid */
  centerMode: CenterLayoutMode;
  /** Enabled background service pluginIds */
  backgrounds: string[];
  /** Tracks previously seen slotIds so newly added plugins auto-appear once */
  knownSlots?: string[];
  /** Tracks previously seen background pluginIds so newly added defaultEnabled backgrounds auto-enable once */
  knownBackgrounds?: string[];
}
