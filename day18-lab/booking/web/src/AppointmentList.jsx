import { useState } from 'react';
import { dateParts, timeRange, dayKey, dayLabel } from './api';
import { Tabs, Stars } from './ui';
import { SlotPicker } from './SlotPicker';

const statusOf = (a) => (a.pending ? ['pending', 'Updating…'] : a.status === 'cancelled' ? ['cancelled', 'Cancelled'] : a.is_upcoming ? ['confirmed', 'Confirmed'] : ['done', 'Completed']);

// One appointment drawn as a ticket: the stub carries the date, the body the details.
// "Add to calendar": a tiny .ics file built in the browser, opens in Google / Apple / Outlook calendar
function downloadIcs(a) {
  const f = (t) => t.replace(/[-: ]/g, '').replace(/^(\d{8})(\d{4})$/, '$1T$200');
  const esc = (t) => String(t ?? '').replace(/[,;\\]/g, '\\$&').replace(/\n/g, '\\n');
  const ics = ['BEGIN:VCALENDAR', 'VERSION:2.0', 'PRODID:-//BookEasy//EN', 'BEGIN:VEVENT', `UID:appointment-${a.id}@bookeasy`,
    `DTSTAMP:${new Date().toISOString().replace(/[-:]|\.\d{3}/g, '')}`, `DTSTART:${f(a.starts_at)}`, `DTEND:${f(a.ends_at)}`,
    `SUMMARY:${esc(a.service?.name)} with ${esc(a.provider)}`, a.notes ? `DESCRIPTION:${esc(a.notes)}` : null, 'END:VEVENT', 'END:VCALENDAR'].filter(Boolean).join('\r\n');
  const url = URL.createObjectURL(new Blob([ics], { type: 'text/calendar' }));
  Object.assign(document.createElement('a'), { href: url, download: `appointment-${a.id}.ics` }).click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function ReviewForm({ onSubmit }) {
  const [rating, setRating] = useState(0);
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  async function submit(e) {
    e.preventDefault();
    if (!rating) return setError('Choose 1 to 5 stars.');
    setBusy(true);
    try { await onSubmit({ rating, review: text.trim() || null }); } catch (err) { setError(err.message); setBusy(false); }
  }
  return (
    <form className="review-form" onSubmit={submit}>
      <strong>How was it?</strong>
      <Stars value={rating} onChange={(n) => { setRating(n); setError(null); }} />
      <input placeholder="Add a short comment (optional)" maxLength="500" value={text} onChange={(e) => setText(e.target.value)} />
      {error && <p className="error" role="alert">{error}</p>}
      <button className="btn btn-primary" disabled={busy}>{busy ? 'Sending…' : 'Send review'}</button>
    </form>
  );
}

export function Ticket({ a, role, onCancel, onReschedule, onReview }) {
  const [rescheduling, setRescheduling] = useState(false);
  const [error, setError] = useState(null);
  const { mon, day, wk } = dateParts(a.starts_at);
  const [tone, label] = statusOf(a);

  async function run(fn) {
    setError(null);
    try { await fn(); setRescheduling(false); } catch (e) { setError(e.errors?.starts_at?.[0] || e.message); }
  }

  return (
    <article className={`ticket ticket-${tone}`}>
      <div className="stub">
        <span className="stub-mon">{mon}</span>
        <span className="stub-day">{day}</span>
        <span className="stub-wk">{wk}</span>
      </div>
      <div className="ticket-body">
        <div className="ticket-top">
          <div>
            <h3>{a.service?.name}</h3>
            <p className="ticket-time">{timeRange(a.starts_at, a.ends_at)}</p>
          </div>
          <span className={`badge badge-${tone}`}>{label}</span>
        </div>
        <div className="chips">
          <span className="chip chip-soft">{role === 'provider' ? `Booked by ${a.customer}` : `With ${a.provider}`}</span>
          {a.service && <span className="chip">{a.service.duration_minutes} min</span>}
          {a.service && <span className="chip">₹{a.service.price}</span>}
        </div>
        {a.notes && <p className="ticket-note"><b>Note:</b> {a.notes}</p>}
        {a.rating && <div className="ticket-review"><Stars value={a.rating} readOnly />{a.review && <span>“{a.review}”</span>}</div>}
        {role === 'customer' && a.can_review && onReview && <ReviewForm onSubmit={(body) => onReview(a.id, body)} />}
        {a.is_upcoming && !a.pending && (
          <div className="ticket-actions">
            <button className="btn" onClick={() => downloadIcs(a)}>Add to calendar</button>
            {role === 'customer' && <button className="btn" onClick={() => setRescheduling(!rescheduling)}>{rescheduling ? 'Keep current time' : 'Reschedule'}</button>}
            <button className="btn btn-danger" onClick={() => confirm('Cancel this appointment?') && run(() => onCancel(a.id))}>Cancel appointment</button>
          </div>
        )}
        {rescheduling && (
          <div className="panel reveal">
            <strong>Choose a new time</strong>
            <SlotPicker service={a.service} onPick={(slot) => run(() => onReschedule(a.id, slot))} />
          </div>
        )}
        {error && <p className="notice bad" role="alert">{error}</p>}
      </div>
    </article>
  );
}

// Tickets grouped under day headings: Today, Tomorrow, Wednesday 9 December ...
function Grouped({ items, render, empty }) {
  if (!items.length) return <div className="empty">{empty}</div>;
  const groups = [];
  items.forEach((a) => {
    let g = groups[groups.length - 1];
    if (!g || g.key !== dayKey(a.starts_at)) groups.push((g = { key: dayKey(a.starts_at), label: dayLabel(a.starts_at), items: [] }));
    g.items.push(a);
  });
  return groups.map((g) => (
    <section key={g.key} className="day-group">
      <h4>{g.label}</h4>
      <div className="list">{g.items.map((a) => <div key={a.id}>{render(a)}</div>)}</div>
    </section>
  ));
}

// Upcoming / History tabs (booking history)
export function AppointmentList({ appointments, role, onCancel, onReschedule, onReview }) {
  const upcoming = appointments.filter((a) => a.is_upcoming).sort((x, y) => x.starts_at.localeCompare(y.starts_at));
  const history = appointments.filter((a) => !a.is_upcoming);
  const render = (a) => <Ticket a={a} role={role} onCancel={onCancel} onReschedule={onReschedule} onReview={onReview} />;
  const emptyUpcoming = role === 'customer' ? 'Nothing booked yet. Go to Book a service to pick a time.' : 'No upcoming appointments. Make sure your availability is set so customers can book.';

  return (
    <Tabs defaultValue="upcoming">
      <Tabs.List variant="line">
        <Tabs.Tab value="upcoming">Upcoming <span className="count-pill">{upcoming.length}</span></Tabs.Tab>
        <Tabs.Tab value="history">History <span className="count-pill">{history.length}</span></Tabs.Tab>
      </Tabs.List>
      <Tabs.Panel value="upcoming"><Grouped items={upcoming} render={render} empty={emptyUpcoming} /></Tabs.Panel>
      <Tabs.Panel value="history"><Grouped items={history} render={render} empty="Past and cancelled appointments will show up here." /></Tabs.Panel>
    </Tabs>
  );
}
