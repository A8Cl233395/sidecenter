import React, { useEffect, useRef, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import { Bar, EmptyState, ViewHeader } from '../../../web/src/ui';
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
  vramUsedGb?: number;
  vramTotalGb?: number;

  ramUsedGb?: number;
  ramTotalGb?: number;
  updatedAt?: number;
}

function fmt1(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? v.toFixed(1) : '--';
}

function fmt2(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? v.toFixed(2) : '--';
}

function fmtInt(v?: number): string {
  return typeof v === 'number' && !Number.isNaN(v) ? Math.round(v).toString() : '--';
}

interface SparkSeries {
  data: number[];
  color: string;
  dashed?: boolean;
}

const Sparkline: React.FC<{ series: SparkSeries[]; max?: number }> = ({ series, max }) => {
  const maxLen = Math.max(0, ...series.map((s) => s.data.length));
  if (maxLen < 2) {
    return <div className="sc-spark-empty" />;
  }
  const allVals = series.flatMap((s) => s.data);
  const hi = max ?? Math.max(10, ...allVals);
  const w = 200;
  const h = 100;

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
      {series.map((s, si) => {
        if (s.data.length < 2) return null;
        const pts = s.data
          .map((v, i) => {
            const x = (i / (s.data.length - 1)) * w;
            const y = h - 2 - Math.min(1, Math.max(0, v / hi)) * (h - 4);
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

/** Center Stage: 2x2 Telemetry Grid */
const PerfCenterView: React.FC<WidgetProps<PerfState>> = ({ state, pcConnected }) => {
  const [fpsHist, setFpsHist] = useState<number[]>([]);
  const [fpsLowHist, setFpsLowHist] = useState<number[]>([]);
  const [cpuHist, setCpuHist] = useState<number[]>([]);
  const [cpuMaxHist, setCpuMaxHist] = useState<number[]>([]);
  const [gpuHist, setGpuHist] = useState<number[]>([]);
  const lastTs = useRef<number>(0);

  useEffect(() => {
    if (!state?.updatedAt || state.updatedAt === lastTs.current) return;
    lastTs.current = state.updatedAt;
    setFpsHist((prev) => [...prev.slice(-29), state.fpsActive ? (state.fpsAvg ?? 0) : 0]);
    setFpsLowHist((prev) => [...prev.slice(-29), state.fpsActive ? (state.fpsLow1 ?? 0) : 0]);
    setCpuHist((prev) => [...prev.slice(-29), state.cpuAvgPct ?? 0]);
    setCpuMaxHist((prev) => [...prev.slice(-29), state.cpuMaxCore ?? 0]);
    setGpuHist((prev) => [...prev.slice(-29), state.gpuUsagePct ?? 0]);
  }, [state]);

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
      <ViewHeader
        kicker="PERF"
        right={state?.gpuName ? <span className="sc-perf-gpu-name">{state.gpuName}</span> : undefined}
      />

      <div className="sc-perf-grid">
        {/* FPS */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-perf-lbl is-fps">FPS</span>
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
        </div>

        {/* CPU */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-perf-lbl is-cpu">CPU</span>
            <span className="sc-perf-sub">
              {state?.cpuTempC ? `${fmtInt(state.cpuTempC)}°C · ` : ''}
              {state?.cpuAvgGhz ? `${fmt2(state.cpuAvgGhz)}/↑${fmt2(state.cpuMaxGhz)}GHz` : ''}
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
        </div>

        {/* GPU */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-perf-lbl is-gpu">GPU</span>
            <span className="sc-perf-sub" title={state?.gpuName}>
              {state?.gpuAvailable ? `${fmtInt(state.gpuTempC)}°C` : '--'}
              {state?.gpuHotspotC ? ` · HS ${fmtInt(state.gpuHotspotC)}°C` : ''}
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
        </div>

        {/* RAM */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-perf-lbl is-ram">RAM</span>
            <span className="sc-perf-sub">{Math.round(ramPct)}%</span>
          </div>
          <div className="sc-perf-main">
            <span className="sc-perf-big">
              {fmt1(state?.ramUsedGb)}
              <small>/{fmt1(state?.ramTotalGb)}GB</small>
            </span>
          </div>
          <Bar value={ramPct} color="var(--data-ram)" />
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
