import React, { useEffect, useMemo, useRef, useState } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';
import { Badge, Bar, Btn, EmptyState, IconBtn, useAction, ViewHeader } from '../../../web/src/ui';
import './style.css';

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
  const prevAct = useAction();
  const playAct = useAction();
  const nextAct = useAction();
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

  if (!state?.hasSession) {
    return (
      <EmptyState
        kicker="MEDIA"
        title="No active playback"
        hint={pcConnected ? 'Start playing audio on your PC to sync.' : 'PC is offline. Playback will sync when connected.'}
      />
    );
  }

  return (
    <div className="sc-media-center">
      <ViewHeader
        kicker="MEDIA"
        badge={<Badge tone={isPlaying ? 'live' : 'idle'}>{isPlaying ? 'Playing' : 'Paused'}</Badge>}
      />

      <div className="sc-media-top">
        <div className="sc-media-cover">
          {state.thumbnail ? (
            <img src={state.thumbnail} alt="Album art" />
          ) : (
            <div className="sc-media-cover-fallback">AUDIO</div>
          )}
        </div>

        <div className="sc-media-detail">
          <div>
            <div className="sc-media-title" title={state.title}>
              {state.title || 'Untitled Track'}
            </div>
            <div className="sc-media-artist" title={state.artist}>
              {state.artist || 'Unknown Artist'}
              {state.album ? ` · ${state.album}` : ''}
            </div>
          </div>

          <div>
            <Bar value={progressPct} />
            <div className="sc-media-time">
              <span>{formatTime(livePos)}</span>
              <span>{duration > 0 ? formatTime(duration) : '--:--'}</span>
            </div>
          </div>
        </div>
      </div>

      <div className="sc-media-lyrics" ref={stageRef}>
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
            {state.lyricStatus === 'loading' ? 'Syncing lyrics…' : 'No synced lyrics'}
          </div>
        )}
      </div>

      <div className="sc-media-actions">
        <Btn
          icon="prev"
          disabled={!pcConnected}
          pending={prevAct.pending}
          result={prevAct.result}
          onClick={() => void prevAct.run(() => invoke('prev'))}
        >
          Prev
        </Btn>
        <Btn
          variant="primary"
          icon={isPlaying ? 'pause' : 'play'}
          disabled={!pcConnected}
          pending={playAct.pending}
          result={playAct.result}
          onClick={() => void playAct.run(() => invoke('play_pause'))}
        >
          {isPlaying ? 'Pause' : 'Play'}
        </Btn>
        <Btn
          icon="next"
          disabled={!pcConnected}
          pending={nextAct.pending}
          result={nextAct.result}
          onClick={() => void nextAct.run(() => invoke('next'))}
        >
          Next
        </Btn>
      </div>
    </div>
  );
};

/** Bottom Bar: Glanceable Song Title + Live Lyric + Instant Transport */
const MediaBottomBar: React.FC<WidgetProps<MediaState>> = ({ state, invoke, navigate, pcConnected }) => {
  const prevAct = useAction();
  const playAct = useAction();
  const nextAct = useAction();
  const { duration, isPlaying, progressPct, activeLine } = useLiveMedia(state);
  const showProgress = Boolean(state?.hasSession) && duration > 0 && progressPct > 0;

  const openMediaTab = () => navigate('media-smtc:center');

  return (
    <div className="sc-bottom-media">
      {showProgress && (
        <div className="sc-bottom-progress">
          <Bar value={progressPct} thin />
        </div>
      )}

      <div className="sc-bottom-media-inner">
        <button
          type="button"
          className="sc-bottom-art"
          onClick={openMediaTab}
          title="Open Media view"
          aria-label="Open Media view"
        >
          {state?.thumbnail ? <img src={state.thumbnail} alt="" /> : <span>♫</span>}
        </button>

        <button
          type="button"
          className="sc-bottom-info"
          onClick={openMediaTab}
          title="Open Media view"
        >
          <div className="sc-bottom-track">
            <span className="sc-bottom-title">
              {state?.hasSession ? state.title || 'Untitled Track' : 'No Media'}
            </span>
            {state?.hasSession && state.artist && (
              <span className="sc-bottom-artist">{state.artist}</span>
            )}
          </div>
          <div className="sc-bottom-lyric">
            {state?.hasSession
              ? activeLine
                ? activeLine.trans
                  ? `${activeLine.text} / ${activeLine.trans}`
                  : activeLine.text
                : state.lyricStatus === 'loading'
                  ? 'Syncing lyrics…'
                  : state.album || 'Ready'
              : pcConnected
                ? 'Waiting for playback'
                : 'PC offline'}
          </div>
        </button>

        <div className="sc-bottom-controls">
          <IconBtn
            fill
            icon="prev"
            label="Previous"
            disabled={!pcConnected}
            pending={prevAct.pending}
            result={prevAct.result}
            onClick={() => void prevAct.run(() => invoke('prev'))}
          />
          <IconBtn
            fill
            icon={isPlaying ? 'pause' : 'play'}
            label={isPlaying ? 'Pause' : 'Play'}
            active={isPlaying}
            disabled={!pcConnected}
            pending={playAct.pending}
            result={playAct.result}
            onClick={() => void playAct.run(() => invoke('play_pause'))}
          />
          <IconBtn
            fill
            icon="next"
            label="Next"
            disabled={!pcConnected}
            pending={nextAct.pending}
            result={nextAct.result}
            onClick={() => void nextAct.run(() => invoke('next'))}
          />
        </div>
      </div>
    </div>
  );
};

const mediaSmtcPlugin: WebPlugin<MediaState> = {
  id: 'media-smtc',
  name: 'Media & Lyrics',
  slots: [
    {
      slotId: 'media-smtc:center',
      zone: 'center',
      label: 'MEDIA',
      shortCode: 'MUS',
      icon: 'music',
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
