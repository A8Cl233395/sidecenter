import React, { useEffect, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

const ClockCenterView: React.FC<WidgetProps> = ({ pcConnected, hubConnected }) => {
  const [now, setNow] = useState(() => new Date());

  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), 250);
    return () => window.clearInterval(id);
  }, []);

  const hh = now.getHours().toString().padStart(2, '0');
  const mm = now.getMinutes().toString().padStart(2, '0');
  const ss = now.getSeconds().toString().padStart(2, '0');
  const ymd = `${now.getFullYear()}/${String(now.getMonth() + 1).padStart(2, '0')}/${String(now.getDate()).padStart(2, '0')}`;
  const weekday = now.toLocaleDateString('zh-CN', { weekday: 'short' });
  const dateStr = `${ymd} ${weekday}`;

  return (
    <div className="sc-clock-center">
      <div className="sc-clock-meta-row">
        <span className="sc-tag">SYS // CLOCK</span>
        <span className="sc-clock-date">{dateStr}</span>
      </div>

      <div className="sc-clock-digits">
        <span className="sc-clock-hm">{hh}:{mm}</span>
        <span className="sc-clock-sec">{ss}</span>
      </div>

      <div className="sc-clock-status-strip">
        <div className="sc-kv-cell">
          <span className="sc-kv-k">HUB</span>
          <span className={`sc-kv-v ${hubConnected ? 'is-ok' : 'is-warn'}`}>
            {hubConnected ? 'LINKED' : 'RETRY'}
          </span>
        </div>
        <div className="sc-kv-cell">
          <span className="sc-kv-k">PC AGENT</span>
          <span className={`sc-kv-v ${pcConnected ? 'is-ok' : 'is-off'}`}>
            {pcConnected ? 'ONLINE' : 'OFFLINE'}
          </span>
        </div>
      </div>
    </div>
  );
};

/** Right Rail: Compact 64px Digital Clock Tile */
const ClockRightTile: React.FC<WidgetProps> = ({ navigate }) => {
  const [now, setNow] = useState(() => new Date());

  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), 250);
    return () => window.clearInterval(id);
  }, []);

  const hh = now.getHours().toString().padStart(2, '0');
  const mm = now.getMinutes().toString().padStart(2, '0');
  const ss = now.getSeconds().toString().padStart(2, '0');
  const md = `${String(now.getMonth() + 1).padStart(2, '0')}/${String(now.getDate()).padStart(2, '0')}`;
  const weekday = now.toLocaleDateString('zh-CN', { weekday: 'short' });

  return (
    <button
      type="button"
      className="sc-right-clock"
      onClick={() => navigate('clock:center')}
      title="Open Desk Clock"
    >
      <div className="sc-right-clock-head">
        <span className="sc-right-clock-tag">CLOCK</span>
        <span className="sc-right-clock-date">{md} {weekday}</span>
      </div>
      <div className="sc-right-clock-time">
        <span className="sc-right-clock-hm">{hh}:{mm}</span>
        <span className="sc-right-clock-sec">:{ss}</span>
      </div>
    </button>
  );
};

const clockPlugin: WebPlugin = {
  id: 'clock',
  name: 'Desk Clock',
  slots: [
    {
      slotId: 'clock:center',
      zone: 'center',
      label: 'CLOCK',
      shortCode: 'CLK',
      defaultEnabled: true,
      Component: ClockCenterView,
    },
    {
      slotId: 'clock:right',
      zone: 'right',
      label: 'CLOCK',
      shortCode: 'CLK',
      defaultEnabled: true,
      Component: ClockRightTile,
    },
  ],
};

export default clockPlugin;
