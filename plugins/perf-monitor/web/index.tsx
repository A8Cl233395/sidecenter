import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import {
  Badge,
  Bar,
  Btn,
  ConfirmBtn,
  EmptyState,
  Icon,
  IconBtn,
  Kicker,
  PendingBar,
  Seg,
  useAction,
  ViewHeader,
} from '../../../web/src/ui';
import './style.css';

interface PerfState {
  fpsActive?: boolean;
  fpsAvg?: number;
  fpsLow1?: number;
  fpsMax?: number;

  cpuAvgPct?: number;
  cpuMaxCore?: number;
  cpuTempC?: number;
  cpuAvgGhz?: number;
  cpuMaxGhz?: number;

  gpuAvailable?: boolean;
  gpuName?: string;
  gpuUsagePct?: number;
  gpuTempC?: number;
  gpuHotspotC?: number;
  gpuClockMhz?: number;
  gpuPowerW?: number;
  vramUsedGb?: number;
  vramTotalGb?: number;

  ramUsedGb?: number;
  ramTotalGb?: number;
  updatedAt?: number;
}

type ProcSort = 'cpu' | 'ram' | 'gpu' | 'vram';
type GroupMode = 'grp' | 'pid';
type DetailMode = 'proc' | 'fps';

interface ProcessItem {
  key: string;
  name: string;
  exeName?: string;
  pid: number;
  pids?: number[];
  count: number;
  cpuPct: number;
  ramMb: number;
  gpuPct: number;
  vramMb: number;
  gpuEngine?: string;
  threads: number;
  hasWindow: boolean;
  protected: boolean;
  children?: ProcessItem[];
}

interface ProcessSnapshot {
  sort: ProcSort;
  grouped: boolean;
  totalProcs: number;
  items: ProcessItem[];
  updatedAt: number;
}

interface FPSHistoryPoint {
  ts: number;
  fpsAvg: number;
  fpsLow1: number;
  ftAvgMs: number;
  ftP99Ms: number;
}

interface FPSDistBucket {
  label: string;
  count: number;
  pct: number;
}

interface FPSDetailSnapshot {
  active: boolean;
  hasData: boolean;
  appName?: string;
  startedAt?: number;
  durationSec: number;
  totalFrames: number;
  currentFps: number;
  avgFps: number;
  low1Fps: number;
  low01Fps: number;
  minFps: number;
  maxFps: number;
  ftAvgMs: number;
  ftP95Ms: number;
  ftP99Ms: number;
  ftMaxMs: number;
  stutterCount: number;
  slow60Pct: number;
  history: FPSHistoryPoint[];
  distribution: FPSDistBucket[];
  gpuAvailable: boolean;
  gpuName?: string;
  gpuUsagePct: number;
  gpuTempC: number;
  gpuHotspotC?: number;
  gpuClockMhz?: number;
  gpuPowerW?: number;
  vramUsedGb: number;
  vramTotalGb: number;
  updatedAt: number;
}

const SORT_OPTIONS: ReadonlyArray<readonly [ProcSort, string]> = [
  ['cpu', 'CPU'],
  ['ram', 'RAM'],
  ['gpu', 'GPU'],
  ['vram', 'VRAM'],
];

const GROUP_OPTIONS: ReadonlyArray<readonly [GroupMode, string]> = [
  ['grp', 'GRP'],
  ['pid', 'PID'],
];

function fmt1(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? v.toFixed(1) : '--';
}

function fmt2(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? v.toFixed(2) : '--';
}

function fmtInt(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? Math.round(v).toString() : '--';
}

function fmtPct(v?: number): string {
  if (typeof v !== 'number' || Number.isNaN(v)) return '--';
  return v >= 10 ? `${Math.round(v)}%` : `${v.toFixed(1)}%`;
}

function fmtMemMB(mb?: number): string {
  if (typeof mb !== 'number' || Number.isNaN(mb) || mb <= 0) return '--';
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)}GB`;
  return `${Math.round(mb)}MB`;
}

function fmtDurSec(sec?: number): string {
  const s = Math.max(0, Math.floor(sec ?? 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  if (h > 0) return `${h}h${m.toString().padStart(2, '0')}m`;
  if (m > 0) return `${m}m${r.toString().padStart(2, '0')}s`;
  return `${r}s`;
}

function fmtFrames(n?: number): string {
  const v = n ?? 0;
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(2)}M`;
  if (v >= 10_000) return `${(v / 1000).toFixed(1)}k`;
  if (v >= 1_000) return `${(v / 1000).toFixed(2)}k`;
  return `${v}`;
}

function sortColorToken(sort: ProcSort): string {
  switch (sort) {
    case 'ram':
      return 'var(--data-ram)';
    case 'gpu':
    case 'vram':
      return 'var(--data-gpu)';
    default:
      return 'var(--data-cpu)';
  }
}

interface SparkSeries {
  data: number[];
  color: string;
  dashed?: boolean;
}

