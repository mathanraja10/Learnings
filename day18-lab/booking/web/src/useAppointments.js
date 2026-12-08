import { useState, useEffect, useCallback } from 'react';
import { api } from './api';

// Appointment list + OPTIMISTIC mutations:
// update the screen immediately, call the API, roll back if the server says no.
export function useAppointments(token) {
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

  const book = useCallback(async (service, slot) => {
    const tempId = `temp-${Date.now()}`;
    setData((d) => [{ id: tempId, status: 'booked', is_upcoming: true, pending: true, starts_at: slot.starts_at, ends_at: slot.ends_at, service, provider: service.provider }, ...d]);
    try {
      const { data } = await api('/appointments', { method: 'POST', token, body: { service_id: service.id, starts_at: slot.starts_at } });
      setData((d) => d.map((a) => (a.id === tempId ? data : a)));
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

  return { ...state, book, cancel, reschedule, refresh };
}
