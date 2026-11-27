import React, { useEffect, useRef, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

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
      {/* Subtle 50% and 100% reference lines */}
      <line x1="0" y1="2" x2={w} y2="2" stroke="#2b2b2b" strokeWidth="1" vectorEffect="non-scaling-stroke" />
      <line x1="0" y1="50" x2={w} y2="50" stroke="#242424" strokeWidth="1" strokeDasharray="3 3" vectorEffect="non-scaling-stroke" />
      <line x1="0" y1="98" x2={w} y2="98" stroke="#2b2b2b" strokeWidth="1" vectorEffect="non-scaling-stroke" />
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

/** Exact Steam-style single-line telemetry ribbon */
const SteamRibbon: React.FC<{ state?: PerfState }> = ({ state }) => {
  const hasFps = Boolean(state?.fpsActive);
  return (
    <div className="sc-steam-ribbon">
      <span className="sc-st-group">
        <span className="sc-st-lbl is-fps">FPS</span>
        <span className="sc-st-val">{hasFps ? fmtInt(state?.fpsAvg) : '--'}</span>
        <span className="sc-st-low">↓{hasFps ? fmtInt(state?.fpsLow1) : '--'}</span>
        <span className="sc-st-hi">↑{hasFps ? fmtInt(state?.fpsMax) : '--'}</span>
      </span>

      <span className="sc-st-sep">|</span>

      <span className="sc-st-group">
        <span className="sc-st-lbl is-cpu">CPU</span>
        <span className="sc-st-val">
          {fmtInt(state?.cpuAvgPct)}%/↑{fmtInt(state?.cpuMaxCore)}%
        </span>
        {state?.cpuTempC ? <span className="sc-st-val">{fmtInt(state.cpuTempC)}°C</span> : null}
        {state?.cpuAvgGhz ? (
          <span className="sc-st-dim">
            {fmt2(state.cpuAvgGhz)}/↑{fmt2(state.cpuMaxGhz)} GHz
          </span>
        ) : null}
      </span>

      <span className="sc-st-sep">|</span>

      <span className="sc-st-group">
        <span className="sc-st-lbl is-gpu">GPU</span>
        <span className="sc-st-val">{state?.gpuAvailable ? `${fmtInt(state.gpuUsagePct)}%` : '--'}</span>
        <span className="sc-st-val">{state?.gpuAvailable ? `${fmtInt(state.gpuTempC)}°C` : '--'}</span>
        <span className="sc-st-dim">
          {state?.gpuAvailable ? `${fmt1(state.vramUsedGb)}/${fmt1(state.vramTotalGb)} GB` : '--'}
        </span>
      </span>

      <span className="sc-st-sep">|</span>

      <span className="sc-st-group">
        <span className="sc-st-lbl is-ram">RAM</span>
        <span className="sc-st-val">
          {fmt1(state?.ramUsedGb)}/{fmt1(state?.ramTotalGb)} GB
        </span>
      </span>
    </div>
  );
};

/** Center Stage: Steam Ribbon + 2x2 Detailed Telemetry Grid */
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
      <div className="sc-center-empty">
        <div className="sc-tag">PERF // ADL</div>
        <div className="sc-center-empty-title">WAITING FOR PC TELEMETRY</div>
      </div>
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
      <div className="sc-perf-head">
        <span className="sc-tag">SYS // PERF</span>
        {state?.gpuName && <span className="sc-perf-sub">{state.gpuName}</span>}
      </div>
      <div className="sc-perf-grid">
        {/* FPS */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-st-lbl is-fps">FPS</span>
            <span className="sc-perf-sub">
              {state?.fpsActive ? (
                <>
                  <span className="sc-st-low">↓{fmtInt(state.fpsLow1)}</span>
                  {'  '}
                  <span className="sc-st-hi">↑{fmtInt(state.fpsMax)}</span>
                </>
              ) : (
                'IDLE'
              )}
            </span>
          </div>
          <div className="sc-perf-main-row">
            <span className="sc-perf-big">{state?.fpsActive ? fmtInt(state.fpsAvg) : '--'}</span>
          </div>
          <Sparkline
            series={[
              { data: fpsHist, color: '#cccccc' },
              { data: fpsLowHist, color: '#f14c4c', dashed: true },
            ]}
          />
        </div>

        {/* CPU */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-st-lbl is-cpu">CPU</span>
            <span className="sc-perf-sub">
              {state?.cpuTempC ? `${fmtInt(state.cpuTempC)}°C · ` : ''}
              {state?.cpuAvgGhz ? `${fmt2(state.cpuAvgGhz)}/↑${fmt2(state.cpuMaxGhz)} GHz` : ''}
            </span>
          </div>
          <div className="sc-perf-main-row">
            <span className="sc-perf-big">
              {fmtInt(state?.cpuAvgPct)}
              <small>%</small>
            </span>
            <span className="sc-perf-sub-hi">↑{fmtInt(state?.cpuMaxCore)}%</span>
          </div>
          <Sparkline
            max={100}
            series={[
              { data: cpuMaxHist, color: '#cca700', dashed: true },
              { data: cpuHist, color: '#e5c07b' },
            ]}
          />
        </div>

        {/* GPU */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-st-lbl is-gpu">GPU</span>
            <span className="sc-perf-sub" title={state?.gpuName}>
              {state?.gpuAvailable ? `${fmtInt(state.gpuTempC)}°C` : '--'}
              {state?.gpuHotspotC ? ` · HS ${fmtInt(state.gpuHotspotC)}°` : ''}
            </span>
          </div>
          <div className="sc-perf-main-row">
            <span className="sc-perf-big">
              {state?.gpuAvailable ? fmtInt(state.gpuUsagePct) : '--'}
              <small>%</small>
            </span>
            <span className="sc-perf-sub-hi">
              {fmt1(state?.vramUsedGb)}/{fmt1(state?.vramTotalGb)}G
            </span>
          </div>
          <div className="sc-perf-bar-wrap">
            <div className="sc-sharp-track">
              <div className="sc-sharp-fill is-gpu-fill" style={{ width: `${vramPct}%` }} />
            </div>
            <Sparkline max={100} series={[{ data: gpuHist, color: '#3fb950' }]} />
          </div>
        </div>

        {/* RAM */}
        <div className="sc-perf-cell">
          <div className="sc-perf-cell-head">
            <span className="sc-st-lbl is-ram">RAM</span>
            <span className="sc-perf-sub">{Math.round(ramPct)}%</span>
          </div>
          <div className="sc-perf-main-row">
            <span className="sc-perf-big">
              {fmt1(state?.ramUsedGb)}
              <small>/{fmt1(state?.ramTotalGb)} GB</small>
            </span>
          </div>
          <div className="sc-sharp-track">
            <div className="sc-sharp-fill is-ram-fill" style={{ width: `${ramPct}%` }} />
          </div>
        </div>
      </div>
    </div>
  );
};

/** Right Rail: Compact 4-line telemetry tile */
const PerfRightTile: React.FC<WidgetProps<PerfState>> = ({ state, navigate }) => {
  return (
    <button
      type="button"
      className="sc-right-perf"
      onClick={() => navigate('perf-monitor:center')}
      title="Open Performance Monitor"
    >
      <div className="sc-rp-row">
        <span className="sc-st-lbl is-fps">FPS</span>
        <span className="sc-rp-val">
          {state?.fpsActive ? (
            <>
              {fmtInt(state.fpsAvg)}{' '}
              <span className="sc-st-low">↓{fmtInt(state.fpsLow1)}</span>{' '}
              <span className="sc-st-dim">↑{fmtInt(state.fpsMax)}</span>
            </>
          ) : (
            '--'
          )}
        </span>
      </div>
      <div className="sc-rp-row">
        <span className="sc-st-lbl is-cpu">CPU</span>
        <span className="sc-rp-val">
          {fmtInt(state?.cpuAvgPct)}%/↑{fmtInt(state?.cpuMaxCore)}%
        </span>
      </div>
      <div className="sc-rp-row">
        <span className="sc-st-lbl is-gpu">GPU</span>
        <span className="sc-rp-val">
          {state?.gpuAvailable ? `${fmtInt(state.gpuUsagePct)}% ${fmtInt(state.gpuTempC)}°` : '--'}
        </span>
      </div>
      <div className="sc-rp-row">
        <span className="sc-st-lbl is-ram">RAM</span>
        <span className="sc-rp-val">{fmt1(state?.ramUsedGb)}G</span>
      </div>
    </button>
  );
};

/** Optional Bottom Bar: Pure Steam Performance Ribbon */
const PerfBottomBar: React.FC<WidgetProps<PerfState>> = ({ state, navigate }) => {
  return (
    <button
      type="button"
      className="sc-bottom-perf"
      onClick={() => navigate('perf-monitor:center')}
      title="Open Performance Monitor"
    >
      <SteamRibbon state={state} />
    </button>
  );
};

const perfMonitorPlugin: WebPlugin<PerfState> = {
  id: 'perf-monitor',
  name: 'Performance Monitor (ADL)',
  slots: [
    {
      slotId: 'perf-monitor:center',
      zone: 'center',
      label: 'PERF',
      shortCode: 'SYS',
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
      label: 'STEAM PERF BAR',
      shortCode: 'FPS',
      defaultEnabled: false,
      Component: PerfBottomBar,
    },
  ],
};

export default perfMonitorPlugin;
