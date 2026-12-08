import { useState, useEffect, useMemo } from 'react';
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
  const [slots, setSlots] = useState(null);
  const [error, setError] = useState(null);
  const days = useMemo(() => nextDays(14), []);

  useEffect(() => {
    const controller = new AbortController();
    setSlots(null);
    setError(null);
    api(`/services/${service.id}/slots?date=${date}`, { signal: controller.signal })
      .then((r) => setSlots(r.data))
      .catch((e) => e.name !== 'AbortError' && setError(e.message));
    return () => controller.abort();
  }, [service.id, date, reloadKey]);

  // times that already passed today are noise; booked ones stay visible (struck through) so people see they're gone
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
