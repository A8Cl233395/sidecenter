import React, { useEffect, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import { Led, Tile, ViewHeader } from '../../../web/src/ui';
import './style.css';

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
  const weekday = now.toLocaleDateString('en-US', { weekday: 'short' });
  const dateStr = `${ymd} ${weekday}`;

  const hubTone = hubConnected ? 'ok' : 'attn';
  const pcTone = pcConnected ? 'ok' : 'idle';

  return (
    <div className="sc-clock-center">
      <ViewHeader kicker="CLOCK" right={<span className="sc-clock-date">{dateStr}</span>} />

      <div className="sc-clock-digits">
        <span className="sc-clock-hm">
          {hh}:{mm}
        </span>
        <span className="sc-clock-sec">{ss}</span>
      </div>

      <div className="sc-clock-strip">
        <div className="sc-clock-kv">
          <span className="sc-clock-k">HUB</span>
          <span className="sc-clock-v" data-tone={hubTone}>
            <Led tone={hubTone} />
            <span>{hubConnected ? 'Online' : 'Reconnecting'}</span>
          </span>
        </div>
        <div className="sc-clock-kv">
          <span className="sc-clock-k">PC</span>
          <span className="sc-clock-v" data-tone={pcTone}>
            <Led tone={pcTone} />
            <span>{pcConnected ? 'Online' : 'Offline'}</span>
          </span>
        </div>
      </div>
    </div>
  );
};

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
  const weekday = now.toLocaleDateString('en-US', { weekday: 'short' });

  return (
    <Tile
      label="CLOCK"
      value={
        <>
          {hh}:{mm}
          <span className="sc-clock-rsec">:{ss}</span>
        </>
      }
      sub={`${md} ${weekday}`}
      onOpen={() => navigate('clock:center')}
      title="Open desk clock"
    />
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
      icon: 'clock',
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
