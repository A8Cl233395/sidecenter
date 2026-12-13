import React, { useEffect, useMemo, useRef, useState } from 'react';
import { LayoutDrawer } from './components/LayoutDrawer';
import { NotifyStack } from './components/NotifyStack';
import { registeredPlugins } from './plugins.gen';
import { useSideCenter } from './sdk/client';
import { useKeepAwake } from './sdk/keepAwake';
import { buildDefaultLayout, loadLayout, resolveAllBackgrounds, resolveAllSlots, saveLayout } from './sdk/layout';
import type { LayoutConfig } from './sdk/types';
import { Btn, EmptyState, Icon, Led } from './ui';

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

function isRunningInApp(): boolean {
  if (typeof window === 'undefined') return false;
  if (window.matchMedia('(display-mode: standalone)').matches) return true;
  if (window.matchMedia('(display-mode: fullscreen)').matches) return true;
  if ((navigator as Navigator & { standalone?: boolean }).standalone === true) return true;
  if (/;\s*wv\)|SideCenterApp/i.test(navigator.userAgent)) return true;
  return false;
}

export const App: React.FC = () => {
  const { hubConnected, pcConnected, states, notifications, dismissNotification, invokeAction } = useSideCenter();

  const allSlots = useMemo(() => resolveAllSlots(registeredPlugins), []);
  const allBackgrounds = useMemo(() => resolveAllBackgrounds(registeredPlugins), []);
  const slotMap = useMemo(() => new Map(allSlots.map((s) => [s.slotId, s])), [allSlots]);
  const inApp = useMemo(() => isRunningInApp(), []);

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
    target: Node | null;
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

  const shouldIgnoreStageSwipe = (target: EventTarget | null, boundary: HTMLElement): boolean => {
    let el: Element | null =
      target instanceof Element
        ? target
        : target instanceof Node
          ? target.parentElement
          : null;
    while (el && el !== boundary) {
      if (el.matches('input, textarea, select, [data-no-swipe]')) {
        return true;
      }
      const style = window.getComputedStyle(el);
      const oy = style.overflowY;
      const ox = style.overflowX;
      if (oy === 'auto' || oy === 'scroll' || ox === 'auto' || ox === 'scroll') {
        return true;
      }
      el = el.parentElement;
    }
    return false;
  };

  const handleStageTouchStart = (e: React.TouchEvent<HTMLElement>) => {
    if (isGridMode || e.touches.length !== 1 || centerSlots.length <= 1) {
      swipeRef.current = null;
      return;
    }
    if (shouldIgnoreStageSwipe(e.target, e.currentTarget)) {
      swipeRef.current = null;
      return;
    }
    const t = e.touches[0];
    swipeRef.current = {
      x: t.clientX,
      y: t.clientY,
      target: e.target instanceof Node ? e.target : null,
    };
  };

  const handleStageTouchMove = (e: React.TouchEvent<HTMLElement>) => {
    if (e.touches.length !== 1) {
      swipeRef.current = null;
    }
  };

  const handleStageScrollCapture = (e: React.UIEvent<HTMLElement>) => {
    const start = swipeRef.current;
    if (start?.target && e.target instanceof Node && e.target.contains(start.target)) {
      swipeRef.current = null;
    }
  };

  const handleStageTouchEnd = (e: React.TouchEvent<HTMLElement>) => {
    const start = swipeRef.current;
    swipeRef.current = null;
    if (!start || e.changedTouches.length === 0 || centerSlots.length <= 1) return;

    const t = e.changedTouches[0];
    const dx = t.clientX - start.x;
    const dy = t.clientY - start.y;
    if (Math.abs(dy) < 48 || Math.abs(dy) < Math.abs(dx) * 1.25) return;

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
      className="sc-viewport"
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
        {/* LEFT RAIL */}
        <nav className="sc-left-rail" aria-label="Main view switcher">
          <div
            className="sc-rail-leds"
            title={`HUB: ${hubConnected ? 'Online' : 'Reconnecting'} · PC: ${pcConnected ? 'Online' : 'Offline'}`}
          >
            <div className="sc-led-row">
              <Led tone={hubConnected ? 'ok' : 'attn'} />
              <span>HUB</span>
            </div>
            <div className="sc-led-row">
              <Led tone={pcConnected ? 'ok' : 'idle'} />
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
                  type="button"
                  className={`sc-rail-tab ${isActive ? 'is-active' : ''} ${isTransient ? 'is-transient' : ''}`}
                  onClick={() => selectCenterTab(slot.slotId)}
                  aria-current={isActive ? 'page' : undefined}
                  title={isTransient ? `${slot.label} (Temporary)` : slot.label}
                >
                  {isTransient && <span className="sc-rail-tab-temp">TEMP</span>}
                  {slot.icon ? (
                    <Icon name={slot.icon} size={22} className="sc-rail-tab-icon" />
                  ) : (
                    <span className="sc-rail-tab-code">{slot.shortCode}</span>
                  )}
                  <span className="sc-rail-tab-label">{slot.label}</span>
                </button>
              );
            })}
          </div>

          <div className="sc-rail-tools">
            <button
              type="button"
              className={`sc-rail-tool ${drawerOpen ? 'is-active' : ''}`}
              onClick={() => setDrawerOpen((v) => !v)}
            >
              EDIT
            </button>
            {!inApp && (
              <button type="button" className="sc-rail-tool" onClick={toggleFullscreen}>
                FULL
              </button>
            )}
          </div>
        </nav>

        {/* CENTER STAGE */}
        <main
          className="sc-center-stage"
          onTouchStart={handleStageTouchStart}
          onTouchMove={handleStageTouchMove}
          onTouchEnd={handleStageTouchEnd}
          onScrollCapture={handleStageScrollCapture}
          onTouchCancel={() => {
            swipeRef.current = null;
          }}
        >
          {centerSlots.length === 0 ? (
            <div className="sc-center-empty">
              <EmptyState
                kicker="CENTER"
                title="No center views enabled"
                hint="Open layout settings to enable views for the center stage."
                action={
                  <Btn variant="primary" onClick={() => setDrawerOpen(true)}>
                    Open Layout
                  </Btn>
                }
              />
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
            <>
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
              {centerSlots.length > 1 && (
                <div className="sc-center-pager" aria-hidden="true">
                  {centerSlots.map((slot, idx) => (
                    <span
                      key={slot.slotId}
                      className={`sc-center-pager-tick ${idx === activeIdx ? 'is-active' : ''}`}
                    />
                  ))}
                </div>
              )}
            </>
          )}
        </main>

        {/* RIGHT RAIL */}
        {rightSlots.length > 0 && (
          <aside className="sc-right-rail" aria-label="Quick actions and readouts">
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

        {/* BOTTOM DOCK */}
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

      {/* BACKGROUND PLUGINS */}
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

      {/* NOTIFICATIONS (tiered: top banner / centered modal) */}
      <NotifyStack
        items={notifications}
        onDismiss={dismissNotification}
        onInvoke={invokeAction}
        onNavigate={navigateToSlot}
      />

      {/* LAYOUT EDITOR DRAWER */}
      <LayoutDrawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        allSlots={allSlots}
        allBackgrounds={allBackgrounds}
        layout={layout}
        keepAwakeStatus={keepAwakeStatus}
        states={states}
        pcConnected={pcConnected}
        hubConnected={hubConnected}
        onInvoke={invokeAction}
        onNavigate={(target) => {
          navigateToSlot(target);
          setDrawerOpen(false);
        }}
        onChange={updateLayout}
        onReset={resetLayout}
      />
    </div>
  );
};
