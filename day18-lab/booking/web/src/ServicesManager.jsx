import { useState, useEffect } from 'react';
import { api } from './api';
import { useAuth } from './AuthContext';
import { useForm } from './useForm';
import { DataList, Field, ServiceChips, tintOf } from './ui';

const validate = ({ name, duration_minutes, price }) => {
  const e = {};
  if (name.trim().length < 3) e.name = 'Enter a name with at least 3 characters.';
  const d = Number(duration_minutes);
  if (!Number.isInteger(d) || d < 10 || d > 480) e.duration_minutes = 'Use a whole number from 10 to 480.';
  const p = Number(price);
  if (price === '' || !Number.isInteger(p) || p < 0) e.price = 'Enter a whole number, 0 or more.';
  return e;
};

function ServiceForm({ onCreate }) {
  const { errors, field, handleSubmit, submitting } = useForm({
    initial: { name: '', description: '', duration_minutes: '30', price: '' },
    validate,
    onSubmit: (v) => onCreate({ name: v.name.trim(), description: v.description.trim() || null, duration_minutes: Number(v.duration_minutes), price: Number(v.price) }),
  });

  return (
    <form onSubmit={handleSubmit} noValidate className="form-card">
      <h3>Add a service</h3>
      <Field label="Service name" error={errors.name}><input placeholder="e.g. Eye test" {...field('name')} /></Field>
      <Field label="Description (optional)" error={errors.description}><input placeholder="What the customer can expect" {...field('description')} /></Field>
      <div className="two">
        <Field label="Duration (minutes)" error={errors.duration_minutes}><input type="number" inputMode="numeric" {...field('duration_minutes')} /></Field>
        <Field label="Price (₹)" error={errors.price}><input type="number" inputMode="numeric" {...field('price')} /></Field>
      </div>
      {errors.form && <p className="error" role="alert">{errors.form}</p>}
      <button className="btn btn-primary" disabled={submitting}>{submitting ? 'Adding…' : 'Add service'}</button>
    </form>
  );
}

export function ServicesManager() {
  const { token, user } = useAuth();
  const [services, setServices] = useState(null);
  const setData = (fn) => setServices((s) => fn(s ?? []));

  useEffect(() => {
    api('/services?mine=1', { token }).then((r) => setServices(r.data));
  }, [token]);

  // optimistic create
  async function create(input) {
    const tempId = `temp-${Date.now()}`;
    setData((s) => [{ id: tempId, ...input, active: true, pending: true }, ...s]);
    try {
      const { data } = await api('/services', { method: 'POST', token, body: input });
      setData((s) => s.map((x) => (x.id === tempId ? data : x)));
    } catch (err) {
      setData((s) => s.filter((x) => x.id !== tempId));
      throw err;
    }
  }

  // optimistic delete
  async function remove(id) {
    let snapshot;
    setServices((s) => { snapshot = s; return s.filter((x) => x.id !== id); });
    try { await api(`/services/${id}`, { method: 'DELETE', token }); }
    catch (err) { setServices(snapshot); alert(`Could not delete the service: ${err.message}`); }
  }

  // optimistic pause / activate
  async function toggle(s) {
    const next = !s.active;
    setData((list) => list.map((x) => (x.id === s.id ? { ...x, active: next } : x)));
    try {
      await api(`/services/${s.id}`, { method: 'PUT', token, body: { name: s.name, description: s.description, duration_minutes: s.duration_minutes, price: s.price, active: next } });
    } catch (err) {
      setData((list) => list.map((x) => (x.id === s.id ? { ...x, active: !next } : x)));
      alert(`Could not update the service: ${err.message}`);
    }
  }

  if (!services) return <p className="muted">Loading…</p>;

  return (
    <div className="stack">
      <ServiceForm onCreate={create} />
      <DataList
        items={services}
        empty="You haven't added a service yet. Add your first one above so customers can book it."
        renderItem={(s) => (
          <article className={`svc ${s.active ? '' : 'paused'}`}>
            <div className="svc-row">
              <div className={`svc-icon tint-${tintOf(s.name)}`} aria-hidden="true">{s.name[0]}</div>
              <div className="svc-main">
                <h3>{s.name} {s.pending && <em className="muted small">Saving…</em>} {!s.active && <span className="badge badge-cancelled">Paused</span>}</h3>
                {s.description && <p className="muted">{s.description}</p>}
                <ServiceChips service={{ ...s, provider: null }} />
              </div>
              {!s.pending && s.provider_id === user.id && (
                <div className="row-actions">
                  <button className="btn" onClick={() => toggle(s)}>{s.active ? 'Pause' : 'Activate'}</button>
                  <button className="btn btn-danger" onClick={() => confirm(`Delete "${s.name}"?`) && remove(s.id)}>Delete</button>
                </div>
              )}
            </div>
          </article>
        )}
      />
    </div>
  );
}
