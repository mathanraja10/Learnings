import { useState, useEffect, useCallback, useRef } from 'react';
import { api } from './api';
import { useAuth } from './AuthContext';
import { BellIcon } from './ui';

// Bell with unread count. Polls every 30s, so reminders produced by the Laravel scheduler show up.
export function Notifications() {
  const { token } = useAuth();
  const [items, setItems] = useState([]);
  const [open, setOpen] = useState(false);
  const box = useRef();

  const load = useCallback(() => api('/notifications', { token }).then((r) => setItems(r.data)).catch(() => {}), [token]);

  useEffect(() => {
    load();
    const t = setInterval(load, 30000);
    return () => clearInterval(t);
  }, [load]);

  // close on outside click / Escape
  useEffect(() => {
    if (!open) return;
    const onDown = (e) => !box.current?.contains(e.target) && setOpen(false);
    const onKey = (e) => e.key === 'Escape' && setOpen(false);
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey); };
  }, [open]);

  const unread = items.filter((n) => !n.read).length;

  async function toggle() {
    setOpen(!open);
    if (!open && unread) {
      await api('/notifications/read', { method: 'POST', token });
      setTimeout(load, 2000); // keep the "unread" highlight visible briefly, then refresh
    }
  }

  return (
    <div className="bell" ref={box}>
      <button className="icon-btn" onClick={toggle} aria-label={unread ? `Notifications, ${unread} unread` : 'Notifications'} aria-expanded={open}>
        <BellIcon />{unread > 0 && <b className="dot">{unread}</b>}
      </button>
      {open && (
        <div className="dropdown reveal">
          <h4>Notifications</h4>
          {items.length === 0 ? <p className="muted small">Booking confirmations and reminders will appear here.</p> : items.map((n) => (
            <div key={n.id} className={`note note-${n.kind} ${n.read ? '' : 'unread'}`}>
              <span>{n.message}</span><small className="muted">{n.created_at}</small>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
