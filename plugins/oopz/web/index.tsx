import React, { useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import {
  Badge,
  Count,
  EmptyState,
  Icon,
  Led,
  PendingBar,
  useAction,
  ViewHeader,
  Wipe,
  type Tone,
} from '../../../web/src/ui';
import './style.css';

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
  const micAct = useAction();
  const hpAct = useAction();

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

  const toggleMic = () => {
    if (!connected || micAct.pending) return;
    void micAct.run(() => invoke('set_mic', { enabled: !micEnabled }));
  };

  const toggleHeadphone = () => {
    if (!connected || hpAct.pending) return;
    void hpAct.run(() => invoke('set_headphone', { enabled: !headphoneEnabled }));
  };

  const statusTone: Tone = !connected ? 'idle' : inChannel ? 'ok' : 'idle';
  const statusText = !pcConnected
    ? 'PC offline'
    : !connected
      ? 'Not running'
      : inChannel
        ? 'In voice'
        : 'Idle';

  const micMuted = !micEnabled || micForbidden;
  const micTone: Tone = !connected ? 'idle' : micMuted ? 'bad' : 'ok';
  const hpTone: Tone = !connected ? 'idle' : !headphoneEnabled ? 'bad' : 'ok';

  return (
    <div className="sc-oopz-center">
      <ViewHeader
        kicker="OOPZ"
        badge={<Badge tone={statusTone}>{statusText}</Badge>}
        right={
          inChannel ? (
            <Count tone="ok" value={activeNum} label="online" />
          ) : (
            <Count tone="idle" label="No channel" />
          )
        }
      />

      <div className="sc-oopz-stage">
        {inChannel ? (
          <div className={`sc-oopz-members ${members.length <= 2 && extraCount === 0 ? 'is-single' : ''}`}>
            {members.map((m) => {
              const isMuted = Boolean(m.muted || (m.isSelf && !micEnabled));
              const isSelfDeafened = Boolean(m.isSelf && !headphoneEnabled);
              const cardTone: Tone = m.talking ? 'ok' : m.isSelf ? 'live' : 'idle';
              return (
                <div
                  key={m.uid}
                  className={`ui-card sc-oopz-member ${m.talking ? 'is-talking' : ''}`}
                  data-tone={cardTone}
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
                      {m.talking && (
                        <span className="sc-oopz-mtag" data-tone="ok">
                          Speaking
                        </span>
                      )}
                      {isMuted && (
                        <span className="sc-oopz-mtag" data-tone="bad">
                          Muted
                        </span>
                      )}
                      {isSelfDeafened && (
                        <span className="sc-oopz-mtag" data-tone="bad">
                          Deafened
                        </span>
                      )}
                      {!m.talking && !isMuted && !isSelfDeafened && (
                        <span className="sc-oopz-mtag" data-tone="idle">
                          Online
                        </span>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}

            {extraCount > 0 && (
              <div className="sc-oopz-extra">
                +{extraCount} more in channel ({activeNum} online)
              </div>
            )}
          </div>
        ) : (
          <EmptyState
            title={!pcConnected ? 'PC offline' : !connected ? 'OOPZ not running' : 'Not in voice channel'}
            hint={
              !pcConnected
                ? 'Start SideCenter on PC to connect.'
                : !connected
                  ? 'Launch OOPZ on PC to sync voice state.'
                  : 'Mic and headphone controls below remain synced.'
            }
          />
        )}
      </div>

      <div className="sc-oopz-controls">
        <button
          type="button"
          className={`sc-oopz-ctrl ${micMuted ? 'is-muted' : ''}`}
          data-tone={micTone}
          data-result={micAct.result ?? undefined}
          aria-busy={micAct.pending || undefined}
          aria-pressed={!micEnabled}
          disabled={!connected}
          onClick={toggleMic}
        >
          <Wipe />
          <div className="sc-oopz-ctrl-body">
            <div className="sc-oopz-ctrl-icon">
              <Icon name={micMuted ? 'mic-off' : 'mic'} size={22} />
            </div>
            <div className="sc-oopz-ctrl-text">
              <div className="sc-oopz-ctrl-title">
                {micForbidden ? 'Channel muted' : micEnabled ? 'Mic on' : 'Mic muted'}
              </div>
              <div className="sc-oopz-ctrl-sub">
                {!connected
                  ? 'OOPZ offline'
                  : micAct.pending
                    ? 'Syncing…'
                    : micEnabled
                      ? 'Tap to mute'
                      : 'Tap to unmute'}
              </div>
            </div>
            <Led tone={micTone} />
          </div>
          <PendingBar active={micAct.pending} />
        </button>

        <button
          type="button"
          className={`sc-oopz-ctrl ${!headphoneEnabled ? 'is-muted' : ''}`}
          data-tone={hpTone}
          data-result={hpAct.result ?? undefined}
          aria-busy={hpAct.pending || undefined}
          aria-pressed={!headphoneEnabled}
          disabled={!connected}
          onClick={toggleHeadphone}
        >
          <Wipe />
          <div className="sc-oopz-ctrl-body">
            <div className="sc-oopz-ctrl-icon">
              <Icon name={!headphoneEnabled ? 'headphone-off' : 'headphone'} size={22} />
            </div>
            <div className="sc-oopz-ctrl-text">
              <div className="sc-oopz-ctrl-title">
                {headphoneEnabled ? 'Audio on' : 'Deafened'}
              </div>
              <div className="sc-oopz-ctrl-sub">
                {!connected
                  ? 'OOPZ offline'
                  : hpAct.pending
                    ? 'Syncing…'
                    : headphoneEnabled
                      ? 'Tap to deafen'
                      : 'Tap to undeafen'}
              </div>
            </div>
            <Led tone={hpTone} />
          </div>
          <PendingBar active={hpAct.pending} />
        </button>
      </div>
    </div>
  );
};

/** Right Rail: Control-only tile — two full-height toggle buttons (navigation via left rail) */
const OopzRightTile: React.FC<WidgetProps<OopzState>> = ({ state, pcConnected, invoke }) => {
  const micAct = useAction();
  const hpAct = useAction();

  const connected = Boolean(pcConnected && state?.connected);
  const headphoneEnabled = state?.headphoneEnabled ?? true;
  const micEnabled = Boolean((state?.micEnabled ?? true) && headphoneEnabled);
  const micForbidden = Boolean(state?.micForbidden);
  const micMuted = !micEnabled || micForbidden;

  const toggleMic = () => {
    if (!connected || micAct.pending) return;
    void micAct.run(() => invoke('set_mic', { enabled: !micEnabled }));
  };

  const toggleHeadphone = () => {
    if (!connected || hpAct.pending) return;
    void hpAct.run(() => invoke('set_headphone', { enabled: !headphoneEnabled }));
  };

  return (
    <div className="sc-right-oopz">
      <button
        type="button"
        className={`sc-right-oopz-btn ${micMuted ? 'is-muted' : ''}`}
        data-result={micAct.result ?? undefined}
        aria-busy={micAct.pending || undefined}
        aria-label={micEnabled ? 'Mute mic' : 'Unmute mic'}
        aria-pressed={!micEnabled}
        title={micForbidden ? 'Channel muted' : micEnabled ? 'Tap to mute' : 'Tap to unmute'}
        disabled={!connected}
        onClick={toggleMic}
      >
        <Wipe />
        <span className="ui-btn-body">
          <Icon name={micMuted ? 'mic-off' : 'mic'} size={20} />
        </span>
        <span className="sc-right-oopz-btn-lbl">{micMuted ? 'Muted' : 'Mic'}</span>
        <PendingBar active={micAct.pending} />
      </button>

      <button
        type="button"
        className={`sc-right-oopz-btn ${!headphoneEnabled ? 'is-muted' : ''}`}
        data-result={hpAct.result ?? undefined}
        aria-busy={hpAct.pending || undefined}
        aria-label={headphoneEnabled ? 'Deafen audio' : 'Undeafen audio'}
        aria-pressed={!headphoneEnabled}
        title={headphoneEnabled ? 'Tap to deafen' : 'Tap to undeafen'}
        disabled={!connected}
        onClick={toggleHeadphone}
      >
        <Wipe />
        <span className="ui-btn-body">
          <Icon name={!headphoneEnabled ? 'headphone-off' : 'headphone'} size={20} />
        </span>
        <span className="sc-right-oopz-btn-lbl">{!headphoneEnabled ? 'Deaf' : 'Audio'}</span>
        <PendingBar active={hpAct.pending} />
      </button>
    </div>
  );
};

const oopzPlugin: WebPlugin<OopzState> = {
  id: 'oopz',
  name: 'OOPZ Voice',
  slots: [
    {
      slotId: 'oopz:center',
      zone: 'center',
      label: 'OOPZ',
      shortCode: 'OPZ',
      icon: 'oopz',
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
