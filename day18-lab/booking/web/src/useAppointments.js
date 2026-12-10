import { useState, useEffect, useCallback } from 'react';
import { api, fmtDateTime } from './api';
import { useAuth } from './AuthContext';
import { useChannelEvent, useRealtime } from './realtime';

// Appointment list + OPTIMISTIC mutations:
// update the screen immediately, call the API, roll back if the server says no.
export function useAppointments(token) {
  const { user } = useAuth();
  const { toast } = useRealtime();
  const [state, setState] = useState({ data: [], loading: true, error: null });
  const setData = (fn) => setState((s) => ({ ...s, data: fn(s.data) }));

  const refresh = useCallback(async () => {
    try {
      const json = await api('/appointments', { token });
      setState({ data: json.data, loading: false, error: null });
    } catch (error) {
      setState({ data: [], loading: false, error });
    }
  }, [token]);

  useEffect(() => { refresh(); }, [refresh]);

  // replace by id, or add; never leave duplicates (the socket event can beat our own HTTP response)
  const upsert = (list, a) => [a, ...list.filter((x) => x.id !== a.id)];

  // realtime: the other person booked / moved / cancelled / reviewed
  useChannelEvent(user ? `App.Models.User.${user.id}` : null, 'appointment.changed', ({ action, by, appointment }) => {
    setData((d) => upsert(d, appointment).sort((x, y) => y.starts_at.localeCompare(x.starts_at)));
    if (by !== user.name) {
      const what = { booked: 'booked', rescheduled: 'moved', cancelled: 'cancelled', reviewed: 'reviewed' }[action] ?? 'updated';
      toast(`${by} ${what} ${appointment.service?.name ?? 'an appointment'}${action === 'cancelled' ? '' : ` (${fmtDateTime(appointment.starts_at)})`}`, action === 'cancelled' ? 'bad' : 'ok');
    }
  }, { priv: true });

  const book = useCallback(async (service, slot, notes = '') => {
    const tempId = `temp-${Date.now()}`;
    setData((d) => [{ id: tempId, status: 'booked', is_upcoming: true, pending: true, starts_at: slot.starts_at, ends_at: slot.ends_at, notes: notes || null, service, provider: service.provider }, ...d]);
    try {
      const { data } = await api('/appointments', { method: 'POST', token, body: { service_id: service.id, starts_at: slot.starts_at, notes: notes || null } });
      setData((d) => d.filter((a) => a.id !== data.id).map((a) => (a.id === tempId ? data : a)));
    } catch (err) {
      setData((d) => d.filter((a) => a.id !== tempId)); // roll back
      throw err;
    }
  }, [token]);

  const cancel = useCallback(async (id) => {
    let previous;
    setData((d) => d.map((a) => { if (a.id === id) previous = a; return a.id === id ? { ...a, status: 'cancelled', is_upcoming: false, pending: true } : a; }));
    try {
      const { data } = await api(`/appointments/${id}/cancel`, { method: 'POST', token });
      setData((d) => d.map((a) => (a.id === id ? data : a)));
    } catch (err) {
      setData((d) => d.map((a) => (a.id === id ? previous : a))); // roll back
      throw err;
    }
  }, [token]);

  const reschedule = useCallback(async (id, slot) => {
    let previous;
    setData((d) => d.map((a) => { if (a.id === id) previous = a; return a.id === id ? { ...a, starts_at: slot.starts_at, ends_at: slot.ends_at, pending: true } : a; }));
    try {
      const { data } = await api(`/appointments/${id}`, { method: 'PATCH', token, body: { starts_at: slot.starts_at } });
      setData((d) => d.map((a) => (a.id === id ? data : a)));
    } catch (err) {
      setData((d) => d.map((a) => (a.id === id ? previous : a)));
      throw err;
    }
  }, [token]);

  const review = useCallback(async (id, body) => {
    const { data } = await api(`/appointments/${id}/review`, { method: 'POST', token, body });
    setData((d) => d.map((a) => (a.id === id ? data : a)));
  }, [token]);

  return { ...state, book, cancel, reschedule, review, refresh };
}
