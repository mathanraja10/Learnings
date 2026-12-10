import { useState, useEffect } from 'react';
import { AuthProvider, useAuth } from './AuthContext';
import { AuthPage } from './AuthPage';
import { Browse } from './Browse';
import { AppointmentList } from './AppointmentList';
import { ServicesManager } from './ServicesManager';
import { AvailabilityEditor } from './AvailabilityEditor';
import { Notifications } from './Notifications';
import { RealtimeProvider, LiveStatus } from './realtime';
import { ThemeToggle } from './ThemeToggle';
import { StatCard, TodayTimeline, WeekBars, NextAppointment } from './Dashboard';
import { Icon } from './icons';
import { useAppointments } from './useAppointments';
import { LogoMark, initials } from './ui';
import { greeting, dayKey, today } from './api';

const NAV = {
  customer: [['discover', 'Discover', 'discover'], ['appointments', 'Appointments', 'calendar']],
  provider: [['overview', 'Overview', 'overview'], ['appointments', 'Appointments', 'calendar'], ['services', 'Services', 'services'], ['hours', 'Availability', 'hours']],
};

// The current screen lives in the URL hash (#/appointments) so reload and back/forward keep your place.
function useView(role) {
  const views = NAV[role].map((n) => n[0]);
  const read = () => { const v = location.hash.replace('#/', ''); return views.includes(v) ? v : views[0]; };
  const [view, setView] = useState(read);
  useEffect(() => { const on = () => setView(read()); window.addEventListener('hashchange', on); return () => window.removeEventListener('hashchange', on); }, []);
  return view;
}

const upcomingOf = (list) => list.filter((a) => a.is_upcoming).sort((x, y) => x.starts_at.localeCompare(y.starts_at));
const firstName = (name) => name.replace(/^(Dr|Mr|Mrs|Ms)\.?\s+/i, '').split(' ')[0];

// Layout: sidebar (bottom bar on phones) + top bar + the screen (composition via children)
function Shell({ view, badge, children }) {
  const { user, logout } = useAuth();
  const items = NAV[user.role];
  const title = items.find((n) => n[0] === view)[1];
  return (
    <div className="app">
      <aside className="sidebar">
        <div className="brand brand-side"><LogoMark /><span>BookEasy</span></div>
        <nav className="nav" aria-label="Main">
          {items.map(([id, label, icon]) => (
            <a key={id} href={`#/${id}`} className={id === view ? 'nav-item on' : 'nav-item'} aria-current={id === view ? 'page' : undefined}>
              <Icon name={icon} /><span>{label}</span>
              {id === 'appointments' && badge > 0 && <b className="nav-badge">{badge}</b>}
            </a>
          ))}
        </nav>
        <div className="side-user">
          <span className="avatar" aria-hidden="true">{initials(user.name)}</span>
          <span className="me-text"><b>{user.name}</b><small>{user.role === 'provider' ? 'Provider' : 'Customer'}</small></span>
          <button className="icon-btn" onClick={logout} aria-label="Log out" title="Log out"><Icon name="logout" /></button>
        </div>
      </aside>

      <div className="main">
        <header className="topbar">
          <div className="brand brand-top"><LogoMark size={28} /></div>
          <h1>{title}</h1>
          <div className="top-tools">
            <LiveStatus />
            <ThemeToggle />
            <Notifications />
            <button className="btn btn-ghost logout-top" onClick={logout}>Log out</button>
          </div>
        </header>
        <main className="content" key={view}>{children}</main>
      </div>
    </div>
  );
}

function Hero({ line, children }) {
  const { user } = useAuth();
  return (
    <section className="hero">
      <div className="hero-text">
        <h2>{greeting()}, {firstName(user.name)}</h2>
        <p>{line}</p>
      </div>
      {children}
    </section>
  );
}

function CustomerApp() {
  const { token } = useAuth();
  const view = useView('customer');
  const { data, loading, error, book, cancel, reschedule, review } = useAppointments(token);
  const upcoming = upcomingOf(data);

  return (
    <Shell view={view} badge={upcoming.length}>
      {view === 'discover' && (
        <>
          <Hero line={upcoming.length ? `You have ${upcoming.length} upcoming ${upcoming.length === 1 ? 'appointment' : 'appointments'}.` : 'Find a service and book a time that suits you.'}>
            <NextAppointment a={upcoming[0]} />
          </Hero>
          <h3 className="section-title">Book a service</h3>
          <Browse onBook={book} />
        </>
      )}
      {view === 'appointments' && (loading ? <p className="muted">Loading…</p> : error ? <p className="notice bad">{error.message}</p> :
        <AppointmentList appointments={data} role="customer" onCancel={cancel} onReschedule={reschedule} onReview={review} />)}
    </Shell>
  );
}

function ProviderApp() {
  const { token } = useAuth();
  const view = useView('provider');
  const { data, loading, error, cancel } = useAppointments(token);
  const upcoming = upcomingOf(data);
  const todays = upcoming.filter((a) => dayKey(a.starts_at) === today());
  const weekEnd = new Date(Date.now() + 7 * 864e5).toLocaleDateString('en-CA');
  const thisWeek = upcoming.filter((a) => dayKey(a.starts_at) <= weekEnd);

  return (
    <Shell view={view} badge={upcoming.length}>
      {view === 'overview' && (
        <>
          <Hero line={todays.length ? `You have ${todays.length} ${todays.length === 1 ? 'appointment' : 'appointments'} left today.` : 'No more appointments today.'} />
          <div className="statcards">
            <StatCard icon="clock" value={todays.length} label="left today" />
            <StatCard icon="calendar" value={thisWeek.length} label="in the next 7 days" tone="indigo" />
            <StatCard icon="users" value={upcoming.length} label="upcoming in total" tone="amber" />
          </div>
          <div className="split">
            <TodayTimeline appointments={data} />
            <WeekBars appointments={data} />
          </div>
        </>
      )}
      {view === 'appointments' && (loading ? <p className="muted">Loading…</p> : error ? <p className="notice bad">{error.message}</p> :
        <AppointmentList appointments={data} role="provider" onCancel={cancel} />)}
      {view === 'services' && <ServicesManager />}
      {view === 'hours' && <AvailabilityEditor />}
    </Shell>
  );
}

function Home() {
  const { user } = useAuth();
  if (!user) return <AuthPage />;
  return <RealtimeProvider>{user.role === 'provider' ? <ProviderApp /> : <CustomerApp />}</RealtimeProvider>;
}

export default function App() {
  return <AuthProvider><Home /></AuthProvider>;
}
