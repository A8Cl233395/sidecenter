import type { LayoutConfig, ResolvedBackground, ResolvedSlot, WebPlugin } from './types';

const STORAGE_KEY = 'sidecenter_layout_v1';

export function resolveAllSlots(plugins: WebPlugin<any>[]): ResolvedSlot[] {
  const out: ResolvedSlot[] = [];
  for (const p of plugins) {
    for (const s of p.slots) {
      out.push({
        slotId: s.slotId,
        pluginId: p.id,
        pluginName: p.name,
        zone: s.zone,
        label: s.label,
        shortCode: s.shortCode,
        icon: s.icon,
        defaultEnabled: s.defaultEnabled !== false,
        Component: s.Component,
      });
    }
  }
  return out;
}

export function resolveAllBackgrounds(plugins: WebPlugin<any>[]): ResolvedBackground[] {
  const out: ResolvedBackground[] = [];
  for (const p of plugins) {
    if (!p.background) continue;
    out.push({
      pluginId: p.id,
      pluginName: p.name,
      label: p.background.label || p.name.toUpperCase(),
      description: p.background.description || '',
      defaultEnabled: p.background.defaultEnabled !== false,
      Component: p.background.Component,
      SettingsComponent: p.background.SettingsComponent,
    });
  }
  return out;
}

export function buildDefaultLayout(
  slots: ResolvedSlot[],
  backgrounds: ResolvedBackground[] = []
): LayoutConfig {
  const center = slots.filter((s) => s.zone === 'center' && s.defaultEnabled).map((s) => s.slotId);
  const right = slots.filter((s) => s.zone === 'right' && s.defaultEnabled).map((s) => s.slotId);
  const bottomSlot = slots.find((s) => s.zone === 'bottom' && s.defaultEnabled);
  const enabledBackgrounds = backgrounds.filter((b) => b.defaultEnabled).map((b) => b.pluginId);
  return {
    center,
    right,
    bottom: bottomSlot ? bottomSlot.slotId : '',
    activeCenter: center[0] || '',
    oled: false,
    burnInGuard: false,
    safeInset: 0,
    keepAwake: 'off',
    centerMode: 'auto',
    backgrounds: enabledBackgrounds,
    knownSlots: slots.map((s) => s.slotId),
    knownBackgrounds: backgrounds.map((b) => b.pluginId),
  };
}

export function loadLayout(
  slots: ResolvedSlot[],
  backgrounds: ResolvedBackground[] = []
): LayoutConfig {
  const fallback = buildDefaultLayout(slots, backgrounds);
  const validCenter = new Set(slots.filter((s) => s.zone === 'center').map((s) => s.slotId));
  const validRight = new Set(slots.filter((s) => s.zone === 'right').map((s) => s.slotId));
  const validBottom = new Set(slots.filter((s) => s.zone === 'bottom').map((s) => s.slotId));
  const validBackgrounds = new Set(backgrounds.map((b) => b.pluginId));

  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return fallback;
    const parsed = JSON.parse(raw) as Partial<LayoutConfig>;

    const prevKnown = new Set(Array.isArray(parsed.knownSlots) ? parsed.knownSlots : []);
    const prevKnownBackgrounds = new Set(
      Array.isArray(parsed.knownBackgrounds) ? parsed.knownBackgrounds : []
    );

    let center = Array.isArray(parsed.center)
      ? parsed.center.filter((id) => validCenter.has(id))
      : fallback.center;
    let right = Array.isArray(parsed.right)
      ? parsed.right.filter((id) => validRight.has(id))
      : fallback.right;
    let enabledBackgrounds = Array.isArray(parsed.backgrounds)
      ? parsed.backgrounds.filter((id) => validBackgrounds.has(id))
      : fallback.backgrounds;

    // Auto-enable newly installed defaultEnabled slots that weren't known before.
    for (const s of slots) {
      if (!s.defaultEnabled || prevKnown.has(s.slotId)) continue;
      if (s.zone === 'center' && !center.includes(s.slotId)) {
        center = [...center, s.slotId];
      } else if (s.zone === 'right' && !right.includes(s.slotId)) {
        right = [...right, s.slotId];
      }
    }

    // Auto-enable newly installed defaultEnabled background services that weren't known before.
    for (const b of backgrounds) {
      if (!b.defaultEnabled || prevKnownBackgrounds.has(b.pluginId)) continue;
      if (!enabledBackgrounds.includes(b.pluginId)) {
        enabledBackgrounds = [...enabledBackgrounds, b.pluginId];
      }
    }

    const bottom =
      typeof parsed.bottom === 'string' && (parsed.bottom === '' || validBottom.has(parsed.bottom))
        ? parsed.bottom
        : fallback.bottom;
    const activeCenter =
      typeof parsed.activeCenter === 'string' && center.includes(parsed.activeCenter)
        ? parsed.activeCenter
        : center[0] || '';
    const oled = typeof parsed.oled === 'boolean' ? parsed.oled : fallback.oled;
    const burnInGuard =
      typeof parsed.burnInGuard === 'boolean' ? parsed.burnInGuard : fallback.burnInGuard;
    const safeInset =
      typeof parsed.safeInset === 'number' && Number.isFinite(parsed.safeInset)
        ? Math.max(0, Math.min(120, Math.round(parsed.safeInset)))
        : fallback.safeInset;
    const keepAwake =
      parsed.keepAwake === 'wakelock' || parsed.keepAwake === 'video' ? parsed.keepAwake : 'off';
    const centerMode =
      parsed.centerMode === 'single' || parsed.centerMode === 'grid' ? parsed.centerMode : 'auto';

    return {
      center,
      right,
      bottom,
      activeCenter,
      oled,
      burnInGuard,
      safeInset,
      keepAwake,
      centerMode,
      backgrounds: enabledBackgrounds,
      knownSlots: slots.map((s) => s.slotId),
      knownBackgrounds: backgrounds.map((b) => b.pluginId),
    };
  } catch {
    return fallback;
  }
}

export function saveLayout(cfg: LayoutConfig): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(cfg));
  } catch {
    // ignore storage quota errors
  }
}
