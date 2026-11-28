import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface LyricLine {
  timeSec: number;
  text: string;
  trans?: string;
}

interface MediaState {
  hasSession?: boolean;
  title?: string;
  artist?: string;
  album?: string;
  appId?: string;
  status?: string;
  positionSec?: number;
  durationSec?: number;
  playbackRate?: number;
  thumbnail?: string;
  updatedAt?: number;
  lyrics?: LyricLine[];
  lyricStatus?: string;
}

function formatTime(sec: number): string {
  const s = Math.max(0, Math.floor(sec));
  const m = Math.floor(s / 60);
  const r = s % 60;
  return `${m}:${r.toString().padStart(2, '0')}`;
}

function useLiveMedia(state: MediaState | undefined) {
  const [livePos, setLivePos] = useState<number>(state?.positionSec ?? 0);
  const isPlaying = state?.status === 'Playing';
  const duration = state?.durationSec ?? 0;
  const rate = state?.playbackRate && state.playbackRate > 0 ? state.playbackRate : 1;

  useEffect(() => {
    const rawPos = state?.positionSec ?? 0;
    const ageSec =
      isPlaying && state?.updatedAt ? Math.max(0, (Date.now() - state.updatedAt) / 1000) : 0;
    const basePos =
      duration > 0 ? Math.min(duration, rawPos + ageSec * rate) : rawPos + ageSec * rate;
    setLivePos(basePos);
    if (!isPlaying) return;

    const anchorMs = performance.now();
    const id = window.setInterval(() => {
      const elapsedSec = (performance.now() - anchorMs) / 1000;
      const next = basePos + elapsedSec * rate;
      setLivePos(duration > 0 ? Math.min(duration, next) : next);
    }, 250);
    return () => window.clearInterval(id);
  }, [state?.positionSec, state?.updatedAt, isPlaying, duration, rate]);

  const activeIndex = useMemo(() => {
    const lines = state?.lyrics ?? [];
    if (lines.length === 0) return -1;
    let idx = -1;
    for (let i = 0; i < lines.length; i++) {
      if (lines[i].timeSec <= livePos + 0.35) {
        idx = i;
      } else {
        break;
      }
    }
    return idx;
  }, [state?.lyrics, livePos]);

  const activeLine = activeIndex >= 0 ? state?.lyrics?.[activeIndex] : undefined;
  const progressPct = duration > 0 ? Math.min(100, (livePos / duration) * 100) : 0;
  return { livePos, duration, isPlaying, progressPct, activeIndex, activeLine };
}

/** Center Stage: Detailed Track Info + Full-Height Sliding Bilingual Lyrics */
const MediaCenterView: React.FC<WidgetProps<MediaState>> = ({ state, invoke, pcConnected }) => {
  const [busy, setBusy] = useState(false);
  const { livePos, duration, isPlaying, progressPct, activeIndex } = useLiveMedia(state);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const activeRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const stage = stageRef.current;
    const el = activeRef.current;
    if (!stage || !el) return;
    const targetTop = el.offsetTop - stage.clientHeight / 2 + el.clientHeight / 2;
    stage.scrollTo({ top: Math.max(0, targetTop), behavior: 'smooth' });
  }, [activeIndex, state?.title]);

  const send = async (action: string) => {
    setBusy(true);
    try {
      await invoke(action);
    } finally {
      setBusy(false);
    }
  };

  if (!state?.hasSession) {
    return (
      <div className="sc-center-empty">
        <div className="sc-tag">MEDIA // SMTC</div>
        <div className="sc-center-empty-title">NO ACTIVE AUDIO SESSION</div>
        <div className="sc-center-empty-sub">
          {pcConnected ? 'START PLAYBACK ON PC TO SYNC' : 'WAITING FOR PC AGENT'}
        </div>
      </div>
    );
  }

  return (
    <div className="sc-media-center">
      <div className="sc-media-center-top">
        <div className="sc-media-cover-lg">
          {state.thumbnail ? (
            <img src={state.thumbnail} alt="Cover" />
          ) : (
            <div className="sc-cover-fallback">AUDIO</div>
          )}
        </div>

        <div className="sc-media-detail">
          <div className="sc-media-detail-head">
            <span className="sc-tag">MEDIA // SMTC</span>
            <span className={`sc-state-flag ${isPlaying ? 'is-ok' : ''}`}>
              {(state.status || 'IDLE').toUpperCase()}
            </span>
          </div>
          <div className="sc-media-detail-title" title={state.title}>
            {state.title || 'UNTITLED TRACK'}
          </div>
          <div className="sc-media-detail-artist" title={state.artist}>
            {state.artist || 'UNKNOWN ARTIST'}
            {state.album ? ` — ${state.album}` : ''}
          </div>

          <div className="sc-media-detail-progress">
            <div className="sc-sharp-track">
              <div className="sc-sharp-fill" style={{ width: `${progressPct}%` }} />
            </div>
            <div className="sc-time-row">
              <span>{formatTime(livePos)}</span>
              <span>{duration > 0 ? formatTime(duration) : '--:--'}</span>
            </div>
          </div>
        </div>
      </div>

      <div className="sc-media-lyrics-stage" ref={stageRef}>
        {state.lyrics && state.lyrics.length > 0 ? (
          <div className="sc-lyr-list">
            {state.lyrics.map((line, i) => {
              const isAct = i === activeIndex;
              return (
                <div
                  key={`${line.timeSec}-${i}`}
                  ref={isAct ? activeRef : undefined}
                  className={`sc-lyr-item ${isAct ? 'is-active' : ''}`}
                >
                  <div className="sc-lyr-orig">{line.text}</div>
                  {line.trans && <div className="sc-lyr-trans">{line.trans}</div>}
                </div>
              );
            })}
          </div>
        ) : (
          <div className="sc-lyr-empty">
            {state.lyricStatus === 'loading' ? 'SYNCING LYRICS...' : 'NO SYNCED LYRICS'}
          </div>
        )}
      </div>

      <div className="sc-media-center-actions">
        <button
          className="sc-sharp-btn"
          disabled={!pcConnected || busy}
          onClick={() => send('prev')}
        >
          |&lt; PREV
        </button>
        <button
          className="sc-sharp-btn is-accent"
          disabled={!pcConnected || busy}
          onClick={() => send('play_pause')}
        >
          {isPlaying ? '|| PAUSE' : '> PLAY'}
        </button>
        <button
          className="sc-sharp-btn"
          disabled={!pcConnected || busy}
          onClick={() => send('next')}
        >
          NEXT &gt;|
        </button>
      </div>
    </div>
  );
};

