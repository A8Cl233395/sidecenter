import React, { useEffect, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import {
  Badge,
  Count,
  EmptyState,
  Icon,
  IconBtn,
  Led,
  PendingBar,
  Tile,
  useAction,
  ViewHeader,
  type Tone,
} from '../../../web/src/ui';
import './style.css';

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

const FINISHED_TTL_MS = 60_000;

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

function statusToTone(status: string): Tone {
  switch (status) {
    case 'running':
      return 'live';
    case 'waiting':
    case 'interrupted':
      return 'attn';
    case 'done':
      return 'ok';
    case 'error':
      return 'bad';
    default:
      return 'idle';
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case 'running':
      return 'Running';
    case 'waiting':
      return 'Waiting';
    case 'done':
      return 'Done';
    case 'error':
      return 'Failed';
    case 'interrupted':
      return 'Stopped';
    default:
      return status;
  }
}

function opTone(status: string): Tone {
  switch (status) {
    case 'running':
      return 'live';
    case 'ok':
      return 'ok';
    case 'error':
      return 'bad';
    default:
      return 'idle';
  }
}

const TaskCard: React.FC<{
  task: OpenCodeTask;
  nowMs: number;
  pcConnected: boolean;
  expanded: boolean;
  onToggleExpand: () => void;
  onOpen: () => Promise<unknown>;
}> = ({ task, nowMs, pcConnected, expanded, onToggleExpand, onOpen }) => {
  const openAct = useAction();
  const isActive = task.status === 'running' || task.status === 'waiting';
  const tone = statusToTone(task.status);
  const ops = (task.recentOps ?? []).slice(0, 3);
  const ttlRemainMs =
    !isActive && task.updatedAt > 0
      ? Math.max(0, FINISHED_TTL_MS - Math.max(0, nowMs - task.updatedAt))
      : 0;
  const ttlRatio =
    !isActive && task.updatedAt > 0 ? Math.max(0, Math.min(1, ttlRemainMs / FINISHED_TTL_MS)) : 0;
  const ttlSec = Math.ceil(ttlRemainMs / 1000);

  return (
    <div
      className={`ui-card sc-oc-card ${!expanded ? 'is-collapsed' : ''}`}
      data-tone={tone}
    >
      <button
        type="button"
        className="sc-oc-card-main"
        disabled={!pcConnected}
        aria-busy={openAct.pending || undefined}
        onClick={() => void openAct.run(onOpen)}
        title="Focus session on PC"
      >
        <div className="sc-oc-card-top">
          <span className="sc-oc-proj">
            <span className="sc-oc-proj-name">{task.projectName || 'OPENCODE'}</span>
            <Icon name="external" size={13} className="sc-oc-proj-ext" />
          </span>
          <span className="sc-oc-card-meta">
            <span className="sc-oc-status" data-tone={tone}>
              {statusLabel(task.status)}
            </span>
            <span className="sc-oc-time">
              {isActive
                ? formatElapsed(task.startedAt, nowMs)
                : `${formatClock(task.updatedAt)} · ${ttlSec}s`}
            </span>
          </span>
        </div>

        <div className="sc-oc-title">{task.title || task.sessionId}</div>

        {expanded && (
          <div className="sc-oc-body">
            {task.lastText && <div className="sc-oc-ai-text">{task.lastText}</div>}

            {isActive && ops.length > 0 && (
              <div className="sc-oc-ops">
                {ops.map((op) => (
                  <div key={op.id} className="sc-oc-op-row">
                    <Led tone={opTone(op.status)} />
                    <span className="sc-oc-op-name">{op.name}</span>
                    {op.summary && <span className="sc-oc-op-sum">{op.summary}</span>}
                  </div>
                ))}
              </div>
            )}

            {task.detail && <div className="sc-oc-detail">{task.detail}</div>}
          </div>
        )}

        <PendingBar active={openAct.pending} />
      </button>

      <div className="sc-oc-card-fold">
        <IconBtn
          icon={expanded ? 'minus' : 'plus'}
          label={expanded ? 'Collapse task' : 'Expand task'}
          iconSize={16}
          onClick={onToggleExpand}
        />
      </div>

      {!isActive && task.updatedAt > 0 && (
        <div className="sc-oc-ttl-bar" aria-hidden="true">
          <div className="sc-oc-ttl-fill" style={{ transform: `scaleX(${ttlRatio})` }} />
        </div>
      )}
    </div>
  );
};

/** Center Stage: Active & Recent OpenCode Sessions */
const OpenCodeCenterView: React.FC<WidgetProps<OpenCodeState>> = ({ state, pcConnected, invoke }) => {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});

  const tasks = state?.tasks ?? [];
  const running = state?.runningCount ?? 0;
  const waiting = state?.waitingCount ?? 0;
  const hasFinished = tasks.some((t) => t.status !== 'running' && t.status !== 'waiting');
  const connected = Boolean(pcConnected && state?.connected);

  useEffect(() => {
    if (running === 0 && waiting === 0 && !hasFinished) return;
    const id = window.setInterval(() => setNowMs(Date.now()), 500);
    return () => window.clearInterval(id);
  }, [running, waiting, hasFinished]);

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

  return (
    <div className="sc-oc-center">
      <ViewHeader
        kicker="OPENCODE"
        badge={
          <Badge tone={connected ? 'ok' : 'idle'}>
            {!pcConnected ? 'PC offline' : connected ? 'Online' : 'Not running'}
          </Badge>
        }
        right={
          <>
            {waiting > 0 && <Count tone="attn" value={waiting} label="waiting" />}
            {running > 0 && <Count tone="live" value={running} label="running" />}
            {running === 0 && waiting === 0 && <Count tone="idle" label="Idle" />}
          </>
        }
      />

      {tasks.length === 0 ? (
        <EmptyState
          title={!pcConnected ? 'PC offline' : connected ? 'No active tasks' : 'OPENCODE not running'}
          hint={
            !pcConnected
              ? 'Start SideCenter on PC to connect.'
              : connected
                ? 'Start a task in OPENCODE on PC to track it here.'
                : 'Launch OPENCODE on PC to connect automatically.'
          }
        />
      ) : (
        <div
          className={[
            'sc-oc-list',
            tasks.length <= 2 ? 'is-fill-col' : 'is-two-col',
            tasks.length >= 3 && tasks.length <= 4 ? 'is-fill-grid' : '',
            tasks.length === 3 ? 'is-three' : '',
          ]
            .filter(Boolean)
            .join(' ')}
        >
          {tasks.map((task) => (
            <TaskCard
              key={task.sessionId}
              task={task}
              nowMs={nowMs}
              pcConnected={pcConnected}
              expanded={!collapsed[task.sessionId]}
              onToggleExpand={() => toggleCollapse(task.sessionId)}
              onOpen={() => invoke('open', { sessionId: task.sessionId, directory: task.directory })}
            />
          ))}
        </div>
      )}
    </div>
  );
};