const Sparkline: React.FC<{
  series: SparkSeries[];
  max?: number;
  refLine?: { value: number; color: string };
}> = ({ series, max, refLine }) => {
  const maxLen = Math.max(0, ...series.map((s) => s.data.length));
  if (maxLen < 2) {
    return <div className="sc-spark-empty" />;
  }
  const allVals = series.flatMap((s) => s.data);
  if (refLine) allVals.push(refLine.value);
  const hi = max ?? Math.max(10, ...allVals);
  const w = 200;
  const h = 100;
  const toY = (v: number) => h - 2 - Math.min(1, Math.max(0, v / hi)) * (h - 4);

  return (
    <svg className="sc-spark" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none">
      <line x1="0" y1="2" x2={w} y2="2" stroke="var(--line)" strokeWidth="1" vectorEffect="non-scaling-stroke" />
      <line
        x1="0"
        y1="50"
        x2={w}
        y2="50"
        stroke="var(--line)"
        strokeWidth="1"
        strokeDasharray="3 3"
        vectorEffect="non-scaling-stroke"
      />
      <line x1="0" y1="98" x2={w} y2="98" stroke="var(--line)" strokeWidth="1" vectorEffect="non-scaling-stroke" />
      {refLine && (
        <line
          x1="0"
          y1={toY(refLine.value).toFixed(1)}
          x2={w}
          y2={toY(refLine.value).toFixed(1)}
          stroke={refLine.color}
          strokeWidth="1"
          strokeDasharray="2 3"
          vectorEffect="non-scaling-stroke"
        />
      )}
      {series.map((s, si) => {
        if (s.data.length < 2) return null;
        const pts = s.data
          .map((v, i) => {
            const x = (i / (s.data.length - 1)) * w;
            const y = toY(v);
            return `${x.toFixed(1)},${y.toFixed(1)}`;
          })
          .join(' ');
        return (
          <polyline
            key={si}
            fill="none"
            stroke={s.color}
            strokeWidth={s.dashed ? '1.5' : '2'}
            strokeDasharray={s.dashed ? '4 3' : undefined}
            vectorEffect="non-scaling-stroke"
            points={pts}
          />
        );
      })}
    </svg>
  );
};

/** Expandable Child Process Row inside a Task-Manager-style group */
const ChildProcessRow: React.FC<{
  child: ProcessItem;
  sort: ProcSort;
  expanded: boolean;
  pcConnected: boolean;
  onToggle: () => void;
  onFocus: (it: ProcessItem) => Promise<unknown>;
  onKill: (it: ProcessItem, isChild: boolean) => Promise<unknown>;
}> = ({ child, sort, expanded, pcConnected, onToggle, onFocus, onKill }) => {
  const focusAct = useAction();
  const killAct = useAction();

  return (
    <div className={`sc-proc-child ${expanded ? 'is-expanded' : ''}`}>
      <button
        type="button"
        className="sc-proc-row is-child"
        aria-expanded={expanded}
        onClick={onToggle}
      >
        <span className="sc-proc-name-col is-child">
          <span className="sc-proc-branch" aria-hidden="true" />
          <span className="sc-proc-name is-child u-ellipsis" title={child.exeName ? `${child.name} (${child.exeName})` : child.name}>
            {child.name}
          </span>
          {child.gpuEngine && (sort === 'gpu' || sort === 'vram') && (
            <span className="sc-proc-eng">{child.gpuEngine}</span>
          )}
        </span>
        <span className={`sc-proc-num ${sort === 'cpu' ? 'is-sort is-cpu' : ''}`}>
          {fmtPct(child.cpuPct)}
        </span>
        <span className={`sc-proc-num ${sort === 'ram' ? 'is-sort is-ram' : ''}`}>
          {fmtMemMB(child.ramMb)}
        </span>
        <span className={`sc-proc-num ${sort === 'gpu' ? 'is-sort is-gpu' : ''}`}>
          {child.gpuPct > 0 ? fmtPct(child.gpuPct) : '--'}
        </span>
        <span className={`sc-proc-num ${sort === 'vram' ? 'is-sort is-gpu' : ''}`}>
          {child.vramMb > 0 ? fmtMemMB(child.vramMb) : '--'}
        </span>
      </button>

      {expanded && (
        <div className="sc-proc-expand is-child">
          <div className="sc-proc-meta">
            <span>PID {child.pid}</span>
            {child.exeName && <span>{child.exeName}</span>}
            <span>{child.threads} thr</span>
            {child.gpuEngine && <span>GPU {child.gpuEngine}</span>}
            {child.protected && (
              <Badge tone="idle" led={false}>
                Protected
              </Badge>
            )}
          </div>
          <div className="sc-proc-actions">
            <Btn
              size="sm"
              icon="external"
              disabled={!pcConnected || !child.hasWindow}
              pending={focusAct.pending}
              result={focusAct.result}
              onClick={() => void focusAct.run(() => onFocus(child), { flashOk: true })}
              title={child.hasWindow ? 'Focus window on PC' : 'No visible window'}
            >
              Focus
            </Btn>
            <ConfirmBtn
              size="sm"
              variant="ghost"
              disabled={!pcConnected || child.protected}
              pending={killAct.pending}
              result={killAct.result}
              confirmLabel="Confirm"
              onConfirm={() => void killAct.run(() => onKill(child, true), { flashOk: true })}
              title={child.protected ? 'Protected system process' : 'Terminate this process'}
            >
              End Task
            </ConfirmBtn>
          </div>
        </div>
      )}
    </div>
  );
};