/** Bottom Bar: Glanceable Song Title + Live Lyric + Instant Transport */
const MediaBottomBar: React.FC<WidgetProps<MediaState>> = ({ state, invoke, navigate, pcConnected }) => {
  const [busy, setBusy] = useState(false);
  const { duration, isPlaying, progressPct, activeLine } = useLiveMedia(state);
  const showProgress = Boolean(state?.hasSession) && duration > 0 && progressPct > 0;

  const send = async (action: string) => {
    setBusy(true);
    try {
      await invoke(action);
    } finally {
      setBusy(false);
    }
  };

  const openMediaTab = () => navigate('media-smtc:center');

  return (
    <div className="sc-bottom-media">
      {showProgress && (
        <div className="sc-bottom-progress">
          <div className="sc-bottom-progress-fill" style={{ width: `${progressPct}%` }} />
        </div>
      )}

      <div className="sc-bottom-media-inner">
        <div
          className="sc-bottom-art is-clickable"
          role="button"
          tabIndex={0}
          onClick={openMediaTab}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              openMediaTab();
            }
          }}
          title="Open Media view"
        >
          {state?.thumbnail ? (
            <img src={state.thumbnail} alt="" />
          ) : (
            <span>♫</span>
          )}
        </div>

        <div
          className="sc-bottom-info is-clickable"
          role="button"
          tabIndex={0}
          onClick={openMediaTab}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') {
              e.preventDefault();
              openMediaTab();
            }
          }}
          title="Open Media view"
        >
          <div className="sc-bottom-track">
            <span className="sc-bottom-title">
              {state?.hasSession ? state.title || 'UNTITLED' : 'NO MEDIA'}
            </span>
            {state?.hasSession && state.artist && (
              <span className="sc-bottom-artist">{state.artist}</span>
            )}
          </div>
          <div className="sc-bottom-lyric">
            {state?.hasSession
              ? activeLine
                ? activeLine.trans
                  ? `${activeLine.text}  //  ${activeLine.trans}`
                  : activeLine.text
                : state.lyricStatus === 'loading'
                  ? 'SYNCING LYRICS...'
                  : state.album || 'READY'
              : pcConnected
                ? 'SMTC IDLE'
                : 'PC OFFLINE'}
          </div>
        </div>

        <div className="sc-bottom-controls">
          <button
            className="sc-dock-btn"
            disabled={!pcConnected || busy}
            onClick={() => send('prev')}
            aria-label="Previous"
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <rect x="2" y="2" width="2.5" height="12" />
              <polygon points="14,2 5.5,8 14,14" />
            </svg>
          </button>
          <button
            className={`sc-dock-btn ${isPlaying ? 'is-active' : ''}`}
            disabled={!pcConnected || busy}
            onClick={() => send('play_pause')}
            aria-label="Play or Pause"
          >
            {isPlaying ? (
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <rect x="3" y="2" width="3.5" height="12" />
                <rect x="9.5" y="2" width="3.5" height="12" />
              </svg>
            ) : (
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <polygon points="3.5,2 14,8 3.5,14" />
              </svg>
            )}
          </button>
          <button
            className="sc-dock-btn"
            disabled={!pcConnected || busy}
            onClick={() => send('next')}
            aria-label="Next"
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <polygon points="2,2 10.5,8 2,14" />
              <rect x="11.5" y="2" width="2.5" height="12" />
            </svg>
          </button>
        </div>
      </div>
    </div>
  );
};

const mediaSmtcPlugin: WebPlugin<MediaState> = {
  id: 'media-smtc',
  name: 'Media & Lyrics (SMTC)',
  slots: [
    {
      slotId: 'media-smtc:center',
      zone: 'center',
      label: 'MEDIA',
      shortCode: 'MUS',
      defaultEnabled: true,
      Component: MediaCenterView,
    },
    {
      slotId: 'media-smtc:bottom',
      zone: 'bottom',
      label: 'MEDIA BAR',
      shortCode: 'BAR',
      defaultEnabled: true,
      Component: MediaBottomBar,
    },
  ],
};

export default mediaSmtcPlugin;