/** Right Rail: Compact OpenCode Status Tile */
const OpenCodeRightTile: React.FC<WidgetProps<OpenCodeState>> = ({ state, pcConnected, navigate }) => {
  const running = state?.runningCount ?? 0;
  const waiting = state?.waitingCount ?? 0;
  const connected = Boolean(pcConnected && state?.connected);
  const topTask = state?.tasks?.[0];

  const tone: Tone = !connected
    ? 'idle'
    : waiting > 0
      ? 'attn'
      : running > 0
        ? 'live'
        : 'idle';

  const mainText = !pcConnected
    ? 'PC offline'
    : !connected
      ? 'Offline'
      : waiting > 0
        ? `${waiting} wait`
        : running > 0
          ? `${running} run`
          : 'Idle';

  const subText = topTask
    ? `${topTask.projectName}: ${topTask.title}`
    : connected
      ? 'No tasks'
      : 'Waiting';

  return (
    <Tile
      label="OPENCODE"
      tone={tone}
      emphasize={waiting > 0 || running > 0}
      value={mainText}
      sub={subText}
      onOpen={() => navigate('opencode:center')}
      title="Open OPENCODE tasks"
    />
  );
};

const opencodePlugin: WebPlugin<OpenCodeState> = {
  id: 'opencode',
  name: 'OPENCODE Tasks',
  slots: [
    {
      slotId: 'opencode:center',
      zone: 'center',
      label: 'OPENCODE',
      shortCode: 'OC',
      icon: 'opencode',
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