/** Single Process or Task-Manager Group Row with expandable tree & action bar */
const ProcessRow: React.FC<{
  item: ProcessItem;
  sort: ProcSort;
  barPct: number;
  expanded: boolean;
  expandedChildPid: number | null;
  pcConnected: boolean;
  onToggle: () => void;
  onToggleChild: (pid: number) => void;
  onFocus: (it: ProcessItem) => Promise<unknown>;
  onKill: (it: ProcessItem, isChild: boolean) => Promise<unknown>;
}> = ({
  item,
  sort,
  barPct,
  expanded,
  expandedChildPid,
  pcConnected,
  onToggle,
  onToggleChild,
  onFocus,
  onKill,
}) => {
  const focusAct = useAction();
  const killAct = useAction();
  const accent = sortColorToken(sort);
  const children = item.children ?? [];
  const isGroup = item.count > 1 && children.length > 0;
  const hiddenCount = isGroup && item.count > children.length ? item.count - children.length : 0;

  return (
    <div className={`sc-proc-item ${expanded ? 'is-expanded' : ''}`}>
      <button
        type="button"
        className="sc-proc-row"
        aria-expanded={expanded}
        onClick={onToggle}
      >
        <span className="sc-proc-name-col">
          {isGroup ? (
            <Icon
              name="chevron"
              size={14}
              className={`sc-proc-tree-chev ${expanded ? 'is-open' : ''}`}
            />
          ) : (
            <span className="sc-proc-tree-spacer" aria-hidden="true" />
          )}
          <span
            className="sc-proc-name u-ellipsis"
            title={item.exeName ? `${item.name} (${item.exeName})` : item.name}
          >
            {item.name}
          </span>
          {item.count > 1 && <span className="sc-proc-cnt">({item.count})</span>}
          {item.gpuEngine && (sort === 'gpu' || sort === 'vram') && (
            <span className="sc-proc-eng">{item.gpuEngine}</span>
          )}
        </span>
        <span className={`sc-proc-num ${sort === 'cpu' ? 'is-sort is-cpu' : ''}`}>
          {fmtPct(item.cpuPct)}
        </span>
        <span className={`sc-proc-num ${sort === 'ram' ? 'is-sort is-ram' : ''}`}>
          {fmtMemMB(item.ramMb)}
        </span>
        <span className={`sc-proc-num ${sort === 'gpu' ? 'is-sort is-gpu' : ''}`}>
          {item.gpuPct > 0 ? fmtPct(item.gpuPct) : '--'}
        </span>
        <span className={`sc-proc-num ${sort === 'vram' ? 'is-sort is-gpu' : ''}`}>
          {item.vramMb > 0 ? fmtMemMB(item.vramMb) : '--'}
        </span>
        <span className="sc-proc-meter" aria-hidden="true">
          <span
            className="sc-proc-meter-fill"
            style={{ width: `${Math.max(0, Math.min(100, barPct))}%`, background: accent }}
          />
        </span>
      </button>

      {expanded && (
        <>
          <div className="sc-proc-expand">
            <div className="sc-proc-meta">
              <span>{item.count > 1 ? `Root PID ${item.pid} · ${item.count} procs` : `PID ${item.pid}`}</span>
              {item.exeName && <span>{item.exeName}</span>}
              <span>{item.threads} thr</span>
              {item.gpuEngine && <span>GPU {item.gpuEngine}</span>}
              {item.protected && (
                <Badge tone="idle" led={false}>
                  Protected
                </Badge>
              )}
            </div>
            <div className="sc-proc-actions">
              <Btn
                size="sm"
                icon="external"
                disabled={!pcConnected || !item.hasWindow}
                pending={focusAct.pending}
                result={focusAct.result}
                onClick={() => void focusAct.run(() => onFocus(item), { flashOk: true })}
                title={item.hasWindow ? 'Focus window on PC' : 'No visible window'}
              >
                Focus
              </Btn>
              <ConfirmBtn
                size="sm"
                variant="ghost"
                disabled={!pcConnected || item.protected}
                pending={killAct.pending}
                result={killAct.result}
                confirmLabel={item.count > 1 ? `End ${item.count}?` : 'Confirm'}
                onConfirm={() => void killAct.run(() => onKill(item, false), { flashOk: true })}
                title={item.protected ? 'Protected system process' : 'Terminate process'}
              >
                {item.count > 1 ? `End All (${item.count})` : 'End Task'}
              </ConfirmBtn>
            </div>
          </div>

          {isGroup && (
            <div className="sc-proc-children" style={{ borderLeftColor: accent }}>
              {children.map((ch) => (
                <ChildProcessRow
                  key={ch.pid}
                  child={ch}
                  sort={sort}
                  expanded={expandedChildPid === ch.pid}
                  pcConnected={pcConnected}
                  onToggle={() => onToggleChild(ch.pid)}
                  onFocus={onFocus}
                  onKill={onKill}
                />
              ))}
              {hiddenCount > 0 && (
                <div className="sc-proc-more">+{hiddenCount} more processes</div>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
};

/** Process Viewer Detail Subview (CPU / RAM / GPU / VRAM) */
const ProcessDetailView: React.FC<{
  active: boolean;
  sort: ProcSort;
  onSortChange: (next: ProcSort) => void;
  state?: PerfState;
  pcConnected: boolean;
  invoke: (action: string, payload?: unknown) => Promise<unknown>;
  onBack: () => void;
}> = ({ active, sort, onSortChange, state, pcConnected, invoke, onBack }) => {
  const [groupMode, setGroupMode] = useState<GroupMode>('grp');
  const [snap, setSnap] = useState<ProcessSnapshot | null>(null);
  const [loading, setLoading] = useState(false);
  const [errMsg, setErrMsg] = useState<string | null>(null);
  const [expandedKey, setExpandedKey] = useState<string | null>(null);
  const [expandedChildPid, setExpandedChildPid] = useState<number | null>(null);
  const [refreshTick, setRefreshTick] = useState(0);

  const invokeRef = useRef(invoke);
  invokeRef.current = invoke;

  useEffect(() => {
    if (!active || !pcConnected) {
      setLoading(false);
      return;
    }

    let cancelled = false;
    let timer: number | undefined;

    const poll = async () => {
      setLoading(true);
      try {
        const res = (await invokeRef.current('processes', {
          sort,
          group: groupMode === 'grp',
          limit: 30,
        })) as ProcessSnapshot;
        if (cancelled) return;
        setSnap(res);
        setErrMsg(null);
      } catch (err) {
        if (cancelled) return;
        setErrMsg(err instanceof Error ? err.message : 'Failed to load processes');
      } finally {
        if (!cancelled) {
          setLoading(false);
          timer = window.setTimeout(poll, 1800);
        }
      }
    };

    void poll();
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [active, pcConnected, sort, groupMode, refreshTick]);

  // Collapse selection if switching between grouped and flat PID modes.
  useEffect(() => {
    setExpandedKey(null);
    setExpandedChildPid(null);
  }, [groupMode]);

  const items = snap?.items ?? [];
  const totalRamMB = (state?.ramTotalGb ?? 0) * 1024;
  const totalVramMB = (state?.vramTotalGb ?? 0) * 1024;
  const maxRamMB = Math.max(512, totalRamMB, ...items.map((i) => i.ramMb));
  const maxVramMB = Math.max(256, totalVramMB, ...items.map((i) => i.vramMb));

  const calcBarPct = (it: ProcessItem): number => {
    switch (sort) {
      case 'ram':
        return (it.ramMb / maxRamMB) * 100;
      case 'gpu':
        return it.gpuPct;
      case 'vram':
        return (it.vramMb / maxVramMB) * 100;
      default:
        return it.cpuPct;
    }
  };

  const handleKill = useCallback(async (it: ProcessItem, isChild: boolean) => {
    await invokeRef.current('kill_process', {
      pid: it.pid,
      pids: isChild ? undefined : it.pids,
      name: it.name,
      exeName: it.exeName || it.name,
    });
    if (isChild) {
      setExpandedChildPid(null);
    } else {
      setExpandedKey(null);
      setExpandedChildPid(null);
    }
    setRefreshTick((t) => t + 1);
  }, []);

  const handleFocus = useCallback(async (it: ProcessItem) => {
    await invokeRef.current('focus_process', {
      pid: it.pid,
      pids: it.pids,
      name: it.name,
      exeName: it.exeName || it.name,
    });
  }, []);

  return (
    <div className="sc-perf-detail" data-sort={sort}>
      <div className="sc-perf-dhead">
        <div className="sc-perf-dhead-left">
          <IconBtn icon="back" label="Back to overview" onClick={onBack} />
          <Kicker>PERF // PROC</Kicker>
        </div>
        <div className="sc-perf-dhead-right">
          <Seg options={SORT_OPTIONS} value={sort} onChange={onSortChange} label="Sort processes by" />
          <Seg options={GROUP_OPTIONS} value={groupMode} onChange={setGroupMode} label="Process grouping" />
        </div>
      </div>

      <div className="sc-proc-summary">
        <div className="sc-proc-sum-items">
          <span className={`sc-proc-sum-chip ${sort === 'cpu' ? 'is-active is-cpu' : ''}`}>
            CPU {fmtInt(state?.cpuAvgPct)}%
          </span>
          <span className={`sc-proc-sum-chip ${sort === 'ram' ? 'is-active is-ram' : ''}`}>
            RAM {fmt1(state?.ramUsedGb)}/{fmt1(state?.ramTotalGb)}GB
          </span>
          <span className={`sc-proc-sum-chip ${sort === 'gpu' ? 'is-active is-gpu' : ''}`}>
            GPU {state?.gpuAvailable ? `${fmtInt(state.gpuUsagePct)}%` : '--'}
          </span>
          <span className={`sc-proc-sum-chip ${sort === 'vram' ? 'is-active is-gpu' : ''}`}>
            VRAM {state?.gpuAvailable ? `${fmt1(state.vramUsedGb)}/${fmt1(state.vramTotalGb)}GB` : '--'}
          </span>
        </div>
        <span className="sc-proc-sum-cnt">{snap ? `${snap.totalProcs} procs` : '--'}</span>
        <PendingBar active={loading} />
      </div>

      <div className="sc-proc-cols">
        <span className="sc-proc-col-name">PROCESS</span>
        <button
          type="button"
          className={`sc-proc-col-btn ${sort === 'cpu' ? 'is-on is-cpu' : ''}`}
          onClick={() => onSortChange('cpu')}
        >
          CPU{sort === 'cpu' ? '▼' : ''}
        </button>
        <button
          type="button"
          className={`sc-proc-col-btn ${sort === 'ram' ? 'is-on is-ram' : ''}`}
          onClick={() => onSortChange('ram')}
        >
          RAM{sort === 'ram' ? '▼' : ''}
        </button>
        <button
          type="button"
          className={`sc-proc-col-btn ${sort === 'gpu' ? 'is-on is-gpu' : ''}`}
          onClick={() => onSortChange('gpu')}
        >
          GPU{sort === 'gpu' ? '▼' : ''}
        </button>
        <button
          type="button"
          className={`sc-proc-col-btn ${sort === 'vram' ? 'is-on is-gpu' : ''}`}
          onClick={() => onSortChange('vram')}
        >
          VRAM{sort === 'vram' ? '▼' : ''}
        </button>
      </div>

      {!pcConnected ? (
        <EmptyState title="PC offline" hint="Reconnect SideCenter on PC to inspect live processes." />
      ) : errMsg && items.length === 0 ? (
        <EmptyState title="Unable to load processes" hint={errMsg} />
      ) : items.length === 0 ? (
        <EmptyState title="Sampling processes…" hint="Collecting initial CPU and GPU baseline." />
      ) : (
        <div className="sc-proc-list">
          {items.map((it) => (
            <ProcessRow
              key={it.key}
              item={it}
              sort={sort}
              barPct={calcBarPct(it)}
              expanded={expandedKey === it.key}
              expandedChildPid={expandedKey === it.key ? expandedChildPid : null}
              pcConnected={pcConnected}
              onToggle={() => {
                setExpandedChildPid(null);
                setExpandedKey((cur) => (cur === it.key ? null : it.key));
              }}
              onToggleChild={(pid) => setExpandedChildPid((cur) => (cur === pid ? null : pid))}
              onFocus={handleFocus}
              onKill={handleKill}
            />
          ))}
        </div>
      )}
    </div>
  );
};

/** FPS Statistics Detail Subview */
const FPSDetailView: React.FC<{
  active: boolean;
  state?: PerfState;
  pcConnected: boolean;
  invoke: (action: string, payload?: unknown) => Promise<unknown>;
  onBack: () => void;
}> = ({ active, state, pcConnected, invoke, onBack }) => {
  const [snap, setSnap] = useState<FPSDetailSnapshot | null>(null);
  const [loading, setLoading] = useState(false);
  const resetAct = useAction();

  const invokeRef = useRef(invoke);
  invokeRef.current = invoke;

  useEffect(() => {
    if (!active || !pcConnected) {
      setLoading(false);
      return;
    }

    let cancelled = false;
    let timer: number | undefined;

    const poll = async () => {
      setLoading(true);
      try {
        const res = (await invokeRef.current('fps_stats')) as FPSDetailSnapshot;
        if (!cancelled) setSnap(res);
      } catch {
        // Keep last snapshot visible on transient failure.
      } finally {
        if (!cancelled) {
          setLoading(false);
          timer = window.setTimeout(poll, 1000);
        }
      }
    };

    void poll();
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [active, pcConnected]);

  const handleReset = async () => {
    const res = (await invokeRef.current('fps_reset')) as FPSDetailSnapshot;
    setSnap(res);
  };

  const history = snap?.history ?? [];
  const fpsAvgSeries = history.map((h) => h.fpsAvg);
  const fpsLowSeries = history.map((h) => h.fpsLow1);
  const ftAvgSeries = history.map((h) => h.ftAvgMs);
  const ftP99Series = history.map((h) => h.ftP99Ms);
  const dist = snap?.distribution ?? [];
  const maxDistPct = Math.max(10, ...dist.map((b) => b.pct));

  const gpuAvailable = snap?.gpuAvailable ?? state?.gpuAvailable ?? false;
  const gpuUsage = snap?.gpuUsagePct ?? state?.gpuUsagePct;
  const gpuTemp = snap?.gpuTempC ?? state?.gpuTempC;
  const gpuHot = snap?.gpuHotspotC ?? state?.gpuHotspotC;
  const gpuClock = snap?.gpuClockMhz ?? state?.gpuClockMhz;
  const gpuPower = snap?.gpuPowerW ?? state?.gpuPowerW;
  const vramUsed = snap?.vramUsedGb ?? state?.vramUsedGb;
  const vramTotal = snap?.vramTotalGb ?? state?.vramTotalGb;

  const badgeTone = snap?.active ? 'live' : 'idle';
  const badgeText = snap?.active
    ? snap.appName || 'Live'
    : snap?.hasData
      ? snap.appName
        ? `Idle · ${snap.appName}`
        : 'Last session'
      : 'Idle';

  return (
    <div className="sc-perf-detail">
      <div className="sc-perf-dhead">
        <div className="sc-perf-dhead-left">
          <IconBtn icon="back" label="Back to overview" onClick={onBack} />
          <Kicker>PERF // FPS</Kicker>
          <Badge tone={badgeTone}>{badgeText}</Badge>
        </div>
        <div className="sc-perf-dhead-right">
          {snap?.hasData && (
            <span className="sc-fps-session-meta">
              {fmtDurSec(snap.durationSec)} · {fmtFrames(snap.totalFrames)}f
            </span>
          )}
          <Btn
            size="sm"
            icon="reset"
            disabled={!pcConnected || !snap?.hasData}
            pending={resetAct.pending}
            result={resetAct.result}
            onClick={() => void resetAct.run(handleReset, { flashOk: true })}
            title="Reset FPS session statistics"
          >
            Reset
          </Btn>
        </div>
      </div>

      <div className="sc-fps-body">
        {!pcConnected && !snap ? (
          <EmptyState title="PC offline" hint="Start SideCenter on PC to stream frame timing statistics." />
        ) : !snap?.hasData ? (
          <EmptyState
            title={loading ? 'Loading FPS statistics…' : 'No FPS data recorded'}
            hint="Launch a 3D game on PC to track Avg, 1% / 0.1% Low, frame times, stutters, and distribution."
          />
        ) : (
          <>
            <div className="sc-fps-kpis">
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl is-fps">AVG FPS</span>
                <span className="sc-fps-kpi-val is-fps">{fmtInt(snap.avgFps)}</span>
                <span className="sc-fps-kpi-sub">
                  {snap.active ? `Now ${fmtInt(snap.currentFps)}` : 'Session avg'}
                </span>
              </div>
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl">1% LOW</span>
                <span className="sc-fps-kpi-val is-warn">{fmtInt(snap.low1Fps)}</span>
                <span className="sc-fps-kpi-sub">Min {fmtInt(snap.minFps)}</span>
              </div>
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl">0.1% LOW</span>
                <span className="sc-fps-kpi-val is-bad">{fmtInt(snap.low01Fps)}</span>
                <span className="sc-fps-kpi-sub">Max {fmtInt(snap.maxFps)}</span>
              </div>
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl">FRAME TIME</span>
                <span className="sc-fps-kpi-val">
                  {fmt1(snap.ftAvgMs)}
                  <small>ms</small>
                </span>
                <span className="sc-fps-kpi-sub">Max {fmt1(snap.ftMaxMs)}ms</span>
              </div>
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl">P99 / P95</span>
                <span className="sc-fps-kpi-val">
                  {fmt1(snap.ftP99Ms)}
                  <small>ms</small>
                </span>
                <span className="sc-fps-kpi-sub">P95 {fmt1(snap.ftP95Ms)}ms</span>
              </div>
              <div className="sc-fps-kpi">
                <span className="sc-fps-kpi-lbl">STUTTERS</span>
                <span className={`sc-fps-kpi-val ${snap.stutterCount > 0 ? 'is-warn' : ''}`}>
                  {snap.stutterCount}
                </span>
                <span className="sc-fps-kpi-sub">&lt;60fps {fmt1(snap.slow60Pct)}%</span>
              </div>
            </div>

            <div className="sc-fps-charts">
              <div className="sc-fps-panel">
                <div className="sc-fps-panel-head">
                  <span className="sc-perf-lbl is-fps">FPS · 60S</span>
                  <span className="sc-fps-legend">
                    <span className="is-fps">Avg</span>
                    <span className="is-bad">1% Low</span>
                  </span>
                </div>
                <Sparkline
                  series={[
                    { data: fpsAvgSeries, color: 'var(--data-fps)' },
                    { data: fpsLowSeries, color: 'var(--danger-text)', dashed: true },
                  ]}
                />
              </div>

              <div className="sc-fps-panel">
                <div className="sc-fps-panel-head">
                  <span className="sc-perf-lbl is-cpu">FRAME TIME · MS</span>
                  <span className="sc-fps-legend">
                    <span className="is-cpu">Avg</span>
                    <span className="is-bad">P99</span>
                    <span className="is-dim">16.7ms</span>
                  </span>
                </div>
                <Sparkline
                  refLine={{ value: 16.7, color: 'var(--ok)' }}
                  series={[
                    { data: ftAvgSeries, color: 'var(--data-cpu)' },
                    { data: ftP99Series, color: 'var(--danger-text)', dashed: true },
                  ]}
                />
              </div>
            </div>

            <div className="sc-fps-dist">
              <div className="sc-fps-panel-head">
                <span className="sc-perf-lbl is-fps">FPS DISTRIBUTION</span>
                <span className="sc-perf-sub">{fmtFrames(snap.totalFrames)} frames</span>
              </div>
              <div className="sc-fps-dist-bars">
                {dist.map((b, idx) => {
                  const hPct = b.pct > 0 ? Math.max(4, (b.pct / maxDistPct) * 100) : 0;
                  const toneClass = idx === 0 ? 'is-bad' : idx === 1 ? 'is-warn' : 'is-fps';
                  return (
                    <div key={b.label} className="sc-fps-dist-col">
                      <span className="sc-fps-dist-pct">
                        {b.pct >= 1 ? `${Math.round(b.pct)}%` : b.pct > 0 ? '<1%' : ''}
                      </span>
                      <div className="sc-fps-dist-track">
                        <div className={`sc-fps-dist-fill ${toneClass}`} style={{ height: `${hPct}%` }} />
                      </div>
                      <span className="sc-fps-dist-lbl">{b.label}</span>
                    </div>
                  );
                })}
              </div>
            </div>
          </>
        )}
      </div>

      {gpuAvailable && (
        <div className="sc-fps-gpu-bar">
          <span className="sc-perf-lbl is-gpu">GPU</span>
          <span className="sc-perf-val">{fmtInt(gpuUsage)}%</span>
          <span className="sc-perf-dim">
            {fmtInt(gpuTemp)}°C{gpuHot ? `/HS ${fmtInt(gpuHot)}°C` : ''}
          </span>
          {gpuClock ? <span className="sc-perf-dim">{fmtInt(gpuClock)}MHz</span> : null}
          {gpuPower ? <span className="sc-perf-dim">{fmtInt(gpuPower)}W</span> : null}
          <span className="sc-perf-dim">
            {fmt1(vramUsed)}/{fmt1(vramTotal)}GB
          </span>
        </div>
      )}
    </div>
  );
};

const PerfRibbon: React.FC<{ state?: PerfState }> = ({ state }) => {
  const hasFps = Boolean(state?.fpsActive);
  return (
    <div className="sc-perf-ribbon">
      <span className="sc-perf-group">
        <span className="sc-perf-lbl is-fps">FPS</span>
        <span className="sc-perf-val">{hasFps ? fmtInt(state?.fpsAvg) : '--'}</span>
        <span className="sc-perf-low">↓{hasFps ? fmtInt(state?.fpsLow1) : '--'}</span>
        <span className="sc-perf-hi">↑{hasFps ? fmtInt(state?.fpsMax) : '--'}</span>
      </span>

      <span className="sc-perf-sep">|</span>

      <span className="sc-perf-group">
        <span className="sc-perf-lbl is-cpu">CPU</span>
        <span className="sc-perf-val">
          {fmtInt(state?.cpuAvgPct)}%/↑{fmtInt(state?.cpuMaxCore)}%
        </span>
        {state?.cpuTempC ? <span className="sc-perf-val">{fmtInt(state.cpuTempC)}°C</span> : null}
        {state?.cpuAvgGhz ? (
          <span className="sc-perf-dim">
            {fmt2(state.cpuAvgGhz)}/↑{fmt2(state.cpuMaxGhz)}GHz
          </span>
        ) : null}
      </span>

      <span className="sc-perf-sep">|</span>

      <span className="sc-perf-group">
        <span className="sc-perf-lbl is-gpu">GPU</span>
        <span className="sc-perf-val">{state?.gpuAvailable ? `${fmtInt(state.gpuUsagePct)}%` : '--'}</span>
        <span className="sc-perf-val">{state?.gpuAvailable ? `${fmtInt(state.gpuTempC)}°C` : '--'}</span>
        <span className="sc-perf-dim">
          {state?.gpuAvailable ? `${fmt1(state.vramUsedGb)}/${fmt1(state.vramTotalGb)}GB` : '--'}
        </span>
      </span>

      <span className="sc-perf-sep">|</span>

      <span className="sc-perf-group">
        <span className="sc-perf-lbl is-ram">RAM</span>
        <span className="sc-perf-val">
          {fmt1(state?.ramUsedGb)}/{fmt1(state?.ramTotalGb)}GB
        </span>
      </span>
    </div>
  );
};

/** Center Stage: 2x2 Telemetry Grid + Geometric Slide-In Detail Views */
const PerfCenterView: React.FC<WidgetProps<PerfState>> = ({ state, pcConnected, invoke }) => {
  const [fpsHist, setFpsHist] = useState<number[]>([]);
  const [fpsLowHist, setFpsLowHist] = useState<number[]>([]);
  const [cpuHist, setCpuHist] = useState<number[]>([]);
  const [cpuMaxHist, setCpuMaxHist] = useState<number[]>([]);
  const [gpuHist, setGpuHist] = useState<number[]>([]);
  const [ramHist, setRamHist] = useState<number[]>([]);
  const lastTs = useRef<number>(0);

  const [detailOpen, setDetailOpen] = useState(false);
  const [detailMode, setDetailMode] = useState<DetailMode>('proc');
  const [procSort, setProcSort] = useState<ProcSort>('cpu');

  useEffect(() => {
    if (!state?.updatedAt || state.updatedAt === lastTs.current) return;
    lastTs.current = state.updatedAt;
    const ramPct =
      state.ramTotalGb && state.ramTotalGb > 0
        ? Math.min(100, ((state.ramUsedGb ?? 0) / state.ramTotalGb) * 100)
        : 0;
    setFpsHist((prev) => [...prev.slice(-29), state.fpsActive ? (state.fpsAvg ?? 0) : 0]);
    setFpsLowHist((prev) => [...prev.slice(-29), state.fpsActive ? (state.fpsLow1 ?? 0) : 0]);
    setCpuHist((prev) => [...prev.slice(-29), state.cpuAvgPct ?? 0]);
    setCpuMaxHist((prev) => [...prev.slice(-29), state.cpuMaxCore ?? 0]);
    setGpuHist((prev) => [...prev.slice(-29), state.gpuUsagePct ?? 0]);
    setRamHist((prev) => [...prev.slice(-29), ramPct]);
  }, [state]);

  useEffect(() => {
    if (!detailOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setDetailOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [detailOpen]);

  const openProc = (sort: ProcSort) => {
    setProcSort(sort);
    setDetailMode('proc');
    setDetailOpen(true);
  };

  const openFPS = () => {
    setDetailMode('fps');
    setDetailOpen(true);
  };

  if (!pcConnected && !state) {
    return (
      <EmptyState
        kicker="PERF"
        title="PC offline"
        hint="Start SideCenter on PC to stream telemetry."
      />
    );
  }

  const vramPct =
    state?.vramTotalGb && state.vramTotalGb > 0
      ? Math.min(100, ((state.vramUsedGb ?? 0) / state.vramTotalGb) * 100)
      : 0;
  const ramPct =
    state?.ramTotalGb && state.ramTotalGb > 0
      ? Math.min(100, ((state.ramUsedGb ?? 0) / state.ramTotalGb) * 100)
      : 0;

  return (
    <div className="sc-perf-center">
      <div className={`sc-perf-track ${detailOpen ? 'is-detail' : ''}`}>
        {/* Pane 0: 2x2 Telemetry Overview */}
        <div className="sc-perf-pane" aria-hidden={detailOpen || undefined}>
          <ViewHeader
            kicker="PERF"
            right={state?.gpuName ? <span className="sc-perf-gpu-name">{state.gpuName}</span> : undefined}
          />

          <div className="sc-perf-grid">
            {/* FPS */}
            <button
              type="button"
              className="sc-perf-cell"
              onClick={openFPS}
              title="Open FPS statistics"
            >
              <div className="sc-perf-cell-head">
                <span className="sc-perf-lbl is-fps">FPS</span>
                <span className="sc-perf-head-right">
                  <span className="sc-perf-sub">
                    {state?.fpsActive ? (
                      <>
                        <span className="sc-perf-low">↓{fmtInt(state.fpsLow1)}</span>
                        {'  '}
                        <span className="sc-perf-hi">↑{fmtInt(state.fpsMax)}</span>
                      </>
                    ) : (
                      'Idle'
                    )}
                  </span>
                  <Icon name="chevron" size={14} className="sc-perf-chev" />
                </span>
              </div>
              <div className="sc-perf-main">
                <span className="sc-perf-big">{state?.fpsActive ? fmtInt(state.fpsAvg) : '--'}</span>
              </div>
              <Sparkline
                series={[
                  { data: fpsHist, color: 'var(--data-fps)' },
                  { data: fpsLowHist, color: 'var(--danger-text)', dashed: true },
                ]}
              />
            </button>

            {/* CPU */}
            <button
              type="button"
              className="sc-perf-cell"
              onClick={() => openProc('cpu')}
              title="Open processes sorted by CPU"
            >
              <div className="sc-perf-cell-head">
                <span className="sc-perf-lbl is-cpu">CPU</span>
                <span className="sc-perf-head-right">
                  <span className="sc-perf-sub">
                    {state?.cpuTempC ? `${fmtInt(state.cpuTempC)}°C · ` : ''}
                    {state?.cpuAvgGhz ? `${fmt2(state.cpuAvgGhz)}/↑${fmt2(state.cpuMaxGhz)}GHz` : ''}
                  </span>
                  <Icon name="chevron" size={14} className="sc-perf-chev" />
                </span>
              </div>
              <div className="sc-perf-main">
                <span className="sc-perf-big">
                  {fmtInt(state?.cpuAvgPct)}
                  <small>%</small>
                </span>
                <span className="sc-perf-sub-hi">↑{fmtInt(state?.cpuMaxCore)}%</span>
              </div>
              <Sparkline
                max={100}
                series={[
                  { data: cpuMaxHist, color: 'var(--warn)', dashed: true },
                  { data: cpuHist, color: 'var(--data-cpu)' },
                ]}
              />
            </button>

            {/* GPU */}
            <button
              type="button"
              className="sc-perf-cell"
              onClick={() => openProc('gpu')}
              title="Open processes sorted by GPU"
            >
              <div className="sc-perf-cell-head">
                <span className="sc-perf-lbl is-gpu">GPU</span>
                <span className="sc-perf-head-right">
                  <span className="sc-perf-sub" title={state?.gpuName}>
                    {state?.gpuAvailable ? `${fmtInt(state.gpuTempC)}°C` : '--'}
                    {state?.gpuHotspotC ? ` · HS ${fmtInt(state.gpuHotspotC)}°C` : ''}
                  </span>
                  <Icon name="chevron" size={14} className="sc-perf-chev" />
                </span>
              </div>
              <div className="sc-perf-main">
                <span className="sc-perf-big">
                  {state?.gpuAvailable ? fmtInt(state.gpuUsagePct) : '--'}
                  <small>%</small>
                </span>
                <span className="sc-perf-sub-hi">
                  {fmt1(state?.vramUsedGb)}/{fmt1(state?.vramTotalGb)}GB
                </span>
              </div>
              <div className="sc-perf-bar-wrap">
                <Bar value={vramPct} color="var(--data-gpu)" />
                <Sparkline max={100} series={[{ data: gpuHist, color: 'var(--data-gpu)' }]} />
              </div>
            </button>

            {/* RAM */}
            <button
              type="button"
              className="sc-perf-cell"
              onClick={() => openProc('ram')}
              title="Open processes sorted by RAM"
            >
              <div className="sc-perf-cell-head">
                <span className="sc-perf-lbl is-ram">RAM</span>
                <span className="sc-perf-head-right">
                  <span className="sc-perf-sub">{Math.round(ramPct)}%</span>
                  <Icon name="chevron" size={14} className="sc-perf-chev" />
                </span>
              </div>
              <div className="sc-perf-main">
                <span className="sc-perf-big">
                  {fmt1(state?.ramUsedGb)}
                  <small>/{fmt1(state?.ramTotalGb)}GB</small>
                </span>
              </div>
              <div className="sc-perf-bar-wrap">
                <Bar value={ramPct} color="var(--data-ram)" />
                <Sparkline max={100} series={[{ data: ramHist, color: 'var(--data-ram)' }]} />
              </div>
            </button>
          </div>
        </div>

        {/* Pane 1: Detail Subview (Process Viewer or FPS Stats) */}
        <div className="sc-perf-pane" aria-hidden={!detailOpen || undefined}>
          {detailMode === 'proc' ? (
            <ProcessDetailView
              active={detailOpen && detailMode === 'proc'}
              sort={procSort}
              onSortChange={setProcSort}
              state={state}
              pcConnected={pcConnected}
              invoke={invoke}
              onBack={() => setDetailOpen(false)}
            />
          ) : (
            <FPSDetailView
              active={detailOpen && detailMode === 'fps'}
              state={state}
              pcConnected={pcConnected}
              invoke={invoke}
              onBack={() => setDetailOpen(false)}
            />
          )}
        </div>
      </div>
    </div>
  );
};

/** Right Rail: Compact 4-line telemetry tile */
const PerfRightTile: React.FC<WidgetProps<PerfState>> = ({ state, navigate }) => (
  <button
    type="button"
    className="sc-right-perf"
    onClick={() => navigate('perf-monitor:center')}
    title="Open Performance Monitor"
  >
    <div className="sc-rp-row">
      <span className="sc-perf-lbl is-fps">FPS</span>
      <span className="sc-rp-val">
        {state?.fpsActive ? (
          <>
            {fmtInt(state.fpsAvg)}{' '}
            <span className="sc-perf-low">↓{fmtInt(state.fpsLow1)}</span>{' '}
            <span className="sc-perf-dim">↑{fmtInt(state.fpsMax)}</span>
          </>
        ) : (
          '--'
        )}
      </span>
    </div>
    <div className="sc-rp-row">
      <span className="sc-perf-lbl is-cpu">CPU</span>
      <span className="sc-rp-val">
        {fmtInt(state?.cpuAvgPct)}%/↑{fmtInt(state?.cpuMaxCore)}%
      </span>
    </div>
    <div className="sc-rp-row">
      <span className="sc-perf-lbl is-gpu">GPU</span>
      <span className="sc-rp-val">
        {state?.gpuAvailable ? `${fmtInt(state.gpuUsagePct)}% ${fmtInt(state.gpuTempC)}°` : '--'}
      </span>
    </div>
    <div className="sc-rp-row">
      <span className="sc-perf-lbl is-ram">RAM</span>
      <span className="sc-rp-val">{fmt1(state?.ramUsedGb)}GB</span>
    </div>
  </button>
);

/** Optional Bottom Bar: Single-line performance ribbon */
const PerfBottomBar: React.FC<WidgetProps<PerfState>> = ({ state, navigate }) => (
  <button
    type="button"
    className="sc-bottom-perf"
    onClick={() => navigate('perf-monitor:center')}
    title="Open Performance Monitor"
  >
    <PerfRibbon state={state} />
  </button>
);

const perfMonitorPlugin: WebPlugin<PerfState> = {
  id: 'perf-monitor',
  name: 'Performance Monitor',
  slots: [
    {
      slotId: 'perf-monitor:center',
      zone: 'center',
      label: 'PERF',
      shortCode: 'SYS',
      icon: 'perf',
      defaultEnabled: true,
      Component: PerfCenterView,
    },
    {
      slotId: 'perf-monitor:right',
      zone: 'right',
      label: 'PERF',
      shortCode: 'FPS',
      defaultEnabled: true,
      Component: PerfRightTile,
    },
    {
      slotId: 'perf-monitor:bottom',
      zone: 'bottom',
      label: 'PERF BAR',
      shortCode: 'FPS',
      defaultEnabled: false,
      Component: PerfBottomBar,
    },
  ],
};

export default perfMonitorPlugin;
