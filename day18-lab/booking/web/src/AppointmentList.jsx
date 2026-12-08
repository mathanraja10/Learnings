import { useState } from 'react';
import { dateParts, timeRange, dayKey, dayLabel } from './api';
import { Tabs } from './ui';
import { SlotPicker } from './SlotPicker';

const statusOf = (a) => (a.pending ? ['pending', 'Updating…'] : a.status === 'cancelled' ? ['cancelled', 'Cancelled'] : a.is_upcoming ? ['confirmed', 'Confirmed'] : ['done', 'Completed']);

// One appointment drawn as a ticket: the stub carries the date, the body the details.
export function Ticket({ a, role, onCancel, onReschedule }) {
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
        {a.is_upcoming && !a.pending && (
          <div className="ticket-actions">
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
export function AppointmentList({ appointments, role, onCancel, onReschedule }) {
  const upcoming = appointments.filter((a) => a.is_upcoming).sort((x, y) => x.starts_at.localeCompare(y.starts_at));
  const history = appointments.filter((a) => !a.is_upcoming);
  const render = (a) => <Ticket a={a} role={role} onCancel={onCancel} onReschedule={onReschedule} />;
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
