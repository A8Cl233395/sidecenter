/**
 * SideCenter Deck UI primitives (design language v2).
 *
 * Plugins import from '../../../web/src/ui' and only write layout CSS of their own.
 * All colors / font sizes come from tokens in web/src/styles.css. See docs/design-language.md.
 */
import React, { useCallback, useEffect, useRef, useState } from 'react';

/* ==========================================================================
   TONE
   ========================================================================== */

/** Semantic state tone. idle = normal "nothing happening" (offline is idle, never red). */
export type Tone = 'live' | 'ok' | 'attn' | 'bad' | 'idle';

function cx(...parts: Array<string | false | null | undefined>): string {
  return parts.filter(Boolean).join(' ');
}

/* ==========================================================================
   ICONS (24 grid, 2px square-cap strokes; transport glyphs filled)
   ========================================================================== */

export type IconName =
  | 'prev'
  | 'next'
  | 'play'
  | 'pause'
  | 'close'
  | 'back'
  | 'reset'
  | 'chevron'
  | 'external'
  | 'drag'
  | 'settings'
  | 'plus'
  | 'minus'
  | 'mic'
  | 'mic-off'
  | 'headphone'
  | 'headphone-off'
  | 'record'
  | 'clock'
  | 'music'
  | 'perf'
  | 'opencode'
  | 'oopz'
  | 'usage';

const STROKE = {
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: 2,
  strokeLinecap: 'square' as const,
  strokeLinejoin: 'miter' as const,
};

function iconBody(name: IconName): React.ReactNode {
  switch (name) {
    case 'prev':
      return (
        <g fill="currentColor">
          <rect x="4" y="4" width="3" height="16" />
          <polygon points="20,4 8.5,12 20,20" />
        </g>
      );
    case 'next':
      return (
        <g fill="currentColor">
          <polygon points="4,4 15.5,12 4,20" />
          <rect x="17" y="4" width="3" height="16" />
        </g>
      );
    case 'play':
      return <polygon fill="currentColor" points="6,4 20,12 6,20" />;
    case 'pause':
      return (
        <g fill="currentColor">
          <rect x="5" y="4" width="5" height="16" />
          <rect x="14" y="4" width="5" height="16" />
        </g>
      );
    case 'record':
      return <rect fill="currentColor" x="6" y="6" width="12" height="12" />;
    case 'close':
      return (
        <g {...STROKE}>
          <line x1="6" y1="6" x2="18" y2="18" />
          <line x1="18" y1="6" x2="6" y2="18" />
        </g>
      );
    case 'back':
      return <polyline {...STROKE} points="15,5 8,12 15,19" />;
    case 'reset':
      return (
        <g {...STROKE}>
          <polyline points="4,4 4,10 10,10" />
          <path d="M5.5 14.5A7.5 7.5 0 1 0 6 8.5L4 10" />
        </g>
      );
    case 'chevron':
      return <polyline {...STROKE} points="9,5 16,12 9,19" />;
    case 'external':
      return (
        <g {...STROKE}>
          <polyline points="13,5 19,5 19,11" />
          <line x1="19" y1="5" x2="10" y2="14" />
          <polyline points="16,15 16,19 5,19 5,8 9,8" />
        </g>
      );
    case 'drag':
      return (
        <g {...STROKE}>
          <line x1="5" y1="8" x2="19" y2="8" />
          <line x1="5" y1="12" x2="19" y2="12" />
          <line x1="5" y1="16" x2="19" y2="16" />
        </g>
      );
    case 'settings':
      return (
        <g {...STROKE}>
          <line x1="4" y1="6" x2="13" y2="6" />
          <line x1="17" y1="6" x2="20" y2="6" />
          <rect x="13" y="4" width="4" height="4" />
          <line x1="4" y1="12" x2="7" y2="12" />
          <line x1="11" y1="12" x2="20" y2="12" />
          <rect x="7" y="10" width="4" height="4" />
          <line x1="4" y1="18" x2="13" y2="18" />
          <line x1="17" y1="18" x2="20" y2="18" />
          <rect x="13" y="16" width="4" height="4" />
        </g>
      );
    case 'plus':
      return (
        <g {...STROKE}>
          <line x1="12" y1="5" x2="12" y2="19" />
          <line x1="5" y1="12" x2="19" y2="12" />
        </g>
      );
    case 'minus':
      return <line {...STROKE} x1="5" y1="12" x2="19" y2="12" />;
    case 'mic':
    case 'mic-off':
      return (
        <g {...STROKE}>
          <rect x="9" y="3" width="6" height="11" />
          <path d="M5 11v1a7 7 0 0 0 14 0v-1" />
          <line x1="12" y1="19" x2="12" y2="22" />
          <line x1="8" y1="22" x2="16" y2="22" />
          {name === 'mic-off' && <line x1="3" y1="3" x2="21" y2="21" strokeWidth={2.4} />}
        </g>
      );
    case 'headphone':
    case 'headphone-off':
      return (
        <g {...STROKE}>
          <path d="M4 13v-1a8 8 0 0 1 16 0v1" />
          <rect x="3" y="13" width="4" height="7" />
          <rect x="17" y="13" width="4" height="7" />
          {name === 'headphone-off' && <line x1="3" y1="3" x2="21" y2="21" strokeWidth={2.4} />}
        </g>
      );
    case 'clock':
      return (
        <g {...STROKE}>
          <rect x="3" y="3" width="18" height="18" />
          <polyline points="12,7 12,12 16,12" />
        </g>
      );
    case 'music':
      return (
        <g>
          <path {...STROKE} d="M9 17V5l11-2v12" />
          <rect fill="currentColor" x="5" y="15" width="4" height="4" />
          <rect fill="currentColor" x="16" y="13" width="4" height="4" />
        </g>
      );
    case 'perf':
      return <polyline {...STROKE} points="2,13 6,13 9,5 13,19 16,10 19,13 22,13" />;
    case 'opencode':
      return (
        <g>
          <rect x="9" y="10.5" width="6" height="6.5" fill="currentColor" opacity="0.4" />
          <path
            fill="currentColor"
            fillRule="evenodd"
            clipRule="evenodd"
            d="M6 4h12v16H6V4Zm3 3v10h6V7H9Z"
          />
        </g>
      );
    case 'oopz':
      return (
        <g>
          <path
            fill="currentColor"
            d="M4.5 5h12L18 6.5V8l-5.3 5.3-2.1-2.1L13.8 8H4.5V5Z"
          />
          <path
            fill="currentColor"
            d="M8.5 9.1l2.1 2.1L6.8 15h8.7v3h-11L3 16.5v-1.9l5.5-5.5Z"
          />
          <rect x="17.5" y="15" width="3" height="3" fill="var(--accent-text)" />
        </g>
      );
    case 'usage':
      return (
        <g>
          <rect fill="currentColor" x="4" y="13" width="4" height="7" />
          <rect fill="currentColor" x="10" y="8" width="4" height="12" />
          <rect fill="currentColor" x="16" y="4" width="4" height="16" />
        </g>
      );
  }
}

