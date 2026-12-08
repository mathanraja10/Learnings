import { useState, useEffect } from 'react';
import { api } from './api';
import { useAuth } from './AuthContext';

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const ORDER = [1, 2, 3, 4, 5, 6, 0]; // week starts on Monday

// Weekly working hours. Each day can have several windows (e.g. 9-1 and 2-5).
export function AvailabilityEditor() {
  const { token } = useAuth();
  const [slots, setSlots] = useState(null);
  const [status, setStatus] = useState(null);

  useEffect(() => {
    api('/availability', { token }).then((r) => setSlots(r.data));
  }, [token]);

  if (!slots) return <p className="muted">Loading…</p>;

  const update = (i, patch) => { setSlots((s) => s.map((x, j) => (j === i ? { ...x, ...patch } : x))); setStatus(null); };
  const invalid = (s) => !s.start_time || !s.end_time || s.end_time <= s.start_time;
  const hasErrors = slots.some(invalid);

  async function save() {
    setStatus({ text: 'Saving…' });
    try {
      const r = await api('/availability', { method: 'PUT', token, body: { slots } });
      setSlots(r.data);
      setStatus({ ok: true, text: 'Availability saved.' });
    } catch (e) {
      setStatus({ text: e.message });
    }
  }

  return (
    <div className="form-card">
      <div>
        <h3>Weekly availability</h3>
        <p className="muted">Customers can only book inside these hours.</p>
      </div>
      <div className="week">
        {ORDER.map((day) => {
          const windows = slots.map((s, i) => [s, i]).filter(([s]) => s.day_of_week === day);
          return (
            <div key={day} className="day-row">
              <strong>{DAYS[day]}</strong>
              <div className="windows">
                {windows.length === 0 && <span className="muted">Closed</span>}
                {windows.map(([s, i]) => (
                  <div key={i} className="window">
                    <input type="time" aria-label={`${DAYS[day]} opens`} value={s.start_time} onChange={(e) => update(i, { start_time: e.target.value })} />
                    <span className="muted">to</span>
                    <input type="time" aria-label={`${DAYS[day]} closes`} value={s.end_time} onChange={(e) => update(i, { end_time: e.target.value })} aria-invalid={invalid(s)} />
                    <button className="link" onClick={() => { setSlots((all) => all.filter((_, j) => j !== i)); setStatus(null); }}>Remove</button>
                    {invalid(s) && <span className="error">Closing time must be after opening.</span>}
                  </div>
                ))}
                <button className="link" onClick={() => { setSlots((s) => [...s, { day_of_week: day, start_time: '09:00', end_time: '17:00' }]); setStatus(null); }}>
                  {windows.length ? 'Add more hours' : 'Add hours'}
                </button>
              </div>
            </div>
          );
        })}
      </div>
      <div className="save-bar">
        <button className="btn btn-primary" onClick={save} disabled={hasErrors}>Save availability</button>
        {status && <span className={status.ok ? 'ok-text' : 'muted'} role="status">{status.text}</span>}
      </div>
    </div>
  );
}
