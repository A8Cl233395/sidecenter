import React, { useEffect, useRef } from 'react';
import type { WebPlugin, WidgetProps } from '../../../web/src/sdk/types';

interface WinNotifyState {
  suppressEnabled?: boolean;
  suppressed?: boolean;
  requirePresence?: boolean;
  lastError?: string;
}

const WinNotifySuppressBackground: React.FC<WidgetProps<WinNotifyState>> = ({
  pcConnected,
  hubConnected,
  invoke,
}) => {
  const invokeRef = useRef(invoke);
  invokeRef.current = invoke;

  useEffect(() => {
    if (!hubConnected || !pcConnected) return;
    invokeRef.current('set_suppress', { enabled: true, requirePresence: false }).catch(() => {});
  }, [hubConnected, pcConnected]);

  useEffect(() => {
    return () => {
      invokeRef.current('set_suppress', { enabled: false }).catch(() => {});
    };
  }, []);

  return null;
};

const winNotifyPlugin: WebPlugin<WinNotifyState> = {
  id: 'win-notify',
  name: 'Windows Notify',
  background: {
    label: 'MUTE PC TOASTS',
    description: 'Silence Windows toast banners via Focus Assist while display is online',
    defaultEnabled: false,
    Component: WinNotifySuppressBackground,
  },
  slots: [],
};

export default winNotifyPlugin;
