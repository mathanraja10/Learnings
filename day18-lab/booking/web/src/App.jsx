import { AuthProvider, useAuth } from './AuthContext';
import { AuthPage } from './AuthPage';
import { Browse } from './Browse';
import { AppointmentList, Ticket } from './AppointmentList';
import { ServicesManager } from './ServicesManager';
import { AvailabilityEditor } from './AvailabilityEditor';
import { Notifications } from './Notifications';
import { useAppointments } from './useAppointments';
import { Tabs, LogoMark, initials } from './ui';
import { greeting, time12, dayKey, today } from './api';

// Layout: header + children (composition)
function Shell({ children }) {
  const { user, logout } = useAuth();
  return (
    <>
      <header className="top">
        <div className="top-inner">
          <div className="brand"><LogoMark /><span>BookEasy</span></div>
          <div className="who">
            <Notifications />
            <div className="me">
              <span className="avatar" aria-hidden="true">{initials(user.name)}</span>
              <span className="me-text"><b>{user.name}</b><small>{user.role === 'provider' ? 'Provider' : 'Customer'}</small></span>
            </div>
            <button className="btn btn-ghost" onClick={logout}>Log out</button>
          </div>
        </div>
      </header>
      <main className="page">{children}</main>
    </>
  );
}

const upcomingOf = (list) => list.filter((a) => a.is_upcoming).sort((x, y) => x.starts_at.localeCompare(y.starts_at));

function Welcome({ line, children }) {
  const { user } = useAuth();
  return (
    <section className="welcome">
      <h2>{greeting()}, {user.name.replace(/^(Dr|Mr|Mrs|Ms)\.?\s+/i, '').split(' ')[0]}</h2>
      <p className="muted">{line}</p>
      {children}
    </section>
  );
}

function CustomerHome() {
  const { token } = useAuth();
  const { data, loading, error, book, cancel, reschedule } = useAppointments(token);

  const upcoming = upcomingOf(data);
  const next = upcoming[0];

  return (
    <>
    <Welcome line={next ? `You have ${upcoming.length} upcoming ${upcoming.length === 1 ? 'appointment' : 'appointments'}.` : 'Nothing booked yet. Pick a service to get started.'} />
    <Tabs defaultValue="book">
      <Tabs.List>
        <Tabs.Tab value="book">Book a service</Tabs.Tab>
        <Tabs.Tab value="mine">My appointments</Tabs.Tab>
      </Tabs.List>
      <Tabs.Panel value="book">
        {next && (
          <div className="nextup">
            <h4>Your next appointment</h4>
            <Ticket a={next} role="customer" onCancel={cancel} onReschedule={reschedule} />
          </div>
        )}
        <h4 className="section-title">Services</h4>
        <Browse onBook={book} />
      </Tabs.Panel>
      <Tabs.Panel value="mine">
        {loading ? <p className="muted">Loading…</p> : error ? <p className="notice bad">{error.message}</p> :
          <AppointmentList appointments={data} role="customer" onCancel={cancel} onReschedule={reschedule} />}
      </Tabs.Panel>
    </Tabs>
    </>
  );
}

function ProviderHome() {
  const { token } = useAuth();
  const { data, loading, error, cancel } = useAppointments(token);
  const upcoming = upcomingOf(data);
  const todays = upcoming.filter((a) => dayKey(a.starts_at) === today());
  const weekEnd = new Date(Date.now() + 7 * 864e5).toLocaleDateString('en-CA');
  const thisWeek = upcoming.filter((a) => dayKey(a.starts_at) <= weekEnd);

  return (
    <>
    <Welcome line={todays.length ? `You have ${todays.length} ${todays.length === 1 ? 'appointment' : 'appointments'} left today.` : 'No more appointments today.'}>
      <div className="stats">
        <div className="stat"><b>{todays.length}</b><span>left today</span></div>
        <div className="stat"><b>{thisWeek.length}</b><span>in the next 7 days</span></div>
        <div className="stat"><b>{upcoming.length}</b><span>upcoming in total</span></div>
      </div>
      {todays.length > 0 && (
        <div className="today">
          <h4>Today's schedule</h4>
          {todays.map((a) => (
            <div key={a.id} className="today-row">
              <b>{time12(a.starts_at)}</b>
              <span>{a.customer}</span>
              <span className="muted">{a.service?.name}</span>
            </div>
          ))}
        </div>
      )}
    </Welcome>
    <Tabs defaultValue="appointments">
      <Tabs.List>
        <Tabs.Tab value="appointments">Appointments</Tabs.Tab>
        <Tabs.Tab value="services">My services</Tabs.Tab>
        <Tabs.Tab value="hours">Availability</Tabs.Tab>
      </Tabs.List>
      <Tabs.Panel value="appointments">
        {loading ? <p className="muted">Loading…</p> : error ? <p className="notice bad">{error.message}</p> :
          <AppointmentList appointments={data} role="provider" onCancel={cancel} />}
      </Tabs.Panel>
      <Tabs.Panel value="services"><ServicesManager /></Tabs.Panel>
      <Tabs.Panel value="hours"><AvailabilityEditor /></Tabs.Panel>
    </Tabs>
    </>
  );
}

function Home() {
  const { user } = useAuth();
  if (!user) return <AuthPage />;
  return <Shell>{user.role === 'provider' ? <ProviderHome /> : <CustomerHome />}</Shell>;
}

export default function App() {
  return <AuthProvider><Home /></AuthProvider>;
}
