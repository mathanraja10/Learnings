import { useState, useEffect, useMemo } from 'react';
import { useChannelEvent } from './realtime';
import { api, today, nextDays, monthYear, time12 } from './api';

const GROUPS = [
  ['Morning', (h) => h < 12],
  ['Afternoon', (h) => h >= 12 && h < 17],
  ['Evening', (h) => h >= 17],
];

// 14-day strip + free times grouped by part of day, for one service.
// `reloadKey` changes after a booking so the times refetch; `taken` hides slots being booked right now.
export function SlotPicker({ service, onPick, reloadKey = 0, taken = [] }) {
  const [date, setDate] = useState(today());
  const [loaded, setLoaded] = useState(null);   // { key, list }: times plus the day they belong to

  const [error, setError] = useState(null);
  const [liveKey, setLiveKey] = useState(0);
  const [flash, setFlash] = useState(false);
  const days = useMemo(() => nextDays(14), []);

  // someone else booked or cancelled this service on the day I'm looking at -> refetch, no refresh needed
  useChannelEvent(`service.${service.id}`, 'slots.changed', ({ dates }) => {
    if (dates.includes(date)) { setLiveKey((k) => k + 1); setFlash(true); setTimeout(() => setFlash(false), 1800); }
  });

  useEffect(() => {
    const controller = new AbortController();
    setError(null);
    api(`/services/${service.id}/slots?date=${date}`, { signal: controller.signal })
      .then((r) => setLoaded({ key: `${service.id}|${date}`, list: r.data }))
      .catch((e) => e.name !== 'AbortError' && setError(e.message));
    return () => controller.abort();
  }, [service.id, date, reloadKey, liveKey]);

  // times that already passed today are noise; booked ones stay visible (struck through) so people see they're gone
  const slots = loaded?.key === `${service.id}|${date}` ? loaded.list : null;   // switching day shows 'Loading', a live refetch keeps the old list until new arrives
  const nowStr = new Date().toLocaleString('sv').slice(0, 16); // "YYYY-MM-DD HH:mm" in local time
  const visible = slots ? slots.filter((s) => s.available || s.starts_at > nowStr) : null;
  const free = visible ? visible.filter((s) => s.available && !taken.includes(s.starts_at)).length : 0;

  return (
    <div className="picker">
      <div className="picker-head">
        <strong>{monthYear(date)}</strong>
        <label className="other-date">Other date
          <input type="date" value={date} min={today()} onChange={(e) => e.target.value && setDate(e.target.value)} />
        </label>
      </div>

      <div className="days" role="listbox" aria-label="Choose a day">
        {days.map((d) => (
          <button key={d.iso} role="option" aria-selected={d.iso === date} className={d.iso === date ? 'day-chip on' : 'day-chip'} onClick={() => setDate(d.iso)}>
            <span>{d.wk}</span><b>{d.day}</b>
          </button>
        ))}
      </div>

      {flash && <p className="live-note">Times just updated</p>}
      {error && <p className="error">{error}</p>}
      {slots === null && !error && <p className="muted">Loading times…</p>}
      {visible && visible.length === 0 && <p className="muted">No working hours this day. Try another date.</p>}
      {visible && visible.length > 0 && (
        <>
          <p className="muted small">{free ? `${free} open ${free === 1 ? 'time' : 'times'}` : 'Fully booked. Try another day.'}</p>
          {GROUPS.map(([label, test]) => {
            const group = visible.filter((s) => test(Number(s.starts_at.slice(11, 13))));
            return group.length === 0 ? null : (
              <div key={label} className="slot-group">
                <h4>{label}</h4>
                <div className="slots">
                  {group.map((s) => (
                    <button key={s.starts_at} className="slot" disabled={!s.available || taken.includes(s.starts_at)} onClick={() => onPick(s)}>
                      {time12(s.starts_at)}
                    </button>
                  ))}
                </div>
              </div>
            );
          })}
        </>
      )}
    </div>
  );
}
