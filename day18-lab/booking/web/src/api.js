// Thin fetch wrapper: JSON headers + bearer token; throws ApiError carrying Laravel's 422 field errors.
export class ApiError extends Error {
  constructor(status, message, errors = {}) {
    super(message);
    this.status = status;
    this.errors = errors; // { field: ['message'] }
  }
}

// Laravel lives on another origin in development (VITE_API_URL), so the browser enforces CORS.
// Empty string = same origin (e.g. behind a reverse proxy in production).
const BASE = import.meta.env.VITE_API_URL ?? '';

export async function api(path, { method = 'GET', body, token, signal } = {}) {
  const isForm = body instanceof FormData; // file upload: let the browser set multipart/form-data + boundary
  let res;
  try {
    res = await fetch(`${BASE}/api${path}`, {
      method,
      signal,
      headers: {
        Accept: 'application/json',
        ...(body && !isForm && { 'Content-Type': 'application/json' }),
        ...(token && { Authorization: `Bearer ${token}` }),
      },
      body: body && (isForm ? body : JSON.stringify(body)),
    });
  } catch (err) {
    if (err.name === 'AbortError') throw err;
    // fetch only rejects on network failure — a blocked CORS request lands here too
    throw new ApiError(0, 'Cannot reach the server. Check that the API is running and allows this origin (CORS).');
  }

  if (res.status === 204) return null;
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, json.message || `HTTP ${res.status}`, json.errors);
  return json;
}

// helpers for the "YYYY-MM-DD HH:mm" strings the API returns
export const today = () => new Date().toLocaleDateString('en-CA'); // YYYY-MM-DD in local time
export const fmtDateTime = (s) =>
  new Date(s.replace(' ', 'T')).toLocaleString([], { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
export const fmtTime = (s) => s.slice(11, 16);

// --- display helpers (API strings are "YYYY-MM-DD HH:mm" in the app's local time) ---
const toDate = (s) => new Date(s.replace(' ', 'T'));
export const dateParts = (s) => {
  const d = toDate(s);
  return {
    mon: d.toLocaleDateString([], { month: 'short' }),
    day: d.getDate(),
    wk: d.toLocaleDateString([], { weekday: 'short' }),
  };
};
export const time12 = (s) => toDate(s).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
export const timeRange = (a, b) => `${time12(a)} – ${time12(b)}`;
export const nextDays = (n) =>
  Array.from({ length: n }, (_, i) => {
    const d = new Date();
    d.setDate(d.getDate() + i);
    return { iso: d.toLocaleDateString('en-CA'), wk: d.toLocaleDateString([], { weekday: 'short' }), day: d.getDate() };
  });
export const monthYear = (iso) => new Date(iso + 'T00:00').toLocaleDateString([], { month: 'long', year: 'numeric' });

export const dayKey = (s) => s.slice(0, 10);
export const dayLabel = (s) => {
  const k = dayKey(s);
  if (k === today()) return 'Today';
  if (k === new Date(Date.now() + 864e5).toLocaleDateString('en-CA')) return 'Tomorrow';
  return toDate(s).toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'long' });
};
export const greeting = () => {
  const h = new Date().getHours();
  return h < 12 ? 'Good morning' : h < 17 ? 'Good afternoon' : 'Good evening';
};

// "in 25 minutes", "in 3 hours", "tomorrow", "in 4 days" for the next-appointment card
export const until = (s) => {
  const mins = Math.round((new Date(s.replace(' ', 'T')) - new Date()) / 60000);
  if (mins <= 0) return 'now';
  if (mins < 60) return `in ${mins} min`;
  if (mins < 60 * 24) { const h = Math.round(mins / 60); return `in ${h} ${h === 1 ? 'hour' : 'hours'}`; }
  const d = Math.round(mins / 1440);
  return d === 1 ? 'tomorrow' : `in ${d} days`;
};
