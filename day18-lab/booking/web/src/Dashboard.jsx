import { time12, dayKey, today, until, dateParts, timeRange } from './api';
import { Icon } from './icons';

export function StatCard({ icon, value, label, tone = 'teal' }) {
  return (
    <div className={`statcard tone-${tone}`}>
      <span className="statcard-icon"><Icon name={icon} /></span>
      <b>{value}</b>
      <span>{label}</span>
    </div>
  );
}

// Today as a vertical timeline with a "now" marker between what's done and what's next.
export function TodayTimeline({ appointments }) {
  const now = new Date().toLocaleString('sv').slice(0, 16);
  const rows = appointments.filter((a) => dayKey(a.starts_at) === today() && a.status === 'booked').sort((x, y) => x.starts_at.localeCompare(y.starts_at));
  const nowAt = rows.findIndex((a) => a.starts_at > now);
  const marker = <div className="tl-now" key="now"><span>Now</span></div>;

  return (
    <section className="card">
      <h3 className="card-title">Today</h3>
      {rows.length === 0 ? (
        <p className="muted pad">Nothing scheduled for today. New bookings will appear here the moment they come in.</p>
      ) : (
        <ol className="timeline">
          {rows.flatMap((a, i) => [
            i === nowAt || (nowAt === -1 && i === rows.length) ? marker : null,
            <li key={a.id} className={a.ends_at <= now ? 'tl-row past' : 'tl-row'}>
              <time>{time12(a.starts_at)}</time>
              <div className="tl-card">
                <b>{a.customer}</b>
                <span className="muted">{a.service?.name} · {timeRange(a.starts_at, a.ends_at)}</span>
                {a.notes && <span className="tl-note">“{a.notes}”</span>}
              </div>
            </li>,
          ]).concat(nowAt === -1 ? [marker] : [])}
        </ol>
      )}
    </section>
  );
}

// Next 7 days as bars: how busy each day is, at a glance.
export function WeekBars({ appointments }) {
  const days = Array.from({ length: 7 }, (_, i) => {
    const d = new Date(Date.now() + i * 864e5);
    const key = d.toLocaleDateString('en-CA');
    return { key, wk: d.toLocaleDateString([], { weekday: 'short' }), n: d.getDate(), count: appointments.filter((a) => a.is_upcoming && dayKey(a.starts_at) === key).length };
  });
  const max = Math.max(3, ...days.map((d) => d.count));
  return (
    <section className="card">
      <h3 className="card-title">Next 7 days</h3>
      <div className="bars" role="list">
        {days.map((d, i) => (
          <div key={d.key} role="listitem" className={i === 0 ? 'bar today' : 'bar'} aria-label={`${d.wk} ${d.n}: ${d.count} ${d.count === 1 ? 'appointment' : 'appointments'}`}>
            <em>{d.count || ''}</em>
            <i style={{ height: `${Math.max(8, (d.count / max) * 100)}%` }} />
            <span>{d.wk}</span><small>{d.n}</small>
          </div>
        ))}
      </div>
    </section>
  );
}

// Customer hero: the very next appointment, big, with a countdown.
export function NextAppointment({ a }) {
  if (!a) {
    return (
      <div className="next next-empty">
        <h3>Nothing booked yet</h3>
        <p>Choose a service below and pick a time. It takes about a minute.</p>
      </div>
    );
  }
  const { mon, day, wk } = dateParts(a.starts_at);
  return (
    <div className="next">
      <div className="next-when"><b>{time12(a.starts_at)}</b><span>{wk}, {mon} {day}</span></div>
      <div className="next-what">
        <span className="pill">{until(a.starts_at)}</span>
        <h3>{a.service?.name}</h3>
        <p>With {a.provider} · {a.service?.duration_minutes} min</p>
      </div>
      <a className="btn btn-light" href="#/appointments">Manage</a>
    </div>
  );
}
