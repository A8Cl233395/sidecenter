import React, { useEffect, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import {
  Badge,
  Bar,
  EmptyState,
  IconBtn,
  Led,
  useAction,
  ViewHeader,
  type Tone,
} from '../../../web/src/ui';
import './style.css';

interface UsageBucket {
  id: string;
  label: string;
  window?: 'weekly' | '5h' | string;
  remaining: number;
  resetAt?: string;
  unused?: boolean;
}

interface UsageGroup {
  name: string;
  description?: string;
  buckets: UsageBucket[];
}

interface ProviderUsage {
  id: string;
  name: string;
  status: 'ok' | 'offline' | 'error' | string;
  cached?: boolean;
  detail?: string;
  groups: UsageGroup[];
  updatedAt?: number;
}

interface UsageState {
  providers?: ProviderUsage[];
  updatedAt?: number;
}

function pctTone(pct: number): Tone {
  if (pct <= 15) return 'bad';
  if (pct <= 40) return 'attn';
  return 'ok';
}

function pctBarColor(pct: number): string {
  if (pct <= 15) return 'var(--danger-text)';
  if (pct <= 40) return 'var(--warn)';
  return 'var(--ok)';
}

function providerTone(status: string, isCached: boolean): Tone {
  if (isCached) return 'idle';
  switch (status) {
    case 'ok':
      return 'ok';
    case 'error':
      return 'bad';
    default:
      return 'idle';
  }
}

function providerStatusLabel(status: string, isCached: boolean): string {
  if (isCached) return 'Cached';
  switch (status) {
    case 'ok':
      return 'Online';
    case 'error':
      return 'Error';
    default:
      return 'Offline';
  }
}

function windowShortLabel(b: UsageBucket): string {
  if (b.window === 'weekly') return 'Weekly';
  if (b.window === '5h') return '5-Hour';
  return b.label || 'Limit';
}

function formatResetStatus(b: UsageBucket, nowMs: number): string {
  if (b.unused || !b.resetAt) return 'Unused';
  const ts = Date.parse(b.resetAt);
  if (Number.isNaN(ts) || ts <= 0) return 'Unused';
  const diffSec = Math.floor((ts - nowMs) / 1000);
  if (diffSec <= 0) return 'Resetting';
  const days = Math.floor(diffSec / 86400);
  const hours = Math.floor((diffSec % 86400) / 3600);
  const mins = Math.floor((diffSec % 3600) / 60);
  if (days > 0) return `Resets in ${days}d ${hours}h`;
  if (hours > 0) return `Resets in ${hours}h ${mins}m`;
  return `Resets in ${Math.max(1, mins)}m`;
}

function formatPct(pct: number): string {
  return `${Math.round(pct)}%`;
}

function formatTime(ts: number | undefined): string {
  if (!ts) return '';
  return new Date(ts).toLocaleTimeString([], {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

const QuotaCenter: React.FC<WidgetProps<UsageState>> = ({ state, pcConnected, invoke }) => {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const refresh = useAction();

  useEffect(() => {
    const id = window.setInterval(() => setNowMs(Date.now()), 30_000);
    return () => window.clearInterval(id);
  }, []);

  const providers = state?.providers ?? [];
  const hasCachedData = providers.some((p) => p.status === 'ok' && p.groups.length > 0);
  const liveCount = pcConnected
    ? providers.filter((p) => p.status === 'ok' && !p.cached).length
    : 0;
  const headerTone: Tone = liveCount > 0 ? 'ok' : 'idle';
  const headerText = !pcConnected
    ? hasCachedData
      ? 'Cached'
      : 'PC Offline'
    : liveCount > 0
      ? `${liveCount}/${providers.length} Online`
      : hasCachedData
        ? 'Cached'
        : 'Idle';

  const handleRefresh = () => {
    refresh.run(() => invoke('refresh'), { flashOk: true });
  };

  return (
    <div className="qta-center">
      <ViewHeader
        kicker="AI // QUOTA"
        badge={<Badge tone={headerTone}>{headerText}</Badge>}
        right={
          <>
            {state?.updatedAt ? (
              <span className="qta-updated">{formatTime(state.updatedAt)}</span>
            ) : null}
            <IconBtn
              icon="reset"
              label="Refresh quota"
              disabled={!pcConnected}
              pending={refresh.pending}
              result={refresh.result}
              onClick={handleRefresh}
            />
          </>
        }
      />

      {!pcConnected && !hasCachedData ? (
        <div className="qta-body">
          <EmptyState
            kicker="OFFLINE"
            title="PC Agent offline"
            hint="Connect SideCenter PC Agent to monitor local AI quotas."
          />
        </div>
      ) : providers.length === 0 ? (
        <div className="qta-body">
          <EmptyState
            kicker="QUOTA"
            title="Waiting for quota data"
            hint="Querying local AI providers..."
          />
        </div>
      ) : (
        <div className="qta-body">
          <div className="qta-grid" data-count={providers.length}>
            {providers.map((p) => {
              const isCached = Boolean(p.cached || (!pcConnected && p.status === 'ok'));
              return (
              <section key={p.id} className="qta-card" data-status={p.status}>
                <header className="qta-card-head">
                  <span className="qta-card-name">{p.name}</span>
                  <Badge tone={providerTone(p.status, isCached)}>
                    {providerStatusLabel(p.status, isCached)}
                  </Badge>
                </header>

                {p.status !== 'ok' ? (
                  <div className="qta-card-empty">
                    <span className="qta-card-empty-text">
                      {p.detail || 'Service not running'}
                    </span>
                  </div>
                ) : p.groups.length === 0 ? (
                  <div className="qta-card-empty">
                    <span className="qta-card-empty-text">No quota groups reported</span>
                  </div>
                ) : (
                  <div className="qta-groups">
                    {p.groups.map((g) => {
                      const primary = g.buckets[0];
                      const subBuckets = g.buckets.slice(1);
                      return (
                        <div key={g.name} className="qta-group">
                          {primary && (
                            <div className="qta-primary">
                              <div className="qta-row-top">
                                <div className="qta-row-title">
                                  <span className="qta-group-name">{g.name}</span>
                                  <span className="qta-win-tag">{windowShortLabel(primary)}</span>
                                </div>
                                <div className="qta-row-right">
                                  <span
                                    className="qta-reset"
                                    data-unused={
                                      primary.unused || !primary.resetAt ? 'true' : undefined
                                    }
                                  >
                                    {formatResetStatus(primary, nowMs)}
                                  </span>
                                  <span
                                    className="qta-pct"
                                    data-tone={pctTone(primary.remaining)}
                                  >
                                    {formatPct(primary.remaining)}
                                  </span>
                                </div>
                              </div>
                              <Bar
                                value={primary.remaining}
                                color={pctBarColor(primary.remaining)}
                              />
                            </div>
                          )}

                          {subBuckets.length > 0 && (
                            <div className="qta-sublist">
                              {subBuckets.map((sub) => (
                                <div key={sub.id} className="qta-sub">
                                  <div className="qta-row-top">
                                    <span className="qta-sub-label">
                                      {windowShortLabel(sub)}
                                    </span>
                                    <div className="qta-row-right">
                                      <span
                                        className="qta-reset"
                                        data-unused={
                                          sub.unused || !sub.resetAt ? 'true' : undefined
                                        }
                                      >
                                        {formatResetStatus(sub, nowMs)}
                                      </span>
                                      <span
                                        className="qta-sub-pct"
                                        data-tone={pctTone(sub.remaining)}
                                      >
                                        {formatPct(sub.remaining)}
                                      </span>
                                    </div>
                                  </div>
                                  <Bar
                                    thin
                                    value={sub.remaining}
                                    color={pctBarColor(sub.remaining)}
                                  />
                                </div>
                              ))}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
};

const QuotaTile: React.FC<WidgetProps<UsageState>> = ({ state, pcConnected, navigate }) => {
  const providers = state?.providers ?? [];
  const activeBuckets = providers
    .filter((p) => p.status === 'ok')
    .flatMap((p) =>
      p.groups.flatMap((g) =>
        g.buckets.map((b) => ({
          provider: p.name,
          group: g.name,
          window: windowShortLabel(b),
          remaining: b.remaining,
        }))
      )
    );

  const hasData = activeBuckets.length > 0;
  const lowest = hasData
    ? activeBuckets.reduce((min, cur) => (cur.remaining < min.remaining ? cur : min))
    : null;
  const tone: Tone = lowest ? pctTone(lowest.remaining) : 'idle';
  const pct = lowest ? lowest.remaining : 0;
  const sub = lowest
    ? `${lowest.group.split(' ')[0]} · ${lowest.window}`
    : pcConnected
      ? 'Offline'
      : 'No PC';

  return (
    <button
      type="button"
      className={`qta-tile ${lowest && tone !== 'ok' ? 'is-emph' : ''}`}
      data-tone={tone}
      onClick={() => navigate('usage:center')}
      title={
        lowest
          ? `${lowest.provider} · ${lowest.group} (${lowest.window}): ${formatPct(lowest.remaining)}`
          : 'Open AI Quota'
      }
    >
      <div className="qta-tile-head">
        <span className="qta-tile-label">
          <Led tone={tone} />
          <span>QUOTA</span>
        </span>
        <span className="qta-tile-val" data-tone={tone}>
          {lowest ? formatPct(pct) : '--'}
        </span>
      </div>
      <Bar
        value={pct}
        color={lowest ? pctBarColor(pct) : 'var(--line-strong)'}
        className="qta-tile-bar"
      />
      <div className="qta-tile-sub">{sub}</div>
    </button>
  );
};

const usagePlugin: WebPlugin<UsageState> = {
  id: 'usage',
  name: 'AI Quota',
  slots: [
    {
      slotId: 'usage:center',
      zone: 'center',
      label: 'QUOTA',
      shortCode: 'QTA',
      icon: 'usage',
      defaultEnabled: true,
      Component: QuotaCenter,
    },
    {
      slotId: 'usage:right',
      zone: 'right',
      label: 'QUOTA',
      shortCode: 'QTA',
      defaultEnabled: true,
      Component: QuotaTile,
    },
  ],
};

export default usagePlugin;