export const Icon: React.FC<{ name: IconName; size?: number; className?: string }> = ({
  name,
  size = 20,
  className,
}) => (
  <svg
    className={cx('ui-icon', className)}
    viewBox="0 0 24 24"
    width={size}
    height={size}
    aria-hidden="true"
    focusable="false"
  >
    {iconBody(name)}
  </svg>
);

/* ==========================================================================
   STATUS ATOMS
   ========================================================================== */

/** 8x8 status square. Shape encodes state too: filled (live/ok/bad), half (attn), hollow (idle). */
export const Led: React.FC<{ tone: Tone; className?: string; title?: string }> = ({ tone, className, title }) => (
  <span className={cx('ui-led', className)} data-tone={tone} title={title} aria-hidden={title ? undefined : true} />
);

/** View kicker tag: short English code, e.g. "MEDIA" or "OOPZ // VOICE". */
export const Kicker: React.FC<{ children: React.ReactNode }> = ({ children }) => (
  <span className="ui-kicker">{children}</span>
);

/** Outlined state word, e.g. <Badge tone="ok">已连接</Badge>. */
export const Badge: React.FC<{ tone: Tone; children: React.ReactNode; led?: boolean }> = ({
  tone,
  children,
  led = true,
}) => (
  <span className="ui-badge" data-tone={tone}>
    {led && <Led tone={tone} />}
    <span className="ui-badge-text">{children}</span>
  </span>
);

/** Count chip: mono number + state word. live/attn/ok/bad are filled, idle outlined. */
export const Count: React.FC<{ tone: Tone; value?: number | string; label: string }> = ({ tone, value, label }) => (
  <span className="ui-count" data-tone={tone}>
    {value !== undefined && <span className="ui-count-num">{value}</span>}
    <span className="ui-count-label">{label}</span>
  </span>
);

