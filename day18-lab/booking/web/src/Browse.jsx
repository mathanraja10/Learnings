import { useState, useEffect } from 'react';
import { api, fmtDateTime } from './api';
import { DataList, ServiceChips, ServiceVisual, Pager, useDebounced } from './ui';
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
  const [result, setResult] = useState(null);   // { data, meta } — meta comes from Laravel's paginator
  const [error, setError] = useState(null);
  const [loading, setLoading] = useState(false);
  const [openId, setOpenId] = useState(null);
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState('');
  const term = useDebounced(search.trim());       // wait for a pause in typing before calling the API

  useEffect(() => { setPage(1); }, [term]);

  useEffect(() => {
    const controller = new AbortController();      // a slow older response must not overwrite a newer one
    setLoading(true);
    api(`/services?per_page=5&page=${page}&search=${encodeURIComponent(term)}`, { signal: controller.signal })
      .then((r) => { setResult(r); setError(null); setLoading(false); })
      .catch((e) => { if (e.name !== 'AbortError') { setError(e.message); setLoading(false); } });
    return () => controller.abort();
  }, [page, term]);

  if (error) return <p className="notice bad">{error}</p>;
  if (!result) return <p className="muted">Loading services…</p>;

  return (
    <div className={loading ? 'stack is-loading' : 'stack'}>
      <input className="search" type="search" placeholder="Search services" aria-label="Search services" value={search} onChange={(e) => setSearch(e.target.value)} />
      <ServiceList services={result.data} openId={openId} setOpenId={setOpenId} onBook={onBook} term={term} />
      <Pager meta={result.meta} busy={loading} onPage={(p) => { setOpenId(null); setPage(p); }} />
    </div>
  );
}

function ServiceList({ services, openId, setOpenId, onBook, term }) {
  return (
    <DataList
      items={services}
      empty={term ? `No services match "${term}".` : 'No services are open for booking yet. Check back soon.'}
      renderItem={(s) => (
        <article className={`svc ${openId === s.id ? 'open' : ''}`}>
          <div className="svc-row">
            <ServiceVisual service={s} />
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
