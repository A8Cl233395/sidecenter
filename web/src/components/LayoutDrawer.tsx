import React, { useEffect, useRef, useState } from 'react';
import type { KeepAwakeStatus } from '../sdk/keepAwake';
import type {
  CenterLayoutMode,
  KeepAwakeMode,
  LayoutConfig,
  ResolvedBackground,
  ResolvedSlot,
} from '../sdk/types';
import { Btn, ConfirmBtn, Icon, IconBtn, Kicker, Seg, Toggle } from '../ui';

interface LayoutDrawerProps {
  open: boolean;
  onClose: () => void;
  allSlots: ResolvedSlot[];
  allBackgrounds: ResolvedBackground[];
  layout: LayoutConfig;
  keepAwakeStatus: KeepAwakeStatus;
  states: Record<string, unknown>;
  pcConnected: boolean;
  hubConnected: boolean;
  onInvoke: (plugin: string, action: string, payload?: unknown) => Promise<unknown>;
  onNavigate: (target: string) => void;
  onChange: (next: LayoutConfig) => void;
  onReset: () => void;
}

type SortableZone = 'center' | 'right';

interface DragState {
  zone: SortableZone;
  slotId: string;
  lastY: number;
  offsetY: number;
}

function moveItem(list: string[], index: number, delta: -1 | 1): string[] {
  const target = index + delta;
  if (target < 0 || target >= list.length) return list;
  const next = [...list];
  [next[index], next[target]] = [next[target], next[index]];
  return next;
}

