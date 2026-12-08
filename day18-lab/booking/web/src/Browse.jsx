import { useState, useEffect } from 'react';
import { api, fmtDateTime } from './api';
import { DataList, ServiceChips, tintOf } from './ui';
import { SlotPicker } from './SlotPicker';

function BookingPanel({ service, onBook, onClose }) {
  const [message, setMessage] = useState(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [taken, setTaken] = useState([]);

  async function pick(slot) {
    setMessage(null);
    setTaken((t) => [...t, slot.starts_at]);            // slot disappears instantly (optimistic)
    try {
      await onBook(service, slot);
      setMessage({ ok: true, text: `You're booked for ${fmtDateTime(slot.starts_at)}. Find it under My appointments.` });
    } catch (err) {
      setMessage({ ok: false, text: err.errors?.starts_at?.[0] || err.message });
    } finally {
      setTaken((t) => t.filter((x) => x !== slot.starts_at));
      setReloadKey((k) => k + 1);                        // refetch real availability
    }
  }

  return (
    <div className="panel reveal">
      <div className="panel-head"><strong>Choose a time for {service.name}</strong><button className="link" onClick={onClose}>Close</button></div>
      <SlotPicker service={service} onPick={pick} reloadKey={reloadKey} taken={taken} />
      {message && <p className={message.ok ? 'notice ok' : 'notice bad'} role="status">{message.text}</p>}
    </div>
  );
}

export function Browse({ onBook }) {
  const [services, setServices] = useState(null);
  const [error, setError] = useState(null);
  const [openId, setOpenId] = useState(null);

  useEffect(() => {
    api('/services').then((r) => setServices(r.data)).catch((e) => setError(e.message));
  }, []);

  if (error) return <p className="notice bad">{error}</p>;
  if (!services) return <p className="muted">Loading services…</p>;

  return (
    <DataList
      items={services}
      empty="No services are open for booking yet. Check back soon."
      renderItem={(s) => (
        <article className={`svc ${openId === s.id ? 'open' : ''}`}>
          <div className="svc-row">
            <div className={`svc-icon tint-${tintOf(s.name)}`} aria-hidden="true">{s.name[0]}</div>
            <div className="svc-main">
              <h3>{s.name}</h3>
              {s.description && <p className="muted">{s.description}</p>}
              <ServiceChips service={s} />
            </div>
            <button className={openId === s.id ? 'btn' : 'btn btn-primary'} onClick={() => setOpenId(openId === s.id ? null : s.id)}>
              {openId === s.id ? 'Hide times' : 'Book'}
            </button>
          </div>
          {openId === s.id && <BookingPanel service={s} onBook={onBook} onClose={() => setOpenId(null)} />}
        </article>
      )}
    />
  );
}
