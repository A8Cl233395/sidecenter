import React, { useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface OopzMember {
  uid: string;
  name: string;
  avatar?: string;
  isSelf?: boolean;
  talking?: boolean;
  muted?: boolean;
}

interface OopzState {
  connected?: boolean;
  micEnabled?: boolean;
  headphoneEnabled?: boolean;
  micForbidden?: boolean;
  talking?: boolean;
  inChannel?: boolean;
  areaId?: string;
  channelId?: string;
  activeNum?: number;
  members?: OopzMember[];
  updatedAt?: number;
}

const MicIcon: React.FC<{ muted: boolean; size?: number }> = ({ muted, size = 22 }) => (
  <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="square" strokeLinejoin="miter" aria-hidden="true">
    <rect x="9" y="3" width="6" height="11" />
    <path d="M5 11v1a7 7 0 0 0 14 0v-1" />
    <line x1="12" y1="19" x2="12" y2="22" />
    <line x1="8" y1="22" x2="16" y2="22" />
    {muted && <line x1="3" y1="3" x2="21" y2="21" strokeWidth="2.4" />}
  </svg>
);

const HeadphoneIcon: React.FC<{ muted: boolean; size?: number }> = ({ muted, size = 22 }) => (
  <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="square" strokeLinejoin="miter" aria-hidden="true">
    <path d="M4 13v-1a8 8 0 0 1 16 0v1" />
    <rect x="3" y="13" width="4" height="7" />
    <rect x="17" y="13" width="4" height="7" />
    {muted && <line x1="3" y1="3" x2="21" y2="21" strokeWidth="2.4" />}
  </svg>
);

function avatarInitial(name: string): string {
  const s = name.trim();
  if (!s) return '?';
  return Array.from(s)[0].toUpperCase();
}

const MemberAvatarImg: React.FC<{ src: string; name: string }> = ({ src, name }) => {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <span>{avatarInitial(name)}</span>;
  }
  return <img src={src} alt={name} onError={() => setFailed(true)} />;
};

