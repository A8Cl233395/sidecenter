import React from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import { Icon, PendingBar, useAction, Wipe } from '../../../web/src/ui';
import './style.css';

interface ReplayState {
  ready?: boolean;
  mode?: string;
  target?: string;
  saveCount?: number;
  lastMessage?: string;
}

const ReplayRightTile: React.FC<WidgetProps<ReplayState>> = ({ state, invoke, pcConnected }) => {
  const { run, pending, result } = useAction();

  const handleSave = () => {
    if (!pcConnected || pending) return;
    void run(() => invoke('save'), { flashOk: true });
  };

  const label =
    result === 'ok'
      ? 'Saved'
      : result === 'bad'
        ? 'Failed'
        : pending
          ? 'Saving…'
          : 'Replay';

  return (
    <button
      type="button"
      className="sc-replay-tile"
      data-result={result ?? undefined}
      aria-busy={pending || undefined}
      disabled={!pcConnected}
      onClick={handleSave}
      title="Save instant replay"
    >
      <Wipe />
      <div className="sc-replay-content">
        <div className="sc-replay-head">
          <Icon name="record" size={14} className="sc-replay-icon" />
          <span className="sc-replay-label">{label}</span>
        </div>
        <div className="sc-replay-sub">
          {!pcConnected ? 'PC offline' : state?.target || 'CTRL+ALT+SHIFT+S'}
        </div>
      </div>
      <PendingBar active={pending} />
    </button>
  );
};

const instantReplayPlugin: WebPlugin<ReplayState> = {
  id: 'instant-replay',
  name: 'Instant Replay',
  slots: [
    {
      slotId: 'instant-replay:right',
      zone: 'right',
      label: 'REPLAY',
      shortCode: 'REC',
      defaultEnabled: true,
      Component: ReplayRightTile,
    },
  ],
};

export default instantReplayPlugin;
