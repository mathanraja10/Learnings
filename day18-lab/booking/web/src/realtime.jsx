import { createContext, useContext, useEffect, useMemo, useRef, useState, useCallback } from 'react';
import Echo from 'laravel-echo';
import Pusher from 'pusher-js';
import { useAuth } from './AuthContext';

window.Pusher = Pusher; // Echo looks for it on window

const API = import.meta.env.VITE_API_URL ?? '';
const env = import.meta.env;

// One WebSocket per logged-in user. Private channels are authorised by Laravel with the same bearer token.
function connect(token) {
  const secure = (env.VITE_REVERB_SCHEME ?? location.protocol.replace(':', '')) === 'https';
  return new Echo({
    broadcaster: 'reverb',
    key: env.VITE_REVERB_KEY ?? 'booking-local-key',
    wsHost: env.VITE_REVERB_HOST ?? location.hostname,
    wsPort: Number(env.VITE_REVERB_PORT ?? (location.port || 80)),
    wssPort: Number(env.VITE_REVERB_PORT ?? (location.port || 443)),
    forceTLS: secure,
    enabledTransports: ['ws', 'wss'],
    authEndpoint: `${API}/api/broadcasting/auth`,
    auth: { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' } },
  });
}

const Ctx = createContext({ echo: null, status: 'offline', toast: () => {} });

export function RealtimeProvider({ children }) {
  const { token } = useAuth();
  const [echo, setEcho] = useState(null);
  const [status, setStatus] = useState('connecting');
  const [toasts, setToasts] = useState([]);

  useEffect(() => {
    if (!token) { setEcho(null); return; }
    const instance = connect(token);
    const conn = instance.connector.pusher.connection;
    // "Connecting" for a few seconds, then say plainly that live updates are paused (the app still works, just on refresh/polling)
    let giveUp;
    const onState = ({ current }) => {
      clearTimeout(giveUp);
      if (current === 'connected') return setStatus('live');
      setStatus('connecting');
      giveUp = setTimeout(() => setStatus('offline'), 4000);
    };
    conn.bind('state_change', onState);
    onState({ current: 'connecting' });
    setEcho(instance);
    return () => { clearTimeout(giveUp); conn.unbind('state_change', onState); instance.disconnect(); setEcho(null); };
  }, [token]);

  const toast = useCallback((text, tone = 'info') => {
    const id = Math.random().toString(36).slice(2);
    setToasts((t) => [...t.slice(-3), { id, text, tone }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 5000);
  }, []);

  const value = useMemo(() => ({ echo, status, toast }), [echo, status, toast]);

  return (
    <Ctx value={value}>
      {children}
      <div className="toasts" aria-live="polite" aria-atomic="false">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.tone}`} role="status">
            <span>{t.text}</span>
            <button aria-label="Dismiss" onClick={() => setToasts((l) => l.filter((x) => x.id !== t.id))}>×</button>
          </div>
        ))}
      </div>
    </Ctx>
  );
}

export const useRealtime = () => useContext(Ctx);

// Subscribe to one event on one channel for as long as the component is mounted.
// `channel` is like 'service.4' (public) or 'App.Models.User.7' (private, set priv=true).
export function useChannelEvent(channel, event, handler, { priv = false } = {}) {
  const { echo } = useRealtime();
  const latest = useRef(handler);
  useEffect(() => { latest.current = handler; });  // always call the newest handler without re-subscribing

  useEffect(() => {
    if (!echo || !channel) return;
    const ch = priv ? echo.private(channel) : echo.channel(channel);
    const fn = (payload) => latest.current(payload);
    ch.listen(`.${event}`, fn);                   // leading dot = our own broadcastAs() name
    return () => { ch.stopListening(`.${event}`, fn); echo.leave(channel); };
  }, [echo, channel, event, priv]);
}

// "Live" pill in the header
export function LiveStatus() {
  const { status } = useRealtime();
  const label = status === 'live' ? 'Live' : status === 'connecting' ? 'Connecting…' : 'Updates paused';
  return <span className={`live live-${status}`} title={status === 'live' ? 'Changes appear instantly' : 'Live updates are not connected. The app still works; new changes show after a refresh.'}><i />{label}</span>;
}
