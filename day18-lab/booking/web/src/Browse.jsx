import { useState, useEffect } from 'react';
import { api, fmtDateTime } from './api';
import { DataList, ServiceChips, ServiceCover, Pager, useDebounced, Drawer } from './ui';
import { Icon } from './icons';
import { SlotPicker } from './SlotPicker';

// Booking lives in a slide-over so the service grid keeps its place behind it.
function BookingDrawer({ service, onBook, onClose }) {
  const [message, setMessage] = useState(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [taken, setTaken] = useState([]);
  const [notes, setNotes] = useState('');

  async function pick(slot) {
    setMessage(null);
    setTaken((t) => [...t, slot.starts_at]);            // slot disappears instantly (optimistic)
    try {
      await onBook(service, slot, notes.trim());
      setNotes('');
      setMessage({ ok: true, text: `You're booked for ${fmtDateTime(slot.starts_at)}.` });
    } catch (err) {
      setMessage({ ok: false, text: err.errors?.starts_at?.[0] || err.message });
    } finally {
      setTaken((t) => t.filter((x) => x !== slot.starts_at));
      setReloadKey((k) => k + 1);                        // refetch real availability
    }
  }

  return (
    <>
      <header className="drawer-head">
        <div className="drawer-cover"><ServiceCover service={service} /></div>
        <div>
          <h3>{service.name}</h3>
          <p className="muted">{service.description}</p>
          <ServiceChips service={service} />
        </div>
      </header>
      <div className="drawer-body">
        <label className="notes-field">
          <span>Note for the provider <span className="muted">(optional)</span></span>
          <textarea rows="2" maxLength="300" placeholder="Anything they should know before you arrive" value={notes} onChange={(e) => setNotes(e.target.value)} />
        </label>
        <SlotPicker service={service} onPick={pick} reloadKey={reloadKey} taken={taken} />
      </div>
      {message && (
        <footer className={message.ok ? 'drawer-foot ok' : 'drawer-foot bad'}>
          <p className={message.ok ? 'notice ok' : 'notice bad'} role="status">{message.text}</p>
          {message.ok && <a className="btn btn-primary" href="#/appointments" onClick={onClose}>View my appointments</a>}
        </footer>
      )}
    </>
  );
}

export function Browse({ onBook }) {
  const [result, setResult] = useState(null);   // { data, meta } — meta comes from Laravel's paginator
  const [error, setError] = useState(null);
  const [loading, setLoading] = useState(false);
  const [open, setOpen] = useState(null);       // the service being booked
  const [page, setPage] = useState(1);
  const [search, setSearch] = useState('');
  const term = useDebounced(search.trim());     // wait for a pause in typing before calling the API

  useEffect(() => { setPage(1); }, [term]);

  useEffect(() => {
    const controller = new AbortController();    // a slow older response must not overwrite a newer one
    setLoading(true);
    api(`/services?per_page=6&page=${page}&search=${encodeURIComponent(term)}`, { signal: controller.signal })
      .then((r) => { setResult(r); setError(null); setLoading(false); })
      .catch((e) => { if (e.name !== 'AbortError') { setError(e.message); setLoading(false); } });
    return () => controller.abort();
  }, [page, term]);

  if (error) return <p className="notice bad">{error}</p>;

  return (
    <div className={loading && result ? 'stack is-loading' : 'stack'}>
      <label className="searchbox">
        <Icon name="search" size={18} />
        <input className="search" type="search" placeholder="Search services" aria-label="Search services" value={search} onChange={(e) => setSearch(e.target.value)} />
      </label>

      {!result ? (
        <div className="svc-grid" aria-busy="true" aria-label="Loading services"><div className="skeleton tall" /><div className="skeleton tall" /><div className="skeleton tall" /></div>
      ) : (
        <>
          <DataList grid items={result.data} empty={term ? `No services match "${term}".` : 'No services are open for booking yet. Check back soon.'}
            renderItem={(s) => (
              <article className="svc svc-card">
                <ServiceCover service={s} />
                <div className="svc-card-body">
                  <h3>{s.name}</h3>
                  {s.description && <p className="muted clamp">{s.description}</p>}
                  <ServiceChips service={s} />
                  <button className="btn btn-primary" onClick={() => setOpen(s)}>Book</button>
                </div>
              </article>
            )} />
          <Pager meta={result.meta} busy={loading} onPage={(p) => setPage(p)} />
        </>
      )}

      <Drawer open={!!open} onClose={() => setOpen(null)} title={open ? `Book ${open.name}` : ''}>
        {open && <BookingDrawer service={open} onBook={onBook} onClose={() => setOpen(null)} />}
      </Drawer>
    </div>
  );
}
