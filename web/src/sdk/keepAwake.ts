import { useEffect, useState } from 'react';
import type { KeepAwakeMode } from './types';

export interface KeepAwakeStatus {
  active: boolean;
  note: string;
}

// 2s 16x16 H.264 Baseline yuv420p + silent AAC mono MP4 (2260 bytes).
// Including a silent audio track with muted=false satisfies Chromium/Edge Android's
// VideoWakeLock requirement over plain LAN HTTP (after first user gesture).
const BLANK_MP4_DATA_URI =
  'data:video/mp4;base64,' +
  'AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDEAAAW/bW9vdgAAAGxtdmhkAAAAAAAAAAAAAAAAAAAD6AAAB9AAAQAAAQAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAwAAAll0cmFrAAAAXHRraGQAAAADAAAAAAAAAAAAAAABAAAAAAAAB9AAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAABAAAAAQAAAAAAAkZWR0cwAAABxlbHN0AAAAAAAAAAEAAAfQAAAAAAABAAAAAAHRbWRpYQAAACBtZGhkAAAAAAAAAAAAAAAAAABAAAAAgABVxAAAAAAALWhkbHIAAAAAAAAAAHZpZGUAAAAAAAAAAAAAAABWaWRlb0hhbmRsZXIAAAABfG1pbmYAAAAUdm1oZAAAAAEAAAAAAAAAAAAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1cmwgAAAAAQAAATxzdGJsAAAAuHN0c2QAAAAAAAAAAQAAAKhhdmMxAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAABAAEABIAAAASAAAAAAAAAABFUxhdmM2Mi4xMS4xMDAgbGlieDI2NAAAAAAAAAAAAAAAGP//AAAALmF2Y0MBQsAK/+EAFmdCwArZHsBEAAADAAQAAAMACDxImSABAAVoy4PLIAAAABBwYXNwAAAAAQAAAAEAAAAUYnRydAAAAAAAAApAAAAAAAAAABhzdHRzAAAAAAAAAAEAAAACAABAAAAAABRzdHNzAAAAAAAAAAEAAAABAAAAHHN0c2MAAAAAAAAAAQAAAAEAAAABAAAAAQAAABxzdHN6AAAAAAAAAAAAAAACAAAChgAAAAoAAAAYc3RjbwAAAAAAAAACAAAGBAAACKoAAAKRdHJhawAAAFx0a2hkAAAAAwAAAAAAAAAAAAAAAgAAAAAAAAfQAAAAAAAAAAAAAAABAQAAAAABAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAJGVkdHMAAAAcZWxzdAAAAAAAAAABAAAH0AAABAAAAQAAAAACCW1kaWEAAAAgbWRoZAAAAAAAAAAAAAAAAAAAH0AAAEKAVcQAAAAAAC1oZGxyAAAAAAAAAABzb3VuAAAAAAAAAAAAAAAAU291bmRIYW5kbGVyAAAAAbRtaW5mAAAAEHNtaGQAAAAAAAAAAAAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1cmwgAAAAAQAAAXhzdGJsAAAAfnN0c2QAAAAAAAAAAQAAAG5tcDRhAAAAAAAAAAEAAAAAAAAAAAABABAAAAAAH0AAAAAAADZlc2RzAAAAAAOAgIAlAAIABICAgBdAFQAAAAAAH0AAAAE/BYCAgAUViFblAAaAgIABAgAAABRidHJ0AAAAAAAAH0AAAAE/AAAAIHN0dHMAAAAAAAAAAgAAABAAAAQAAAAAAQAAAoAAAAAoc3RzYwAAAAAAAAACAAAAAQAAAAEAAAABAAAAAgAAAAgAAAABAAAAWHN0c3oAAAAAAAAAAAAAABEAAAAVAAAABAAAAAQAAAAEAAAABAAAAAQAAAAEAAAABAAAAAQAAAAEAAAABAAAAAQAAAAEAAAABAAAAAQAAAAEAAAABAAAABxzdGNvAAAAAAAAAAMAAAXvAAAIigAACLQAAAAac2dwZAEAAAByb2xsAAAAAgAAAAH//wAAABxzYmdwAAAAAHJvbGwAAAABAAAAEQAAAAEAAABhdWR0YQAAAFltZXRhAAAAAAAAACFoZGxyAAAAAAAAAABtZGlyYXBwbAAAAAAAAAAAAAAAACxpbHN0AAAAJKl0b28AAAAcZGF0YQAAAAEAAAAATGF2ZjYyLjMuMTAwAAAACGZyZWUAAALtbWRhdN4CAExhdmM2Mi4xMS4xMDAAAjBADgAAAnAGBf//bNxF6b3m2Ui3lizYINkj7u94MjY0IC0gY29yZSAxNjUgcjMyMjIgYjM1NjA1YSAtIEguMjY0L01QRUctNCBBVkMgY29kZWMgLSBDb3B5bGVmdCAyMDAzLTIwMjUgLSBodHRwOi8vd3d3LnZpZGVvbGFuLm9yZy94MjY0Lmh0bWwgLSBvcHRpb25zOiBjYWJhYz0wIHJlZj0zIGRlYmxvY2s9MTowOjAgYW5hbHlzZT0weDE6MHgxMTEgbWU9aGV4IHN1Ym1lPTcgcHN5PTEgcHN5X3JkPTEuMDA6MC4wMCBtaXhlZF9yZWY9MSBtZV9yYW5nZT0xNiBjaHJvbWFfbWU9MSB0cmVsbGlzPTEgOHg4ZGN0PTAgY3FtPTAgZGVhZHpvbmU9MjEsMTEgZmFzdF9wc2tpcD0xIGNocm9tYV9xcF9vZmZzZXQ9LTIgdGhyZWFkcz0xIGxvb2thaGVhZF90aHJlYWRzPTEgc2xpY2VkX3RocmVhZHM9MCBucj0wIGRlY2ltYXRlPTEgaW50ZXJsYWNlZD0wIGJsdXJheV9jb21wYXQ9MCBjb25zdHJhaW5lZF9pbnRyYT0wIGJmcmFtZXM9MCB3ZWlnaHRwPTAga2V5aW50PTI1MCBrZXlpbnRfbWluPTEgc2NlbmVjdXQ9NDAgaW50cmFfcmVmcmVzaD0wIHJjX2xvb2thaGVhZD00MCByYz1jcmYgbWJ0cmVlPTEgY3JmPTIzLjAgcWNvbXA9MC42MCBxcG1pbj0wIHFwbWF4PTY5IHFwc3RlcD00IGlwX3JhdGlvPTEuNDAgYXE9MToxLjAwAIAAAAAOZYiEBb///w9FAAFPf4ABGCAHARggBwEYIAcBGCAHARggBwEYIAcBGCAHARggBwAAAAZBmjgK+oABGCAHARggBwEYIAcBGCAHARggBwEYIAcBGCAHARggBw==';