/** Standard 32px header row for center views. */
export const ViewHeader: React.FC<{
  kicker: React.ReactNode;
  badge?: React.ReactNode;
  right?: React.ReactNode;
}> = ({ kicker, badge, right }) => (
  <div className="ui-viewhead">
    <div className="ui-viewhead-group">
      <Kicker>{kicker}</Kicker>
      {badge}
    </div>
    {right && <div className="ui-viewhead-group is-right">{right}</div>}
  </div>
);

/** Empty / offline state: what happened + what to do. */
export const EmptyState: React.FC<{
  title: React.ReactNode;
  hint?: React.ReactNode;
  kicker?: React.ReactNode;
  action?: React.ReactNode;
  className?: string;
}> = ({ title, hint, kicker, action, className }) => (
  <div className={cx('ui-empty', className)}>
    {kicker && <Kicker>{kicker}</Kicker>}
    <div className="ui-empty-title">{title}</div>
    {hint && <div className="ui-empty-hint">{hint}</div>}
    {action && <div className="ui-empty-action">{action}</div>}
  </div>
);

/** Thin progress / usage bar. `color` should be a token, e.g. 'var(--data-ram)'. */
export const Bar: React.FC<{ value: number; color?: string; thin?: boolean; className?: string }> = ({
  value,
  color,
  thin,
  className,
}) => (
  <div className={cx('ui-bar', thin && 'is-thin', className)}>
    <div
      className="ui-bar-fill"
      style={{
        width: `${Math.max(0, Math.min(100, value))}%`,
        ...(color ? { background: color } : null),
      }}
    />
  </div>
);

/* ==========================================================================
   FEEDBACK: press -> pending (>150ms) -> result wipe
   ========================================================================== */

export type ActionResult = 'ok' | 'bad' | null;

/**
 * Runs an async action with the standard feedback protocol.
 * - pending flips on only if the action takes longer than 150ms
 * - flashOk: show an ok wipe (fire-and-forget actions); toggles rely on authoritative state instead
 * - failures always flash a bad wipe for 1.6s
 */
export function useAction() {
  const [pending, setPending] = useState(false);
  const [result, setResult] = useState<ActionResult>(null);
  const busyRef = useRef(false);
  const timers = useRef<number[]>([]);

  useEffect(
    () => () => {
      timers.current.forEach((t) => window.clearTimeout(t));
      timers.current = [];
    },
    []
  );

  const later = (fn: () => void, ms: number) => {
    const id = window.setTimeout(() => {
      timers.current = timers.current.filter((t) => t !== id);
      fn();
    }, ms);
    timers.current.push(id);
    return id;
  };

  const run = useCallback(async (fn: () => Promise<unknown>, opts?: { flashOk?: boolean }) => {
    if (busyRef.current) return false;
    busyRef.current = true;
    setResult(null);
    const pendingTimer = later(() => setPending(true), 150);
    let ok = true;
    try {
      await fn();
      if (opts?.flashOk) {
        setResult('ok');
        later(() => setResult(null), 1200);
      }
    } catch {
      ok = false;
      setResult('bad');
      later(() => setResult(null), 1600);
    } finally {
      window.clearTimeout(pendingTimer);
      timers.current = timers.current.filter((t) => t !== pendingTimer);
      setPending(false);
      busyRef.current = false;
    }
    return ok;
  }, []);

  return { run, pending, result };
}

/** Geometric indeterminate bar on the bottom edge of a relatively-positioned host. */
export const PendingBar: React.FC<{ active: boolean }> = ({ active }) =>
  active ? <span className="ui-pending" aria-hidden="true" /> : null;

/** Full-surface result wipe layer; host sets data-result="ok|bad" (or data-armed). */
export const Wipe: React.FC = () => <span className="ui-wipe" aria-hidden="true" />;

/* ==========================================================================
   BUTTONS
   ========================================================================== */

export type BtnVariant = 'primary' | 'secondary' | 'ghost';

export interface BtnProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: BtnVariant;
  size?: 'md' | 'sm';
  icon?: IconName;
  pending?: boolean;
  result?: ActionResult;
  block?: boolean;
}

