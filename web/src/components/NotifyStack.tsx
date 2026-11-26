import React, { useEffect, useRef, useState } from 'react';
import type { NotificationItem, NotifyAction } from '../sdk/types';

interface NotifyStackProps {
  items: NotificationItem[];
  onDismiss: (id: string) => void;
  onInvoke: (plugin: string, action: string, payload?: unknown) => Promise<unknown>;
  onNavigate: (target: string) => void;
}

const DEFAULT_DURATION_MS = 6000;
const EXIT_ANIM_MS = 180;

const NotifyCard: React.FC<{
  item: NotificationItem;
  onDismiss: (id: string) => void;
  onInvoke: (plugin: string, action: string, payload?: unknown) => Promise<unknown>;
  onNavigate: (target: string) => void;
}> = ({ item, onDismiss, onInvoke, onNavigate }) => {
  const [exiting, setExiting] = useState(false);
  const [busy, setBusy] = useState(false);
  const doneRef = useRef(false);

  const duration =
    item.durationMs === undefined || item.durationMs === 0
      ? DEFAULT_DURATION_MS
      : item.durationMs;

  const closeWithSlide = () => {
    if (doneRef.current) return;
    doneRef.current = true;
    setExiting(true);
    window.setTimeout(() => onDismiss(item.id), EXIT_ANIM_MS);
  };

  useEffect(() => {
    if (duration < 0) return;
    const t = window.setTimeout(closeWithSlide, duration);
    return () => window.clearTimeout(t);
  }, [item.id, duration]);

  const runAction = (act: NotifyAction) => {
    if (busy) return;
    setBusy(true);
    if (act.navigateSlot) {
      onNavigate(act.navigateSlot);
    }
    if (act.plugin && act.action) {
      onInvoke(act.plugin, act.action, act.payload).catch(() => {});
    }
    closeWithSlide();
  };

  const level = item.level || 'info';
  const clickable = Boolean(
    item.click && ((item.click.plugin && item.click.action) || item.click.navigateSlot)
  );
  const clickHint =
    item.click?.navigateSlot && !(item.click.plugin && item.click.action)
      ? 'TAP TO VIEW →'
      : 'TAP TO OPEN ON PC ↗';
  const timeStr = item.ts
    ? new Date(item.ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
    : '';

  return (
    <div
      className={`sc-notify-card is-${level} ${clickable ? 'is-clickable' : ''} ${exiting ? 'is-exiting' : ''}`}
      role={clickable ? 'button' : 'status'}
      tabIndex={clickable ? 0 : undefined}
      onClick={() => {
        if (item.click) runAction(item.click);
      }}
      onKeyDown={(e) => {
        if (item.click && (e.key === 'Enter' || e.key === ' ')) {
          e.preventDefault();
          runAction(item.click);
        }
      }}
    >
      <div className="sc-notify-head">
        <div className="sc-notify-meta">
          <span className="sc-notify-source">{(item.source || item.plugin || 'SYSTEM').toUpperCase()}</span>
          {timeStr && <span className="sc-notify-time">{timeStr}</span>}
        </div>
        <button
          type="button"
          className="sc-notify-close"
          aria-label="Dismiss notification"
          onClick={(e) => {
            e.stopPropagation();
            closeWithSlide();
          }}
        >
          ×
        </button>
      </div>

      {item.title && <div className="sc-notify-title">{item.title}</div>}
      {item.body && <div className="sc-notify-body">{item.body}</div>}

      {(item.actions && item.actions.length > 0) ? (
        <div className="sc-notify-actions" onClick={(e) => e.stopPropagation()}>
          {item.actions.map((act, idx) => (
            <button
              key={`${act.action || act.navigateSlot || 'act'}-${idx}`}
              type="button"
              className="sc-notify-act-btn"
              disabled={busy}
              onClick={() => runAction(act)}
            >
              {act.label || act.action || act.navigateSlot}
            </button>
          ))}
        </div>
      ) : clickable ? (
        <div className="sc-notify-foot">
          <span className="sc-notify-hint">{clickHint}</span>
        </div>
      ) : null}

      {duration > 0 && (
        <div className="sc-notify-timer-track" aria-hidden="true">
          <div
            className="sc-notify-timer-fill"
            style={{ animationDuration: `${duration}ms` }}
          />
        </div>
      )}
    </div>
  );
};

export const NotifyStack: React.FC<NotifyStackProps> = ({ items, onDismiss, onInvoke, onNavigate }) => {
  if (items.length === 0) return null;
  return (
    <>
      <div
        className="sc-notify-backdrop"
        aria-hidden="true"
        onClick={() => {
          for (const item of items) {
            onDismiss(item.id);
          }
        }}
      />
      <div className="sc-notify-stack" aria-live="polite">
        {items.map((item) => (
          <NotifyCard
            key={item.id}
            item={item}
            onDismiss={onDismiss}
            onInvoke={onInvoke}
            onNavigate={onNavigate}
          />
        ))}
      </div>
    </>
  );
};
