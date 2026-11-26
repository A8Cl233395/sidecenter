import { useCallback, useEffect, useRef, useState } from 'react';
import type { NotificationItem } from './types';

interface WireMessage {
  type: string;
  requestId?: string;
  plugin?: string;
  action?: string;
  payload?: unknown;
  ok?: boolean;
  error?: string;
  ts?: number;
}

interface StateSnapshot {
  pcConnected: boolean;
  states: Record<string, unknown>;
}

interface PendingReq {
  resolve: (v: unknown) => void;
  reject: (err: Error) => void;
  timer: number;
}

const MAX_NOTIFICATIONS = 5;

export function useSideCenter() {
  const [hubConnected, setHubConnected] = useState(false);
  const [pcConnected, setPcConnected] = useState(false);
  const [states, setStates] = useState<Record<string, unknown>>({});
  const [notifications, setNotifications] = useState<NotificationItem[]>([]);

  const wsRef = useRef<WebSocket | null>(null);
  const pendingRef = useRef<Map<string, PendingReq>>(new Map());
  const seqRef = useRef(0);

  const dismissNotification = useCallback((id: string) => {
    setNotifications((prev) => prev.filter((n) => n.id !== id));
  }, []);

  useEffect(() => {
    let closed = false;
    let retryTimer: number | undefined;

    const connect = () => {
      if (closed) return;
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const token = new URLSearchParams(window.location.search).get('token');
      const qs = token ? `?token=${encodeURIComponent(token)}` : '';
      const ws = new WebSocket(`${proto}//${window.location.host}/ws/display${qs}`);
      wsRef.current = ws;

      ws.onopen = () => {
        setHubConnected(true);
      };

      ws.onmessage = (ev) => {
        try {
          const msg: WireMessage = JSON.parse(ev.data);
          switch (msg.type) {
            case 'state_snapshot': {
              const snap = msg.payload as StateSnapshot;
              setPcConnected(Boolean(snap?.pcConnected));
              setStates(snap?.states || {});
              break;
            }
            case 'state_update': {
              if (msg.plugin) {
                setStates((prev) => ({ ...prev, [msg.plugin!]: msg.payload }));
              }
              break;
            }
            case 'pc_status': {
              const st = msg.payload as { connected: boolean };
              setPcConnected(Boolean(st?.connected));
              break;
            }
            case 'notify': {
              const item = msg.payload as NotificationItem | undefined;
              if (!item || !item.id) break;
              setNotifications((prev) => {
                const next = [item, ...prev.filter((n) => n.id !== item.id)];
                return next.slice(0, MAX_NOTIFICATIONS);
              });
              break;
            }
            case 'notify_dismiss': {
              const d = msg.payload as { id?: string } | undefined;
              if (d?.id) {
                setNotifications((prev) => prev.filter((n) => n.id !== d.id));
              }
              break;
            }
            case 'action_result': {
              if (!msg.requestId) break;
              const p = pendingRef.current.get(msg.requestId);
              if (!p) break;
              window.clearTimeout(p.timer);
              pendingRef.current.delete(msg.requestId);
              if (msg.ok) {
                p.resolve(msg.payload);
              } else {
                p.reject(new Error(msg.error || 'Action failed'));
              }
              break;
            }
          }
        } catch {
          // ignore malformed messages
        }
      };

      ws.onclose = () => {
        setHubConnected(false);
        wsRef.current = null;
        if (!closed) {
          retryTimer = window.setTimeout(connect, 1500);
        }
      };

      ws.onerror = () => {
        ws.close();
      };
    };

    connect();
    return () => {
      closed = true;
      if (retryTimer) window.clearTimeout(retryTimer);
      wsRef.current?.close();
      for (const [, p] of pendingRef.current) {
        window.clearTimeout(p.timer);
        p.reject(new Error('Disconnected'));
      }
      pendingRef.current.clear();
    };
  }, []);

  const invokeAction = useCallback((plugin: string, action: string, payload?: unknown): Promise<unknown> => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      return Promise.reject(new Error('Not connected to Hub'));
    }
    const requestId = `web-${++seqRef.current}`;
    return new Promise((resolve, reject) => {
      const timer = window.setTimeout(() => {
        pendingRef.current.delete(requestId);
        reject(new Error('Action timed out'));
      }, 10000);
      pendingRef.current.set(requestId, { resolve, reject, timer });
      ws.send(
        JSON.stringify({
          type: 'action_request',
          requestId,
          plugin,
          action,
          payload,
          ts: Date.now(),
        })
      );
    });
  }, []);

  return { hubConnected, pcConnected, states, notifications, dismissNotification, invokeAction };
}
