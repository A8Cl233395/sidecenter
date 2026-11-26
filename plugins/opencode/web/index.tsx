import React, { useEffect, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface OpenCodeOp {
  id: string;
  name: string;
  summary?: string;
  status: 'running' | 'ok' | 'error' | string;
}

interface OpenCodeTask {
  sessionId: string;
  title: string;
  directory: string;
  projectName: string;
  status: 'running' | 'waiting' | 'done' | 'error' | 'interrupted' | string;
  detail?: string;
  lastText?: string;
  recentOps?: OpenCodeOp[];
  startedAt?: number;
  updatedAt: number;
}

interface OpenCodeState {
  connected?: boolean;
  runningCount?: number;
  waitingCount?: number;
  tasks?: OpenCodeTask[];
  updatedAt?: number;
}

function formatElapsed(startedAt: number | undefined, nowMs: number): string {
  if (!startedAt || startedAt <= 0) return '--';
  const sec = Math.max(0, Math.floor((nowMs - startedAt) / 1000));
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  return m > 0 ? `${m}m${s.toString().padStart(2, '0')}s` : `${s}s`;
}

function formatClock(ts: number | undefined): string {
  if (!ts) return '';
  return new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

function statusLabel(status: string): string {
  switch (status) {
    case 'running':
      return 'RUNNING';
    case 'waiting':
      return 'WAITING';
    case 'done':
      return 'DONE';
    case 'error':
      return 'ERROR';
    case 'interrupted':
      return 'STOPPED';
    default:
      return status.toUpperCase();
  }
}

/** Center Stage: Active & Recent OpenCode Sessions */
const OpenCodeCenterView: React.FC<WidgetProps<OpenCodeState>> = ({ state, pcConnected, invoke }) => {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [openingId, setOpeningId] = useState<string>('');
  // Expanded by default; only explicitly collapsed sessionIds are stored here.
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});

  const tasks = state?.tasks ?? [];
  const running = state?.runningCount ?? 0;
  const waiting = state?.waitingCount ?? 0;
  const connected = Boolean(pcConnected && state?.connected);

  useEffect(() => {
    if (running === 0 && waiting === 0) return;
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [running, waiting]);

  // Prune collapsed map for sessions no longer in tasks so it never grows unbounded.
  useEffect(() => {
    const active = new Set(tasks.map((t) => t.sessionId));
    setCollapsed((prev) => {
      let changed = false;
      const next: Record<string, boolean> = {};
      for (const k of Object.keys(prev)) {
        if (active.has(k)) next[k] = prev[k];
        else changed = true;
      }
      return changed ? next : prev;
    });
  }, [tasks]);

  const toggleCollapse = (sessionId: string) => {
    setCollapsed((prev) => ({ ...prev, [sessionId]: !prev[sessionId] }));
  };

  const openSession = async (task: OpenCodeTask) => {
    if (!pcConnected || openingId) return;
    setOpeningId(task.sessionId);
    try {
      await invoke('open', { sessionId: task.sessionId, directory: task.directory });
    } catch {
      // ignore transient action errors
    } finally {
      window.setTimeout(() => setOpeningId(''), 400);
    }
  };

  return (
    <div className="sc-oc-center">
      <div className="sc-oc-head">
        <div className="sc-oc-head-left">
          <span className="sc-tag">OPENCODE // TASKS</span>
          <span className={`sc-state-flag ${connected ? 'is-ok' : ''}`}>
            {!pcConnected ? 'PC OFF' : connected ? 'SVC OK' : 'SVC OFF'}
          </span>
        </div>
        <div className="sc-oc-head-counts">
          {waiting > 0 && <span className="sc-oc-pill is-waiting">{waiting} WAIT</span>}
          {running > 0 && <span className="sc-oc-pill is-running">{running} RUN</span>}
          {running === 0 && waiting === 0 && <span className="sc-oc-pill">IDLE</span>}
        </div>
      </div>

      {tasks.length === 0 ? (
        <div className="sc-center-empty">
          <div className="sc-center-empty-title">
            {connected ? 'NO ACTIVE OPENCODE TASKS' : 'WAITING FOR OPENCODE SERVICE'}
          </div>
          <div className="sc-center-empty-sub">
            {connected
              ? 'RUN A TASK IN OPENCODE TUI OR DESKTOP TO TRACK IT HERE'
              : 'START OPENCODE ON PC TO CONNECT AUTOMATICALLY'}
          </div>
        </div>
      ) : (
        <div className="sc-oc-list">
          {tasks.map((task) => {
            const isActive = task.status === 'running' || task.status === 'waiting';
            const isOpening = openingId === task.sessionId;
            const isExpanded = !collapsed[task.sessionId];
            const ops = (task.recentOps ?? []).slice(0, 3);
            return (
              <div
                key={task.sessionId}
                className={`sc-oc-card is-${task.status} ${isOpening ? 'is-opening' : ''}`}
                role="button"
                tabIndex={0}
                onClick={() => openSession(task)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    openSession(task);
                  }
                }}
              >
                <div className="sc-oc-card-top">
                  <span className="sc-oc-proj">{task.projectName || 'OPENCODE'}</span>
                  <div className="sc-oc-card-meta">
                    <span className={`sc-oc-status is-${task.status}`}>
                      {statusLabel(task.status)}
                    </span>
                    <span className="sc-oc-time">
                      {isActive ? formatElapsed(task.startedAt, nowMs) : formatClock(task.updatedAt)}
                    </span>
                    <button
                      type="button"
                      className="sc-oc-fold-btn"
                      aria-label={isExpanded ? 'Collapse task' : 'Expand task'}
                      onClick={(e) => {
                        e.stopPropagation();
                        toggleCollapse(task.sessionId);
                      }}
                    >
                      {isExpanded ? '−' : '+'}
                    </button>
                  </div>
                </div>
                <div className="sc-oc-title">{task.title || task.sessionId}</div>

                {isExpanded && (
                  <div className="sc-oc-body">
                    {/* Pinned AI output text stays at the very top until the next text arrives */}
                    {task.lastText && (
                      <div className="sc-oc-ai-text">{task.lastText}</div>
                    )}

                    {/* Up to 3 most recent operations while task is running/waiting */}
                    {isActive && ops.length > 0 && (
                      <div className="sc-oc-ops">
                        {ops.map((op) => (
                          <div key={op.id} className="sc-oc-op-row">
                            <span className={`sc-oc-op-dot is-${op.status}`} />
                            <span className="sc-oc-op-name">{op.name}</span>
                            {op.summary && <span className="sc-oc-op-sum">{op.summary}</span>}
                          </div>
                        ))}
                      </div>
                    )}

                    {task.detail && <div className="sc-oc-detail">{task.detail}</div>}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};

/** Right Rail: Compact 64px OpenCode Status Tile */
const OpenCodeRightTile: React.FC<WidgetProps<OpenCodeState>> = ({ state, pcConnected, navigate }) => {
  const running = state?.runningCount ?? 0;
  const waiting = state?.waitingCount ?? 0;
  const connected = Boolean(pcConnected && state?.connected);
  const topTask = state?.tasks?.[0];

  const tone = !connected
    ? 'is-off'
    : waiting > 0
      ? 'is-waiting'
      : running > 0
        ? 'is-running'
        : 'is-idle';

  const mainText = !connected
    ? 'OFFLINE'
    : waiting > 0
      ? `${waiting} WAIT`
      : running > 0
        ? `${running} RUN`
        : 'IDLE';

  const subText = topTask
    ? `${topTask.projectName}: ${topTask.title}`
    : connected
      ? 'NO TASKS'
      : 'SVC OFFLINE';

  return (
    <button
      type="button"
      className={`sc-right-oc ${tone}`}
      onClick={() => navigate('opencode:center')}
      title="Open OpenCode tasks"
    >
      <div className="sc-right-oc-head">
        <span className="sc-right-oc-tag">OPENCODE</span>
        <span className={`sc-right-oc-sq ${tone}`} />
      </div>
      <div className="sc-right-oc-val">{mainText}</div>
      <div className="sc-right-oc-sub">{subText}</div>
    </button>
  );
};

const opencodePlugin: WebPlugin<OpenCodeState> = {
  id: 'opencode',
  name: 'OpenCode Tasks',
  slots: [
    {
      slotId: 'opencode:center',
      zone: 'center',
      label: 'OPENCODE',
      shortCode: 'OC',
      defaultEnabled: true,
      Component: OpenCodeCenterView,
    },
    {
      slotId: 'opencode:right',
      zone: 'right',
      label: 'OPENCODE',
      shortCode: 'OC',
      defaultEnabled: true,
      Component: OpenCodeRightTile,
    },
  ],
};

export default opencodePlugin;