export const LayoutDrawer: React.FC<LayoutDrawerProps> = ({
  open,
  onClose,
  allSlots,
  allBackgrounds,
  layout,
  keepAwakeStatus,
  states,
  pcConnected,
  hubConnected,
  onInvoke,
  onNavigate,
  onChange,
  onReset,
}) => {
  const [drag, setDrag] = useState<DragState | null>(null);
  const [settingsPluginId, setSettingsPluginId] = useState<string | null>(null);
  const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());

  useEffect(() => {
    if (!open) {
      setSettingsPluginId(null);
    }
  }, [open]);

  const activeSettingsBg = settingsPluginId
    ? allBackgrounds.find((b) => b.pluginId === settingsPluginId && b.SettingsComponent) ?? null
    : null;
  const SettingsComp = activeSettingsBg?.SettingsComponent;

  const centerAll = allSlots.filter((s) => s.zone === 'center');
  const rightAll = allSlots.filter((s) => s.zone === 'right');
  const bottomAll = allSlots.filter((s) => s.zone === 'bottom');
  const slotMap = new Map(allSlots.map((s) => [s.slotId, s]));

  const toggleBackground = (pluginId: string, enabled: boolean) => {
    const nextBackgrounds = enabled
      ? Array.from(new Set([...layout.backgrounds, pluginId]))
      : layout.backgrounds.filter((id) => id !== pluginId);
    onChange({ ...layout, backgrounds: nextBackgrounds });
  };

  const hidePluginForeground = (pluginId: string) => {
    const pluginSlotIds = new Set(
      allSlots.filter((s) => s.pluginId === pluginId).map((s) => s.slotId)
    );
    const nextCenter = layout.center.filter((id) => !pluginSlotIds.has(id));
    const nextRight = layout.right.filter((id) => !pluginSlotIds.has(id));
    const nextBottom = pluginSlotIds.has(layout.bottom) ? '' : layout.bottom;
    const nextActiveCenter = nextCenter.includes(layout.activeCenter)
      ? layout.activeCenter
      : nextCenter[0] || '';
    onChange({
      ...layout,
      center: nextCenter,
      right: nextRight,
      bottom: nextBottom,
      activeCenter: nextActiveCenter,
    });
  };

  const countVisibleSlotsForPlugin = (pluginId: string): number => {
    let count = 0;
    for (const s of allSlots) {
      if (s.pluginId !== pluginId) continue;
      if (s.zone === 'center' && layout.center.includes(s.slotId)) count++;
      else if (s.zone === 'right' && layout.right.includes(s.slotId)) count++;
      else if (s.zone === 'bottom' && layout.bottom === s.slotId) count++;
    }
    return count;
  };

  const setInZone = (zone: SortableZone, slotId: string, enabled: boolean) => {
    const cur = layout[zone];
    const nextList = enabled
      ? Array.from(new Set([...cur, slotId]))
      : cur.filter((id) => id !== slotId);
    const next: LayoutConfig = { ...layout, [zone]: nextList };
    if (zone === 'center' && !nextList.includes(next.activeCenter)) {
      next.activeCenter = nextList[0] || '';
    }
    onChange(next);
  };

  const startDrag = (zone: SortableZone, slotId: string, e: React.PointerEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    setDrag({ zone, slotId, lastY: e.clientY, offsetY: 0 });
  };

  const moveDrag = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (!drag) return;
    e.stopPropagation();

    const list = layout[drag.zone];
    const curIdx = list.indexOf(drag.slotId);
    if (curIdx === -1) return;

    let newOffsetY = drag.offsetY + (e.clientY - drag.lastY);
    let swapped = false;

    if (curIdx > 0) {
      const prevEl = rowRefs.current.get(`${drag.zone}:${list[curIdx - 1]}`);
      if (prevEl) {
        const rect = prevEl.getBoundingClientRect();
        if (e.clientY < rect.top + rect.height / 2) {
          onChange({ ...layout, [drag.zone]: moveItem(list, curIdx, -1) });
          newOffsetY += rect.height;
          swapped = true;
        }
      }
    }

    if (!swapped && curIdx < list.length - 1) {
      const nextEl = rowRefs.current.get(`${drag.zone}:${list[curIdx + 1]}`);
      if (nextEl) {
        const rect = nextEl.getBoundingClientRect();
        if (e.clientY > rect.top + rect.height / 2) {
          onChange({ ...layout, [drag.zone]: moveItem(list, curIdx, 1) });
          newOffsetY -= rect.height;
        }
      }
    }

    setDrag({ ...drag, lastY: e.clientY, offsetY: newOffsetY });
  };

  const endDrag = (e: React.PointerEvent<HTMLButtonElement>) => {
    if (!drag) return;
    e.stopPropagation();
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    setDrag(null);
  };

  const orderedForEditor = (zone: SortableZone, all: ResolvedSlot[]) => {
    const enabled = layout[zone]
      .map((id) => slotMap.get(id))
      .filter((s): s is ResolvedSlot => Boolean(s));
    const disabled = all.filter((s) => !layout[zone].includes(s.slotId));
    return { enabled, disabled };
  };

  const centerSplit = orderedForEditor('center', centerAll);
  const rightSplit = orderedForEditor('right', rightAll);

  const renderSortableSection = (
    title: string,
    code: string,
    zone: SortableZone,
    split: { enabled: ResolvedSlot[]; disabled: ResolvedSlot[] }
  ) => (
    <section className="sc-drawer-sec">
      <div className="sc-drawer-sec-title">
        <span>{title}</span>
        <span className="sc-drawer-sec-code">{code}</span>
      </div>
      {split.enabled.map((s) => {
        const isDragging = drag?.zone === zone && drag.slotId === s.slotId;
        return (
          <div
            key={s.slotId}
            ref={(el) => {
              const k = `${zone}:${s.slotId}`;
              if (el) rowRefs.current.set(k, el);
              else rowRefs.current.delete(k);
            }}
            className={`sc-drawer-row is-on ${isDragging ? 'is-dragging' : ''}`}
            style={isDragging ? { transform: `translateY(${drag.offsetY}px)` } : undefined}
          >
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">{s.label}</span>
              <span className="sc-drawer-row-sub">{s.pluginName}</span>
            </div>
            <div className="sc-drawer-row-ctl">
              <Toggle
                checked
                label={`Disable ${s.label}`}
                onChange={(next) => setInZone(zone, s.slotId, next)}
              />
              {split.enabled.length > 1 && (
                <button
                  type="button"
                  className="sc-drawer-drag"
                  onPointerDown={(e) => startDrag(zone, s.slotId, e)}
                  onPointerMove={moveDrag}
                  onPointerUp={endDrag}
                  onPointerCancel={endDrag}
                  aria-label={`Drag to reorder ${s.label}`}
                  title="Hold and drag to reorder"
                >
                  <Icon name="drag" size={18} />
                </button>
              )}
            </div>
          </div>
        );
      })}
      {split.disabled.map((s) => (
        <div key={s.slotId} className="sc-drawer-row">
          <div className="sc-drawer-row-meta">
            <span className="sc-drawer-row-label">{s.label}</span>
            <span className="sc-drawer-row-sub">{s.pluginName}</span>
          </div>
          <div className="sc-drawer-row-ctl">
            <Toggle
              checked={false}
              label={`Enable ${s.label}`}
              onChange={(next) => setInZone(zone, s.slotId, next)}
            />
          </div>
        </div>
      ))}
    </section>
  );

  return (
    <>
      {open && <div className="sc-drawer-backdrop" onClick={onClose} aria-hidden="true" />}
      <aside className={`sc-drawer ${open ? 'is-open' : ''}`} aria-hidden={!open}>
        <div className="sc-drawer-viewport">
          <div className={`sc-drawer-track ${activeSettingsBg ? 'is-settings' : ''}`}>
            <div className="sc-drawer-page" aria-hidden={Boolean(activeSettingsBg)}>
              <div className="sc-drawer-header">
                <div className="sc-drawer-heading">
                  <Kicker>LAYOUT</Kicker>
                  <div className="sc-drawer-title">Display &amp; Layout</div>
                </div>
                <IconBtn icon="close" label="Close layout settings" onClick={onClose} />
              </div>

              <div className="sc-drawer-body">
          {/* DISPLAY */}
          <section className="sc-drawer-sec">
            <div className="sc-drawer-sec-title">
              <span>Display</span>
              <span className="sc-drawer-sec-code">DISPLAY</span>
            </div>

            <div className={`sc-drawer-row ${layout.oled ? 'is-on' : ''}`}>
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">OLED Pure Black</span>
                <span className="sc-drawer-row-sub">
                  {layout.oled ? '#000000 true black' : 'Dark Modern (#1F1F1F)'}
                </span>
              </div>
              <div className="sc-drawer-row-ctl">
                <Toggle
                  checked={layout.oled}
                  label="OLED Pure Black"
                  onChange={(oled) => onChange({ ...layout, oled })}
                />
              </div>
            </div>

            <div className={`sc-drawer-row ${layout.burnInGuard ? 'is-on' : ''}`}>
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">OLED Burn-in Guard</span>
                <span className="sc-drawer-row-sub">
                  {layout.burnInGuard ? 'Shift ±4px every 45s & dim' : 'Off'}
                </span>
              </div>
              <div className="sc-drawer-row-ctl">
                <Toggle
                  checked={layout.burnInGuard}
                  label="OLED Burn-in Guard"
                  onChange={(burnInGuard) => onChange({ ...layout, burnInGuard })}
                />
              </div>
            </div>

            <div className={`sc-drawer-row ${layout.safeInset > 0 ? 'is-on' : ''}`}>
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">Fullscreen Safe Inset</span>
                <span className="sc-drawer-row-sub">
                  {layout.safeInset === 0 ? 'System safe-area only' : `${layout.safeInset}px edge inset (0–120)`}
                </span>
              </div>
              <div className="sc-drawer-row-ctl">
                <IconBtn
                  icon="minus"
                  label="Decrease safe inset"
                  onClick={() => onChange({ ...layout, safeInset: Math.max(0, layout.safeInset - 2) })}
                />
                <input
                  className="sc-drawer-num"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={120}
                  value={layout.safeInset}
                  aria-label="Fullscreen safe inset in pixels"
                  onChange={(e) => {
                    const v = parseInt(e.target.value, 10);
                    onChange({
                      ...layout,
                      safeInset: Number.isNaN(v) ? 0 : Math.max(0, Math.min(120, v)),
                    });
                  }}
                />
                <IconBtn
                  icon="plus"
                  label="Increase safe inset"
                  onClick={() => onChange({ ...layout, safeInset: Math.min(120, layout.safeInset + 2) })}
                />
              </div>
            </div>

            <div className={`sc-drawer-row ${layout.centerMode !== 'single' ? 'is-on' : ''}`}>
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">Center View Mode</span>
                <span className="sc-drawer-row-sub">
                  {layout.centerMode === 'auto'
                    ? 'Auto grid on wide screens, single on phone'
                    : layout.centerMode === 'grid'
                      ? 'Multi-pane dashboard grid'
                      : 'Single sliding view'}
                </span>
              </div>
              <div className="sc-drawer-row-ctl">
                <Seg<CenterLayoutMode>
                  label="Center view mode"
                  value={layout.centerMode}
                  options={[
                    ['auto', 'Auto'],
                    ['single', '1x'],
                    ['grid', 'Grid'],
                  ]}
                  onChange={(centerMode) => onChange({ ...layout, centerMode })}
                />
              </div>
            </div>

            <div className={`sc-drawer-row ${layout.keepAwake !== 'off' ? 'is-on' : ''}`}>
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">Keep Screen Awake</span>
                <span className="sc-drawer-row-sub">{keepAwakeStatus.note}</span>
              </div>
              <div className="sc-drawer-row-ctl">
                <Seg<KeepAwakeMode>
                  label="Keep screen awake mode"
                  value={layout.keepAwake}
                  options={[
                    ['off', 'Off'],
                    ['wakelock', 'Wake'],
                    ['video', 'Video'],
                  ]}
                  onChange={(keepAwake) => onChange({ ...layout, keepAwake })}
                />
              </div>
            </div>
          </section>

          {/* BACKGROUND SERVICES */}
          {allBackgrounds.length > 0 && (
            <section className="sc-drawer-sec">
              <div className="sc-drawer-sec-title">
                <span>Background Services</span>
                <span className="sc-drawer-sec-code">BG</span>
              </div>
              {allBackgrounds.map((bg) => {
                const bgOn = layout.backgrounds.includes(bg.pluginId);
                const visibleUiCount = countVisibleSlotsForPlugin(bg.pluginId);
                const statusText = bgOn
                  ? visibleUiCount > 0
                    ? `BG on · ${visibleUiCount} UI visible`
                    : 'BG on · Headless'
                  : visibleUiCount > 0
                    ? `BG off · ${visibleUiCount} UI only`
                    : 'Stopped';
                return (
                  <div key={bg.pluginId} className={`sc-drawer-row ${bgOn ? 'is-on' : ''}`}>
                    <div className="sc-drawer-row-meta">
                      <span className="sc-drawer-row-label">{bg.label}</span>
                      <span className="sc-drawer-row-sub">
                        {statusText}
                        {bg.description ? ` · ${bg.description}` : ''}
                      </span>
                    </div>
                    <div className="sc-drawer-row-ctl">
                      {visibleUiCount > 0 && (
                        <Btn
                          size="sm"
                          variant="ghost"
                          onClick={() => hidePluginForeground(bg.pluginId)}
                        >
                          Hide UI
                        </Btn>
                      )}
                      {bg.SettingsComponent && (
                        <IconBtn
                          icon="settings"
                          label={`Configure ${bg.label}`}
                          onClick={() => setSettingsPluginId(bg.pluginId)}
                        />
                      )}
                      <Toggle
                        checked={bgOn}
                        label={bg.label}
                        onChange={(next) => toggleBackground(bg.pluginId, next)}
                      />
                    </div>
                  </div>
                );
              })}
            </section>
          )}

          {renderSortableSection('Center Stage (Left Rail)', 'CENTER', 'center', centerSplit)}
          {renderSortableSection('Right Rail (Quick Actions)', 'RIGHT', 'right', rightSplit)}

          {/* BOTTOM BAR */}
          <section className="sc-drawer-sec" role="radiogroup" aria-label="Bottom Dock">
            <div className="sc-drawer-sec-title">
              <span>Bottom Dock</span>
              <span className="sc-drawer-sec-code">BOTTOM</span>
            </div>
            <button
              type="button"
              role="radio"
              aria-checked={layout.bottom === ''}
              className={`sc-drawer-row ${layout.bottom === '' ? 'is-on' : ''}`}
              onClick={() => onChange({ ...layout, bottom: '' })}
            >
              <span className={`sc-drawer-radio ${layout.bottom === '' ? 'is-on' : ''}`} />
              <div className="sc-drawer-row-meta">
                <span className="sc-drawer-row-label">Hidden</span>
              </div>
            </button>
            {bottomAll.map((s) => {
              const on = layout.bottom === s.slotId;
              return (
                <button
                  key={s.slotId}
                  type="button"
                  role="radio"
                  aria-checked={on}
                  className={`sc-drawer-row ${on ? 'is-on' : ''}`}
                  onClick={() => onChange({ ...layout, bottom: s.slotId })}
                >
                  <span className={`sc-drawer-radio ${on ? 'is-on' : ''}`} />
                  <div className="sc-drawer-row-meta">
                    <span className="sc-drawer-row-label">{s.label}</span>
                    <span className="sc-drawer-row-sub">{s.pluginName}</span>
                  </div>
                </button>
              );
            })}
          </section>
              </div>

              <div className="sc-drawer-footer">
                <ConfirmBtn variant="secondary" confirmLabel="Tap again to reset" onConfirm={onReset}>
                  Reset Default
                </ConfirmBtn>
                <Btn variant="primary" onClick={onClose}>
                  Done
                </Btn>
              </div>
            </div>

            <div className="sc-drawer-page" aria-hidden={!activeSettingsBg}>
              <div className="sc-drawer-header sc-drawer-header-sub">
                <IconBtn
                  icon="back"
                  label="Back to layout settings"
                  onClick={() => setSettingsPluginId(null)}
                />
                <div className="sc-drawer-heading">
                  <Kicker>BG SETTINGS</Kicker>
                  <div className="sc-drawer-title">{activeSettingsBg?.label ?? ''}</div>
                </div>
                <IconBtn icon="close" label="Close settings" onClick={onClose} />
              </div>

              <div className="sc-drawer-body">
                {activeSettingsBg && SettingsComp && (
                  <SettingsComp
                    state={states[activeSettingsBg.pluginId]}
                    pcConnected={pcConnected}
                    hubConnected={hubConnected}
                    invoke={(action, payload) => onInvoke(activeSettingsBg.pluginId, action, payload)}
                    navigate={onNavigate}
                    enabled={layout.backgrounds.includes(activeSettingsBg.pluginId)}
                    setEnabled={(next) => toggleBackground(activeSettingsBg.pluginId, next)}
                  />
                )}
              </div>
            </div>
          </div>
        </div>
      </aside>
    </>
  );
};