export function useKeepAwake(mode: KeepAwakeMode): KeepAwakeStatus {
  const [status, setStatus] = useState<KeepAwakeStatus>(() => ({
    active: false,
    note: mode === 'off' ? 'Off' : 'Initializing...',
  }));

  useEffect(() => {
    if (mode === 'off') {
      setStatus({ active: false, note: 'Off' });
      return;
    }

    let cancelled = false;

    if (mode === 'wakelock') {
      const wl = navigator.wakeLock;
      if (!wl || typeof wl.request !== 'function') {
        setStatus({ active: false, note: 'Unavailable (requires HTTPS / Chrome flag)' });
        return;
      }

      let sentinel: WakeLockSentinel | null = null;

      const acquire = async () => {
        if (cancelled || document.visibilityState !== 'visible') return;
        if (sentinel && !sentinel.released) return;
        try {
          const lock = await wl.request('screen');
          if (cancelled) {
            lock.release().catch(() => {});
            return;
          }
          sentinel = lock;
          setStatus({ active: true, note: 'Wake Lock API active' });
          lock.addEventListener('release', () => {
            if (!cancelled && sentinel === lock) {
              sentinel = null;
              setStatus({ active: false, note: 'Wake Lock released' });
            }
          });
        } catch (err) {
          if (!cancelled) {
            const msg = err instanceof Error ? err.message : 'Wake Lock denied';
            setStatus({ active: false, note: msg });
          }
        }
      };

      const onVis = () => {
        if (document.visibilityState === 'visible') {
          void acquire();
        }
      };
      const onGesture = () => {
        if (!sentinel || sentinel.released) {
          void acquire();
        }
      };

      void acquire();
      document.addEventListener('visibilitychange', onVis);
      window.addEventListener('pointerdown', onGesture, { passive: true });

      return () => {
        cancelled = true;
        document.removeEventListener('visibilitychange', onVis);
        window.removeEventListener('pointerdown', onGesture);
        if (sentinel && !sentinel.released) {
          sentinel.release().catch(() => {});
        }
        sentinel = null;
      };
    }

    // mode === 'video': silent-audio looping 1x1 video (works over LAN HTTP after 1st tap)
    const video = document.createElement('video');
    video.setAttribute('playsinline', '');
    video.setAttribute('webkit-playsinline', '');
    video.setAttribute('loop', '');
    video.muted = false;
    video.loop = true;
    video.playsInline = true;
    video.preload = 'auto';
    video.setAttribute('aria-hidden', 'true');
    video.tabIndex = -1;
    Object.assign(video.style, {
      position: 'fixed',
      left: '0',
      bottom: '0',
      width: '1px',
      height: '1px',
      opacity: '0.001',
      pointerEvents: 'none',
      zIndex: '-1',
    });
    video.src = BLANK_MP4_DATA_URI;
    document.body.appendChild(video);

    const tryPlay = async () => {
      if (cancelled || document.visibilityState !== 'visible') return;
      try {
        await video.play();
        if (!cancelled) {
          setStatus({ active: true, note: 'Silent video loop active (HTTP OK)' });
        }
      } catch {
        if (!cancelled) {
          setStatus({ active: false, note: 'Tap screen once to start video loop' });
        }
      }
    };

    const onGesture = () => {
      if (video.paused) {
        void tryPlay();
      }
    };
    const onVis = () => {
      if (document.visibilityState === 'visible' && video.paused) {
        void tryPlay();
      }
    };

    void tryPlay();
    window.addEventListener('pointerdown', onGesture, { passive: true });
    window.addEventListener('touchend', onGesture, { passive: true });
    window.addEventListener('click', onGesture, { passive: true });
    document.addEventListener('visibilitychange', onVis);

    return () => {
      cancelled = true;
      window.removeEventListener('pointerdown', onGesture);
      window.removeEventListener('touchend', onGesture);
      window.removeEventListener('click', onGesture);
      document.removeEventListener('visibilitychange', onVis);
      video.pause();
      video.removeAttribute('src');
      video.load();
      video.remove();
    };
  }, [mode]);

  return status;
}