export const Btn: React.FC<BtnProps> = ({
  variant = 'secondary',
  size = 'md',
  icon,
  pending = false,
  result = null,
  block,
  className,
  children,
  onClick,
  type,
  ...rest
}) => (
  <button
    type={type ?? 'button'}
    className={cx('ui-btn', `is-${variant}`, size === 'sm' && 'is-sm', block && 'is-block', className)}
    data-result={result ?? undefined}
    aria-busy={pending || undefined}
    onClick={(e) => {
      if (pending) return;
      onClick?.(e);
    }}
    {...rest}
  >
    <Wipe />
    <span className="ui-btn-body">
      {icon && <Icon name={icon} size={size === 'sm' ? 16 : 20} />}
      {children !== undefined && children !== null && <span className="ui-btn-text">{children}</span>}
    </span>
    <PendingBar active={pending} />
  </button>
);

/** Square icon button. `fill` makes it match the container height (dock buttons). */
export const IconBtn: React.FC<
  Omit<BtnProps, 'variant' | 'children' | 'icon' | 'size'> & {
    icon: IconName;
    label: string;
    active?: boolean;
    fill?: boolean;
    iconSize?: number;
  }
> = ({ icon, label, active, fill, iconSize = 20, pending = false, result = null, className, onClick, ...rest }) => (
  <button
    type="button"
    className={cx('ui-iconbtn', fill && 'is-fill', active && 'is-on', className)}
    aria-label={label}
    title={label}
    data-result={result ?? undefined}
    aria-busy={pending || undefined}
    onClick={(e) => {
      if (pending) return;
      onClick?.(e);
    }}
    {...rest}
  >
    <Wipe />
    <span className="ui-btn-body">
      <Icon name={icon} size={iconSize} />
    </span>
    <PendingBar active={pending} />
  </button>
);

/** Two-tap confirm for destructive actions: first tap arms (3s danger wipe), second tap fires. */
export const ConfirmBtn: React.FC<
  Omit<BtnProps, 'onClick'> & { onConfirm: () => void; confirmLabel?: string }
> = ({ onConfirm, confirmLabel = 'Tap again', children, ...rest }) => {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = window.setTimeout(() => setArmed(false), 3000);
    return () => window.clearTimeout(t);
  }, [armed]);
  return (
    <Btn
      {...rest}
      data-armed={armed || undefined}
      onClick={() => {
        if (armed) {
          setArmed(false);
          onConfirm();
        } else {
          setArmed(true);
        }
      }}
    >
      {armed ? confirmLabel : children}
    </Btn>
  );
};

/* ==========================================================================
   FORM CONTROLS
   ========================================================================== */

/** Sliding square switch (geometric). */
export const Toggle: React.FC<{
  checked: boolean;
  onChange: (next: boolean) => void;
  label: string;
  disabled?: boolean;
}> = ({ checked, onChange, label, disabled }) => (
  <button
    type="button"
    role="switch"
    aria-checked={checked}
    aria-label={label}
    disabled={disabled}
    className={cx('ui-toggle', checked && 'is-on')}
    onClick={() => onChange(!checked)}
  >
    <span className="ui-toggle-track">
      <span className="ui-toggle-thumb" />
    </span>
  </button>
);

export function Seg<T extends string>({
  options,
  value,
  onChange,
  label,
}: {
  options: ReadonlyArray<readonly [T, string]>;
  value: T;
  onChange: (next: T) => void;
  label: string;
}) {
  return (
    <div className="ui-seg" role="radiogroup" aria-label={label}>
      {options.map(([v, text]) => (
        <button
          key={v}
          type="button"
          role="radio"
          aria-checked={value === v}
          className={value === v ? 'is-on' : ''}
          onClick={() => onChange(v)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

/* ==========================================================================
   RIGHT-RAIL TILE (readout type: whole tile taps to navigate)
   ========================================================================== */

export const Tile: React.FC<{
  label: string;
  tone?: Tone;
  /** Show tone stripe + raised surface (use for live/attn emphasis) */
  emphasize?: boolean;
  value: React.ReactNode;
  sub?: React.ReactNode;
  onOpen: () => void;
  title?: string;
  className?: string;
}> = ({ label, tone, emphasize, value, sub, onOpen, title, className }) => (
  <button
    type="button"
    className={cx('ui-tile', emphasize && 'is-emph', className)}
    data-tone={tone}
    onClick={onOpen}
    title={title}
  >
    <span className="ui-tile-head">
      <span className="ui-tile-label">{label}</span>
      <span className="ui-tile-meta">
        {tone && <Led tone={tone} />}
        <Icon name="chevron" size={12} className="ui-tile-chev" />
      </span>
    </span>
    <span className="ui-tile-value">{value}</span>
    {sub !== undefined && <span className="ui-tile-sub">{sub}</span>}
  </button>
);
