import React, { useRef, useState } from 'react';
import type { KeepAwakeStatus } from '../sdk/keepAwake';
import type {
  CenterLayoutMode,
  KeepAwakeMode,
  LayoutConfig,
  ResolvedBackground,
  ResolvedSlot,
} from '../sdk/types';

interface LayoutDrawerProps {
  open: boolean;
  onClose: () => void;
  allSlots: ResolvedSlot[];
  allBackgrounds: ResolvedBackground[];
  layout: LayoutConfig;
  keepAwakeStatus: KeepAwakeStatus;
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
  onChange,
  onReset,
}) => {
  const [drag, setDrag] = useState<DragState | null>(null);
  const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());

  const centerAll = allSlots.filter((s) => s.zone === 'center');
  const rightAll = allSlots.filter((s) => s.zone === 'right');
  const bottomAll = allSlots.filter((s) => s.zone === 'bottom');

  const slotMap = new Map(allSlots.map((s) => [s.slotId, s]));

  const toggleBackground = (pluginId: string) => {
    const enabled = layout.backgrounds.includes(pluginId);
    const nextBackgrounds = enabled
      ? layout.backgrounds.filter((id) => id !== pluginId)
      : [...layout.backgrounds, pluginId];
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

  const stopPluginCompletely = (pluginId: string) => {
    const pluginSlotIds = new Set(
      allSlots.filter((s) => s.pluginId === pluginId).map((s) => s.slotId)
    );
    const nextCenter = layout.center.filter((id) => !pluginSlotIds.has(id));
    const nextRight = layout.right.filter((id) => !pluginSlotIds.has(id));
    const nextBottom = pluginSlotIds.has(layout.bottom) ? '' : layout.bottom;
    const nextActiveCenter = nextCenter.includes(layout.activeCenter)
      ? layout.activeCenter
      : nextCenter[0] || '';
    const nextBackgrounds = layout.backgrounds.filter((id) => id !== pluginId);
    onChange({
      ...layout,
      center: nextCenter,
      right: nextRight,
      bottom: nextBottom,
      activeCenter: nextActiveCenter,
      backgrounds: nextBackgrounds,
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

  const toggleInZone = (zone: SortableZone, slotId: string) => {
    const cur = layout[zone];
    const exists = cur.includes(slotId);
    const nextList = exists ? cur.filter((id) => id !== slotId) : [...cur, slotId];
    const next: LayoutConfig = { ...layout, [zone]: nextList };
    if (zone === 'center' && !nextList.includes(next.activeCenter)) {
      next.activeCenter = nextList[0] || '';
    }
    onChange(next);
  };

  const reorderInZone = (zone: SortableZone, index: number, delta: -1 | 1) => {
    const nextList = moveItem(layout[zone], index, delta);
    onChange({ ...layout, [zone]: nextList });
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

    // Check swap with previous item
    if (curIdx > 0) {
      const prevEl = rowRefs.current.get(`${drag.zone}:${list[curIdx - 1]}`);
      if (prevEl) {
        const rect = prevEl.getBoundingClientRect();
        if (e.clientY < rect.top + rect.height / 2) {
          onChange({ ...layout, [drag.zone]: moveItem(list, curIdx, -1) });
          newOffsetY += rect.height + 6;
          swapped = true;
        }
      }
    }

    // Check swap with next item
    if (!swapped && curIdx < list.length - 1) {
      const nextEl = rowRefs.current.get(`${drag.zone}:${list[curIdx + 1]}`);
      if (nextEl) {
        const rect = nextEl.getBoundingClientRect();
        if (e.clientY > rect.top + rect.height / 2) {
          onChange({ ...layout, [drag.zone]: moveItem(list, curIdx, 1) });
          newOffsetY -= rect.height + 6;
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

  const renderSortableSection = (title: string, zone: SortableZone, split: { enabled: ResolvedSlot[]; disabled: ResolvedSlot[] }) => (
    <section className="sc-drawer-sec">
      <div className="sc-drawer-sec-title">{title}</div>
      {split.enabled.map((s, idx) => {
        const isDragging = drag?.zone === zone && drag.slotId === s.slotId;
        return (
          <div
            key={s.slotId}
            ref={(el) => {
              const k = `${zone}:${s.slotId}`;
              if (el) rowRefs.current.set(k, el);
              else rowRefs.current.delete(k);
            }}
            className={`sc-drawer-row is-clickable is-on ${isDragging ? 'is-dragging' : ''}`}
            style={isDragging ? { transform: `translateY(${drag.offsetY}px)` } : undefined}
            onClick={() => toggleInZone(zone, s.slotId)}
          >
            <span className="sc-drawer-toggle is-on">ON</span>
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">{s.label}</span>
              <span className="sc-drawer-row-sub">{s.pluginName}</span>
            </div>
            <div className="sc-drawer-move" onClick={(e) => e.stopPropagation()}>
              <button
                disabled={idx === 0}
                onClick={() => reorderInZone(zone, idx, -1)}
                aria-label="Move up"
              >
                ▲
              </button>
              <button
                disabled={idx === split.enabled.length - 1}
                onClick={() => reorderInZone(zone, idx, 1)}
                aria-label="Move down"
              >
                ▼
              </button>
              <button
                className="sc-drawer-drag-handle"
                onPointerDown={(e) => startDrag(zone, s.slotId, e)}
                onPointerMove={moveDrag}
                onPointerUp={endDrag}
                onPointerCancel={endDrag}
                aria-label="Drag to reorder"
                title="Drag to reorder"
              >
                ≡
              </button>
            </div>
          </div>
        );
      })}
      {split.disabled.map((s) => (
        <div
          key={s.slotId}
          className="sc-drawer-row is-clickable"
          onClick={() => toggleInZone(zone, s.slotId)}
        >
          <span className="sc-drawer-toggle">OFF</span>
          <div className="sc-drawer-row-meta">
            <span className="sc-drawer-row-label">{s.label}</span>
            <span className="sc-drawer-row-sub">{s.pluginName}</span>
          </div>
        </div>
      ))}
    </section>
  );

  return (
    <>
      {open && (
        <div
          className="sc-drawer-backdrop"
          onClick={onClose}
          aria-hidden="true"
        />
      )}
      <aside className={`sc-drawer ${open ? 'is-open' : ''}`} aria-hidden={!open}>
      <div className="sc-drawer-header">
        <div>
          <div className="sc-drawer-kicker">LAYOUT // CONFIG</div>
          <div className="sc-drawer-title">SLOT ASSIGNMENT</div>
        </div>
        <button className="sc-drawer-close" onClick={onClose}>
          CLOSE [X]
        </button>
      </div>

      <div className="sc-drawer-body">
        {/* DISPLAY THEME */}
        <section className="sc-drawer-sec">
          <div className="sc-drawer-sec-title">DISPLAY // THEME</div>
          <div
            className={`sc-drawer-row is-clickable ${layout.oled ? 'is-on' : ''}`}
            onClick={() => onChange({ ...layout, oled: !layout.oled })}
          >
            <span className={`sc-drawer-toggle ${layout.oled ? 'is-on' : ''}`}>
              {layout.oled ? 'ON' : 'OFF'}
            </span>
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">OLED PURE BLACK</span>
              <span className="sc-drawer-row-sub">
                {layout.oled ? '#000000 True Black' : 'VS Code Dark Modern (#1F1F1F)'}
              </span>
            </div>
          </div>
          <div
            className={`sc-drawer-row is-clickable ${layout.burnInGuard ? 'is-on' : ''}`}
            onClick={() => onChange({ ...layout, burnInGuard: !layout.burnInGuard })}
          >
            <span className={`sc-drawer-toggle ${layout.burnInGuard ? 'is-on' : ''}`}>
              {layout.burnInGuard ? 'ON' : 'OFF'}
            </span>
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">OLED BURN-IN GUARD</span>
              <span className="sc-drawer-row-sub">
                {layout.burnInGuard ? 'Pixel shift ±4px / 45s + soft dim' : 'Off'}
              </span>
            </div>
          </div>
          <div className={`sc-drawer-row ${layout.safeInset > 0 ? 'is-on' : ''}`}>
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">FULLSCREEN SAFE INSET</span>
              <span className="sc-drawer-row-sub">
                {layout.safeInset === 0
                  ? '0px (CSS env safe-area only)'
                  : `${layout.safeInset}px edge inset (0-120)`}
              </span>
            </div>
            <div className="sc-drawer-seg" onClick={(e) => e.stopPropagation()}>
              <button
                type="button"
                aria-label="Decrease safe inset"
                onClick={() =>
                  onChange({ ...layout, safeInset: Math.max(0, layout.safeInset - 2) })
                }
              >
                -
              </button>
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
              <button
                type="button"
                aria-label="Increase safe inset"
                onClick={() =>
                  onChange({ ...layout, safeInset: Math.min(120, layout.safeInset + 2) })
                }
              >
                +
              </button>
            </div>
          </div>
          <div
            className={`sc-drawer-row is-clickable ${layout.centerMode !== 'single' ? 'is-on' : ''}`}
            onClick={() => {
              const next: CenterLayoutMode =
                layout.centerMode === 'auto'
                  ? 'grid'
                  : layout.centerMode === 'grid'
                    ? 'single'
                    : 'auto';
              onChange({ ...layout, centerMode: next });
            }}
          >
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">CENTER VIEW MODE</span>
              <span className="sc-drawer-row-sub">
                {layout.centerMode === 'auto'
                  ? 'Auto grid on large screens, single on phone'
                  : layout.centerMode === 'grid'
                    ? 'Multi-pane dashboard grid'
                    : 'Single sliding tab view'}
              </span>
            </div>
            <div className="sc-drawer-seg" onClick={(e) => e.stopPropagation()}>
              {(
                [
                  ['auto', 'AUTO'],
                  ['single', '1X'],
                  ['grid', 'GRID'],
                ] as const
              ).map(([mode, lbl]) => (
                <button
                  key={mode}
                  className={layout.centerMode === mode ? 'is-on' : ''}
                  onClick={() => onChange({ ...layout, centerMode: mode })}
                >
                  {lbl}
                </button>
              ))}
            </div>
          </div>
          <div
            className={`sc-drawer-row is-clickable ${layout.keepAwake !== 'off' ? 'is-on' : ''}`}
            onClick={() => {
              const next: KeepAwakeMode =
                layout.keepAwake === 'off'
                  ? 'video'
                  : layout.keepAwake === 'video'
                    ? 'wakelock'
                    : 'off';
              onChange({ ...layout, keepAwake: next });
            }}
          >
            <div className="sc-drawer-row-meta">
              <span className="sc-drawer-row-label">KEEP SCREEN AWAKE</span>
              <span className="sc-drawer-row-sub">{keepAwakeStatus.note}</span>
            </div>
            <div className="sc-drawer-seg" onClick={(e) => e.stopPropagation()}>
              {(
                [
                  ['off', 'OFF'],
                  ['wakelock', 'WAKE'],
                  ['video', 'VIDEO'],
                ] as const
              ).map(([mode, label]) => (
                <button
                  key={mode}
                  className={layout.keepAwake === mode ? 'is-on' : ''}
                  onClick={() => onChange({ ...layout, keepAwake: mode })}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>
        </section>

        {/* BACKGROUND SERVICES */}
        {allBackgrounds.length > 0 && (
          <section className="sc-drawer-sec">
            <div className="sc-drawer-sec-title">BACKGROUND SERVICES</div>
            {allBackgrounds.map((bg) => {
              const bgOn = layout.backgrounds.includes(bg.pluginId);
              const visibleUiCount = countVisibleSlotsForPlugin(bg.pluginId);
              const statusText = bgOn
                ? visibleUiCount > 0
                  ? `BG ON · UI VISIBLE (${visibleUiCount})`
                  : 'BG ON · UI HIDDEN (HEADLESS)'
                : visibleUiCount > 0
                  ? `BG OFF · UI ONLY (${visibleUiCount})`
                  : 'STOPPED (BG + UI OFF)';
              return (
                <div
                  key={bg.pluginId}
                  className={`sc-drawer-row is-clickable ${bgOn ? 'is-on' : ''}`}
                  onClick={() => toggleBackground(bg.pluginId)}
                >
                  <span className={`sc-drawer-toggle ${bgOn ? 'is-on' : ''}`}>
                    {bgOn ? 'ON' : 'OFF'}
                  </span>
                  <div className="sc-drawer-row-meta">
                    <span className="sc-drawer-row-label">{bg.label}</span>
                    <span className="sc-drawer-row-sub">
                      {statusText}
                      {bg.description ? ` · ${bg.description}` : ''}
                    </span>
                  </div>
                  <div className="sc-drawer-seg" onClick={(e) => e.stopPropagation()}>
                    {visibleUiCount > 0 && (
                      <button
                        type="button"
                        title="Hide foreground UI slots while keeping background service running"
                        onClick={() => hidePluginForeground(bg.pluginId)}
                      >
                        HIDE UI
                      </button>
                    )}
                    {(bgOn || visibleUiCount > 0) && (
                      <button
                        type="button"
                        title="Stop background service and hide all foreground UI slots"
                        onClick={() => stopPluginCompletely(bg.pluginId)}
                      >
                        STOP ALL
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </section>
        )}

        {/* CENTER STAGE */}
        {renderSortableSection('CENTER STAGE (LEFT RAIL TABS)', 'center', centerSplit)}

        {/* RIGHT RAIL */}
        {renderSortableSection('RIGHT RAIL (QUICK ACTIONS)', 'right', rightSplit)}

        {/* BOTTOM BAR */}
        <section className="sc-drawer-sec">
          <div className="sc-drawer-sec-title">BOTTOM BAR (SINGLE DOCK)</div>
          <div className="sc-drawer-radio-list">
            <button
              className={`sc-drawer-radio ${layout.bottom === '' ? 'is-on' : ''}`}
              onClick={() => onChange({ ...layout, bottom: '' })}
            >
              [ {layout.bottom === '' ? 'X' : ' '} ] HIDDEN
            </button>
            {bottomAll.map((s) => (
              <button
                key={s.slotId}
                className={`sc-drawer-radio ${layout.bottom === s.slotId ? 'is-on' : ''}`}
                onClick={() => onChange({ ...layout, bottom: s.slotId })}
              >
                [ {layout.bottom === s.slotId ? 'X' : ' '} ] {s.label} — {s.pluginName}
              </button>
            ))}
          </div>
        </section>
      </div>

      <div className="sc-drawer-footer">
        <button className="sc-sharp-btn" onClick={onReset}>
          RESET DEFAULT
        </button>
        <button className="sc-sharp-btn is-accent" onClick={onClose}>
          DONE
        </button>
      </div>
      </aside>
    </>
  );
};
