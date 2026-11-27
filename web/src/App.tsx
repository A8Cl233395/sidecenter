import React, { useEffect, useMemo, useRef, useState } from 'react';
import { LayoutDrawer } from './components/LayoutDrawer';
import { NotifyStack } from './components/NotifyStack';
import { registeredPlugins } from './plugins.gen';
import { useSideCenter } from './sdk/client';
import { useKeepAwake } from './sdk/keepAwake';
import { buildDefaultLayout, loadLayout, resolveAllBackgrounds, resolveAllSlots, saveLayout } from './sdk/layout';
import type { LayoutConfig } from './sdk/types';

const PIXEL_SHIFT_PATH: ReadonlyArray<readonly [number, number]> = [
  [0, 0],
  [3, 0],
  [4, 2],
  [3, 4],
  [0, 4],
  [-3, 4],
  [-4, 2],
  [-3, 0],
  [-4, -2],
  [-3, -4],
  [0, -4],
  [3, -4],
];

export const App: React.FC = () => {
  const { hubConnected, pcConnected, states, notifications, dismissNotification, invokeAction } = useSideCenter();

  const allSlots = useMemo(() => resolveAllSlots(registeredPlugins), []);
  const allBackgrounds = useMemo(() => resolveAllBackgrounds(registeredPlugins), []);
  const slotMap = useMemo(() => new Map(allSlots.map((s) => [s.slotId, s])), [allSlots]);

  const [layout, setLayout] = useState<LayoutConfig>(() => loadLayout(allSlots, allBackgrounds));
  const [transientCenter, setTransientCenter] = useState<string | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [shiftIdx, setShiftIdx] = useState(0);
  const [isWideScreen, setIsWideScreen] = useState(() =>
    typeof window !== 'undefined'
      ? window.matchMedia('(min-width: 1024px) and (min-height: 600px)').matches
      : false
  );
  const keepAwakeStatus = useKeepAwake(layout.keepAwake);
  const swipeRef = useRef<{
    x: number;
    y: number;
    scrollEl: HTMLElement | null;
    startScrollTop: number;
  } | null>(null);

  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1024px) and (min-height: 600px)');
    const onChange = (e: MediaQueryListEvent) => setIsWideScreen(e.matches);
    setIsWideScreen(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  useEffect(() => {
    document.documentElement.dataset.theme = layout.oled ? 'oled' : 'dark-modern';
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', layout.oled ? '#000000' : '#181818');
    }
  }, [layout.oled]);

  useEffect(() => {
    if (!layout.burnInGuard) {
      setShiftIdx(0);
      return;
    }
    const id = window.setInterval(() => {
      setShiftIdx((i) => (i + 1) % PIXEL_SHIFT_PATH.length);
    }, 45_000);
    return () => window.clearInterval(id);
  }, [layout.burnInGuard]);

  const [shiftX, shiftY] = layout.burnInGuard ? PIXEL_SHIFT_PATH[shiftIdx] : [0, 0];

  const updateLayout = (next: LayoutConfig) => {
    setLayout(next);
    saveLayout(next);
  };

  const resetLayout = () => {
    setTransientCenter(null);
    const def = buildDefaultLayout(allSlots, allBackgrounds);
    updateLayout(def);
  };

  const selectCenterTab = (slotId: string) => {
    if (transientCenter && slotId === transientCenter) return;
    setTransientCenter(null);
    updateLayout({ ...layout, activeCenter: slotId });
  };

  const navigateToSlot = (target: string) => {
    const resolved =
      allSlots.find((s) => s.zone === 'center' && s.slotId === target) ||
      allSlots.find((s) => s.zone === 'center' && s.pluginId === target);
    if (!resolved) return;
    if (layout.center.includes(resolved.slotId)) {
      setTransientCenter(null);
      setLayout((prev) => {
        if (prev.activeCenter === resolved.slotId) return prev;
        const next: LayoutConfig = { ...prev, activeCenter: resolved.slotId };
        saveLayout(next);
        return next;
      });
    } else {
      // Display temporarily without enabling in layout.center; disappears on tab switch.
      setTransientCenter(resolved.slotId);
    }
  };

  const activeTransient =
    transientCenter && !layout.center.includes(transientCenter) && slotMap.has(transientCenter)
      ? transientCenter
      : null;

  const centerSlots = (activeTransient ? [...layout.center, activeTransient] : layout.center)
    .map((id) => slotMap.get(id))
    .filter((s): s is NonNullable<typeof s> => Boolean(s));

  const rightSlots = layout.right
    .map((id) => slotMap.get(id))
    .filter((s): s is NonNullable<typeof s> => Boolean(s));

  const bottomSlot = layout.bottom ? slotMap.get(layout.bottom) : undefined;
  const activeBackgrounds = allBackgrounds.filter((b) => layout.backgrounds.includes(b.pluginId));

  const activeCenterId = activeTransient ?? layout.activeCenter;
  const activeIdx = Math.max(
    0,
    centerSlots.findIndex((s) => s.slotId === activeCenterId)
  );

  const isGridMode =
    centerSlots.length > 1 &&
    (layout.centerMode === 'grid' || (layout.centerMode === 'auto' && isWideScreen));

  const bottomHiddenByCenter = Boolean(
    bottomSlot &&
      (isGridMode
        ? centerSlots.some((s) => s.pluginId === bottomSlot.pluginId)
        : centerSlots[activeIdx]?.pluginId === bottomSlot.pluginId)
  );

  const toggleFullscreen = () => {
    if (!document.fullscreenElement) {
      document.documentElement.requestFullscreen?.().catch(() => {});
    } else {
      document.exitFullscreen?.().catch(() => {});
    }
  };

  const findScrollableAncestor = (target: EventTarget | null, boundary: HTMLElement): HTMLElement | null => {
    let el = target instanceof HTMLElement ? target : null;
    while (el && el !== boundary) {
      if (el.scrollHeight > el.clientHeight + 2) {
        const oy = window.getComputedStyle(el).overflowY;
        if (oy === 'auto' || oy === 'scroll') return el;
      }
      el = el.parentElement;
    }
    return null;
  };

  const handleStageTouchStart = (e: React.TouchEvent<HTMLElement>) => {
    if (isGridMode || e.touches.length !== 1 || centerSlots.length <= 1) {
      swipeRef.current = null;
      return;
    }
    const t = e.touches[0];
    const scrollEl = findScrollableAncestor(e.target, e.currentTarget);
    swipeRef.current = {
      x: t.clientX,
      y: t.clientY,
      scrollEl,
      startScrollTop: scrollEl ? scrollEl.scrollTop : 0,
    };
  };

  const handleStageTouchEnd = (e: React.TouchEvent<HTMLElement>) => {
    const start = swipeRef.current;
    swipeRef.current = null;
    if (!start || e.changedTouches.length === 0 || centerSlots.length <= 1) return;

    const t = e.changedTouches[0];
    const dx = t.clientX - start.x;
    const dy = t.clientY - start.y;
    if (Math.abs(dy) < 48 || Math.abs(dy) < Math.abs(dx) * 1.25) return;

    if (start.scrollEl) {
      if (Math.abs(start.scrollEl.scrollTop - start.startScrollTop) > 2) return;
      if (dy > 0 && start.startScrollTop > 2) return;
      if (dy < 0 && start.startScrollTop + start.scrollEl.clientHeight < start.scrollEl.scrollHeight - 2) return;
    }

    const nextIdx =
      dy < 0
        ? Math.min(centerSlots.length - 1, activeIdx + 1)
        : Math.max(0, activeIdx - 1);
    if (nextIdx !== activeIdx) {
      selectCenterTab(centerSlots[nextIdx].slotId);
    }
  };

  return (
    <div
      className={`sc-viewport ${layout.safeInset > 0 ? 'has-inset' : ''}`}
      style={{ '--safe-min': `${layout.safeInset}px` } as React.CSSProperties}
    >
      <div
        className={`sc-deck ${rightSlots.length === 0 ? 'no-right' : ''} ${!bottomSlot ? 'no-bottom' : ''} ${bottomHiddenByCenter ? 'is-bottom-collapsed' : ''} ${layout.burnInGuard ? 'is-burnin-guard' : ''}`}
        style={
          layout.burnInGuard
            ? { transform: `translate3d(${shiftX}px, ${shiftY}px, 0)` }
            : undefined
        }
      >
      {/* LEFT RAIL: View Switcher + System Status + Edit Trigger */}
      <nav className="sc-left-rail" aria-label="Main view switcher">
        <div className="sc-rail-leds" title={`Hub: ${hubConnected ? 'OK' : 'OFF'} | PC: ${pcConnected ? 'OK' : 'OFF'}`}>
          <div className="sc-led-row">
            <span className={`sc-led ${hubConnected ? 'is-ok' : 'is-warn'}`} />
            <span>HUB</span>
          </div>
          <div className="sc-led-row">
            <span className={`sc-led ${pcConnected ? 'is-ok' : 'is-off'}`} />
            <span>PC</span>
          </div>
        </div>

        <div className="sc-rail-tabs">
          {centerSlots.map((slot, idx) => {
            const isActive = idx === activeIdx;
            const isTransient = slot.slotId === activeTransient;
            return (
              <button
                key={slot.slotId}
                className={`sc-rail-tab ${isActive ? 'is-active' : ''} ${isTransient ? 'is-transient' : ''}`}
                onClick={() => selectCenterTab(slot.slotId)}
                title={isTransient ? `${slot.label} (Temporary)` : slot.label}
              >
                <span className="sc-rail-tab-code">{slot.shortCode}</span>
                <span className="sc-rail-tab-label">{slot.label}</span>
              </button>
            );
          })}
        </div>

        <div className="sc-rail-tools">
          <button
            className={`sc-rail-tool ${drawerOpen ? 'is-active' : ''}`}
            onClick={() => setDrawerOpen((v) => !v)}
          >
            EDIT
          </button>
          <button className="sc-rail-tool" onClick={toggleFullscreen}>
            FULL
          </button>
        </div>
      </nav>

      {/* CENTER STAGE: Sliding Viewport (No Fade) */}
      <main
        className="sc-center-stage"
        onTouchStart={handleStageTouchStart}
        onTouchEnd={handleStageTouchEnd}
        onTouchCancel={() => {
          swipeRef.current = null;
        }}
      >
        {centerSlots.length === 0 ? (
          <div className="sc-center-empty">
            <div className="sc-tag">CENTER // EMPTY</div>
            <div className="sc-center-empty-title">NO CENTER VIEW ENABLED</div>
            <button className="sc-sharp-btn is-accent" onClick={() => setDrawerOpen(true)}>
              OPEN LAYOUT EDITOR
            </button>
          </div>
        ) : isGridMode ? (
          <div className="sc-center-grid" data-count={centerSlots.length}>
            {centerSlots.map((slot, idx) => {
              const Comp = slot.Component;
              const isFocused = idx === activeIdx;
              return (
                <section
                  key={slot.slotId}
                  className={`sc-grid-pane ${isFocused ? 'is-focused' : ''}`}
                  onPointerDown={() => {
                    if (!isFocused) selectCenterTab(slot.slotId);
                  }}
                >
                  <Comp
                    state={states[slot.pluginId]}
                    pcConnected={pcConnected}
                    hubConnected={hubConnected}
                    invoke={(action, payload) => invokeAction(slot.pluginId, action, payload)}
                    navigate={navigateToSlot}
                  />
                </section>
              );
            })}
          </div>
        ) : (
          <div
            className="sc-center-track"
            style={{ transform: `translateY(-${activeIdx * 100}%)` }}
          >
            {centerSlots.map((slot) => {
              const Comp = slot.Component;
              return (
                <div key={slot.slotId} className="sc-center-slide">
                  <Comp
                    state={states[slot.pluginId]}
                    pcConnected={pcConnected}
                    hubConnected={hubConnected}
                    invoke={(action, payload) => invokeAction(slot.pluginId, action, payload)}
                    navigate={navigateToSlot}
                  />
                </div>
              );
            })}
          </div>
        )}
      </main>

      {/* RIGHT RAIL: Quick Actions & Compact Readouts */}
      {rightSlots.length > 0 && (
        <aside className="sc-right-rail" aria-label="Quick actions">
          {rightSlots.map((slot) => {
            const Comp = slot.Component;
            return (
              <div key={slot.slotId} className="sc-right-slot">
                <Comp
                  state={states[slot.pluginId]}
                  pcConnected={pcConnected}
                  hubConnected={hubConnected}
                  invoke={(action, payload) => invokeAction(slot.pluginId, action, payload)}
                  navigate={navigateToSlot}
                />
              </div>
            );
          })}
        </aside>
      )}

      {/* BOTTOM BAR: Persistent Dock (slides away smoothly when its plugin is shown in center stage) */}
      {bottomSlot && (
        <footer
          className={`sc-bottom-bar ${bottomHiddenByCenter ? 'is-collapsed' : ''}`}
          aria-hidden={bottomHiddenByCenter || undefined}
        >
          <div className="sc-bottom-inner">
            <bottomSlot.Component
              state={states[bottomSlot.pluginId]}
              pcConnected={pcConnected}
              hubConnected={hubConnected}
              invoke={(action, payload) => invokeAction(bottomSlot.pluginId, action, payload)}
              navigate={navigateToSlot}
            />
          </div>
        </footer>
      )}
      </div>

      {/* BACKGROUND PLUGINS (mounted outside .sc-deck so fixed overlays ignore burnInGuard transform) */}
      {activeBackgrounds.map((bg) => {
        const Comp = bg.Component;
        return (
          <Comp
            key={bg.pluginId}
            state={states[bg.pluginId]}
            pcConnected={pcConnected}
            hubConnected={hubConnected}
            invoke={(action, payload) => invokeAction(bg.pluginId, action, payload)}
            navigate={navigateToSlot}
          />
        );
      })}

      {/* SLIDING NOTIFICATION POPUP STACK */}
      <NotifyStack
        items={notifications}
        onDismiss={dismissNotification}
        onInvoke={invokeAction}
        onNavigate={navigateToSlot}
      />

      {/* SLIDING LAYOUT EDITOR DRAWER */}
      <LayoutDrawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        allSlots={allSlots}
        allBackgrounds={allBackgrounds}
        layout={layout}
        keepAwakeStatus={keepAwakeStatus}
        onChange={updateLayout}
        onReset={resetLayout}
      />
    </div>
  );
};
