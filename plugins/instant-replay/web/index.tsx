import React, { useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface ReplayState {
  ready?: boolean;
  mode?: string;
  target?: string;
  saveCount?: number;
  lastMessage?: string;
}

const ReplayRightTile: React.FC<WidgetProps<ReplayState>> = ({ state, invoke, pcConnected }) => {
  const [saving, setSaving] = useState(false);
  const [status, setStatus] = useState<'idle' | 'ok' | 'err'>('idle');

  const handleSave = async () => {
    setSaving(true);
    setStatus('idle');
    try {
      await invoke('save');
      setStatus('ok');
      window.setTimeout(() => setStatus('idle'), 1400);
    } catch {
      setStatus('err');
      window.setTimeout(() => setStatus('idle'), 1800);
    } finally {
      setSaving(false);
    }
  };

  return (
    <button
      className={`sc-right-replay ${status === 'ok' ? 'is-ok' : ''} ${status === 'err' ? 'is-err' : ''}`}
      disabled={!pcConnected || saving}
      onClick={handleSave}
    >
      <div className="sc-right-replay-wipe" />
      <div className="sc-right-replay-content">
        <div className="sc-right-replay-head">
          <span className="sc-right-replay-title-wrap">
            <span className="sc-rec-sq" />
            <span className="sc-right-replay-label">
              {saving ? 'SAVING' : status === 'ok' ? 'SAVED' : status === 'err' ? 'ERROR' : 'REPLAY'}
            </span>
          </span>
        </div>
        <div className="sc-right-replay-sub">
          {state?.target || 'CTRL+ALT+SHIFT+S'}
        </div>
      </div>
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