const OopzCenterView: React.FC<WidgetProps<OopzState>> = ({ state, pcConnected, invoke }) => {
  const [pendingMic, setPendingMic] = useState(false);
  const [pendingHP, setPendingHP] = useState(false);

  const connected = Boolean(pcConnected && state?.connected);
  const headphoneEnabled = state?.headphoneEnabled ?? true;
  // In OOPZ, deafening (headphoneEnabled=false) effectively mutes the mic as well;
  // clicking unmute mic while deafened re-opens both mic and headphone in OOPZ.
  const micEnabled = Boolean((state?.micEnabled ?? true) && headphoneEnabled);
  const micForbidden = Boolean(state?.micForbidden);
  const inChannel = Boolean(connected && state?.inChannel);
  const members = state?.members ?? [];
  const activeNum = Math.max(state?.activeNum ?? 0, members.length);
  const extraCount = inChannel && activeNum > members.length ? activeNum - members.length : 0;

  const toggleMic = async () => {
    if (!connected || pendingMic) return;
    setPendingMic(true);
    try {
      await invoke('set_mic', { enabled: !micEnabled });
    } catch {
      // ignore transient action errors; authoritative state arrives via PC snapshot
    } finally {
      setPendingMic(false);
    }
  };

  const toggleHeadphone = async () => {
    if (!connected || pendingHP) return;
    setPendingHP(true);
    try {
      await invoke('set_headphone', { enabled: !headphoneEnabled });
    } catch {
      // ignore transient action errors; authoritative state arrives via PC snapshot
    } finally {
      setPendingHP(false);
    }
  };

  const statusText = !pcConnected
    ? 'PC OFF'
    : !connected
      ? 'OOPZ OFF'
      : inChannel
        ? 'IN VOICE'
        : 'STANDBY';

  return (
    <div className="sc-oopz-center">
      <div className="sc-oopz-head">
        <div className="sc-oopz-head-left">
          <span className="sc-tag">OOPZ // VOICE</span>
          <span className={`sc-state-flag ${connected ? 'is-ok' : ''}`}>{statusText}</span>
        </div>
        <div className="sc-oopz-head-right">
          {inChannel ? (
            <span className="sc-oopz-pill is-live">{activeNum} ONLINE</span>
          ) : (
            <span className="sc-oopz-pill">NO CHANNEL</span>
          )}
        </div>
      </div>

      <div className="sc-oopz-stage">
        {inChannel ? (
          <div className={`sc-oopz-members ${members.length <= 2 && extraCount === 0 ? 'is-single' : ''}`}>
            {members.map((m) => {
              const isMuted = Boolean(m.muted || (m.isSelf && !micEnabled));
              const isSelfDeafened = Boolean(m.isSelf && !headphoneEnabled);
              return (
                <div
                  key={m.uid}
                  className={`sc-oopz-member ${m.talking ? 'is-talking' : ''} ${m.isSelf ? 'is-self' : ''}`}
                >
                  <div className="sc-oopz-avatar">
                    {m.avatar ? (
                      <MemberAvatarImg key={m.avatar} src={m.avatar} name={m.name} />
                    ) : (
                      <span>{avatarInitial(m.name)}</span>
                    )}
                  </div>
                  <div className="sc-oopz-member-info">
                    <div className="sc-oopz-member-name">
                      <span>{m.name}</span>
                      {m.isSelf && <span className="sc-oopz-self-tag">YOU</span>}
                    </div>
                    <div className="sc-oopz-member-tags">
                      {m.talking && <span className="sc-oopz-mtag is-talk">SPEAKING</span>}
                      {isMuted && <span className="sc-oopz-mtag is-danger">已闭麦</span>}
                      {isSelfDeafened && <span className="sc-oopz-mtag is-danger">已闭听筒</span>}
                      {!m.talking && !isMuted && !isSelfDeafened && (
                        <span className="sc-oopz-mtag">ONLINE</span>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}

            {extraCount > 0 && (
              <div className="sc-oopz-extra">
                +{extraCount} 位已在频道内（当前共 {activeNum} 人在线）
              </div>
            )}
          </div>
        ) : (
          <div className="sc-center-empty sc-oopz-empty">
            <div className="sc-center-empty-title">
              {!pcConnected
                ? 'PC AGENT OFFLINE'
                : !connected
                  ? 'OOPZ NOT RUNNING'
                  : 'NOT IN VOICE CHANNEL'}
            </div>
            <div className="sc-center-empty-sub">
              {!pcConnected
                ? 'CONNECT SIDE-CENTER PC AGENT TO SYNC OOPZ'
                : !connected
                  ? 'START OOPZ ON PC TO SYNC AUDIO & VOICE CHANNEL'
                  : '当前未加入语音频道 · 下方闭麦 / 闭听筒按键仍可实时同步'}
            </div>
          </div>
        )}
      </div>

      {/* Persistent Mic / Headphone Controls — always visible even when not in a voice channel */}
      <div className="sc-oopz-controls">
        <button
          type="button"
          className={`sc-oopz-ctrl-btn ${!micEnabled || micForbidden ? 'is-muted' : 'is-open'} ${pendingMic ? 'is-busy' : ''}`}
          disabled={!connected || pendingMic}
          onClick={toggleMic}
          aria-pressed={!micEnabled}
        >
          <div className="sc-oopz-ctrl-icon">
            <MicIcon muted={!micEnabled || micForbidden} />
          </div>
          <div className="sc-oopz-ctrl-text">
            <div className="sc-oopz-ctrl-title">
              {micForbidden ? '频道禁言' : micEnabled ? '麦克风已开' : '已闭麦'}
            </div>
            <div className="sc-oopz-ctrl-sub">
              {!connected
                ? 'OOPZ OFFLINE'
                : pendingMic
                  ? 'SYNCING...'
                  : micEnabled
                    ? 'MIC ON · 点击闭麦'
                    : 'MIC MUTED · 点击开麦'}
            </div>
          </div>
          <span className={`sc-oopz-ctrl-led ${!connected ? 'is-off' : micEnabled && !micForbidden ? 'is-ok' : 'is-danger'}`} />
        </button>

        <button
          type="button"
          className={`sc-oopz-ctrl-btn ${!headphoneEnabled ? 'is-muted' : 'is-open'} ${pendingHP ? 'is-busy' : ''}`}
          disabled={!connected || pendingHP}
          onClick={toggleHeadphone}
          aria-pressed={!headphoneEnabled}
        >
          <div className="sc-oopz-ctrl-icon">
            <HeadphoneIcon muted={!headphoneEnabled} />
          </div>
          <div className="sc-oopz-ctrl-text">
            <div className="sc-oopz-ctrl-title">
              {headphoneEnabled ? '听筒已开' : '已闭听筒'}
            </div>
            <div className="sc-oopz-ctrl-sub">
              {!connected
                ? 'OOPZ OFFLINE'
                : pendingHP
                  ? 'SYNCING...'
                  : headphoneEnabled
                    ? 'AUDIO ON · 点击闭听筒'
                    : 'DEAFENED · 点击开听筒'}
            </div>
          </div>
          <span className={`sc-oopz-ctrl-led ${!connected ? 'is-off' : headphoneEnabled ? 'is-ok' : 'is-danger'}`} />
        </button>
      </div>
    </div>
  );
};

/** Right Rail: Compact 64px OOPZ Status + Quick Mic/Headphone Toggle Tile */
const OopzRightTile: React.FC<WidgetProps<OopzState>> = ({ state, pcConnected, invoke, navigate }) => {
  const [pendingMic, setPendingMic] = useState(false);
  const [pendingHP, setPendingHP] = useState(false);

  const connected = Boolean(pcConnected && state?.connected);
  const headphoneEnabled = state?.headphoneEnabled ?? true;
  const micEnabled = Boolean((state?.micEnabled ?? true) && headphoneEnabled);
  const micForbidden = Boolean(state?.micForbidden);
  const inChannel = Boolean(connected && state?.inChannel);
  const activeNum = Math.max(state?.activeNum ?? 0, state?.members?.length ?? 0);

  const tone = !connected ? 'is-off' : inChannel ? 'is-live' : 'is-idle';
  const statusLabel = !connected ? 'OFF' : inChannel ? `${activeNum} ON` : 'IDLE';

  const toggleMic = async () => {
    if (!connected || pendingMic) return;
    setPendingMic(true);
    try {
      await invoke('set_mic', { enabled: !micEnabled });
    } catch {
      // ignore transient action errors
    } finally {
      setPendingMic(false);
    }
  };

  const toggleHeadphone = async () => {
    if (!connected || pendingHP) return;
    setPendingHP(true);
    try {
      await invoke('set_headphone', { enabled: !headphoneEnabled });
    } catch {
      // ignore transient action errors
    } finally {
      setPendingHP(false);
    }
  };

  return (
    <div className={`sc-right-oopz ${tone}`}>
      <button
        type="button"
        className="sc-right-oopz-head"
        onClick={() => navigate('oopz:center')}
        title="Open OOPZ voice view"
      >
        <span className="sc-right-oopz-tag">OOPZ</span>
        <span className="sc-right-oopz-meta">
          <span className="sc-right-oopz-count">{statusLabel}</span>
          <span className={`sc-right-oopz-sq ${tone}`} />
        </span>
      </button>
      <div className="sc-right-oopz-btns">
        <button
          type="button"
          className={`sc-right-oopz-btn ${!micEnabled || micForbidden ? 'is-muted' : 'is-open'}`}
          disabled={!connected || pendingMic}
          onClick={toggleMic}
          aria-label={micEnabled ? '闭麦' : '开麦'}
          aria-pressed={!micEnabled}
          title={micForbidden ? '频道禁言' : micEnabled ? '点击闭麦' : '点击开麦'}
        >
          <MicIcon muted={!micEnabled || micForbidden} size={17} />
        </button>
        <button
          type="button"
          className={`sc-right-oopz-btn ${!headphoneEnabled ? 'is-muted' : 'is-open'}`}
          disabled={!connected || pendingHP}
          onClick={toggleHeadphone}
          aria-label={headphoneEnabled ? '闭听筒' : '开听筒'}
          aria-pressed={!headphoneEnabled}
          title={headphoneEnabled ? '点击闭听筒' : '点击开听筒'}
        >
          <HeadphoneIcon muted={!headphoneEnabled} size={17} />
        </button>
      </div>
    </div>
  );
};

const oopzPlugin: WebPlugin<OopzState> = {
  id: 'oopz',
  name: 'Oopz Voice',
  slots: [
    {
      slotId: 'oopz:center',
      zone: 'center',
      label: 'OOPZ',
      shortCode: 'OPZ',
      defaultEnabled: true,
      Component: OopzCenterView,
    },
    {
      slotId: 'oopz:right',
      zone: 'right',
      label: 'OOPZ',
      shortCode: 'OPZ',
      defaultEnabled: true,
      Component: OopzRightTile,
    },
  ],
};

export default oopzPlugin;
