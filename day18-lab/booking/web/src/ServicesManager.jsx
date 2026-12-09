import { useState, useEffect, useRef } from 'react';
import { api } from './api';
import { useAuth } from './AuthContext';
import { useForm } from './useForm';
import { DataList, Field, ServiceChips, ServiceVisual, Pager, checkImage, MAX_IMAGE_MB } from './ui';

const validate = ({ name, duration_minutes, price, image }) => {
  const e = {};
  if (name.trim().length < 3) e.name = 'Enter a name with at least 3 characters.';
  const d = Number(duration_minutes);
  if (!Number.isInteger(d) || d < 10 || d > 480) e.duration_minutes = 'Use a whole number from 10 to 480.';
  const p = Number(price);
  if (price === '' || !Number.isInteger(p) || p < 0) e.price = 'Enter a whole number, 0 or more.';
  const imageError = checkImage(image);
  if (imageError) e.image = imageError;
  return e;
};

// builds multipart/form-data — required whenever a file is part of the request
const toFormData = (input) => {
  const fd = new FormData();
  for (const [k, v] of Object.entries(input)) if (v !== null && v !== undefined && v !== '') fd.append(k, v);
  return fd;
};

function ServiceForm({ onCreate }) {
  const { values, errors, field, setValue, handleSubmit, submitting } = useForm({
    initial: { name: '', description: '', duration_minutes: '30', price: '', image: null },
    validate,
    onSubmit: (v) => onCreate({ name: v.name.trim(), description: v.description.trim(), duration_minutes: Number(v.duration_minutes), price: Number(v.price), image: v.image }),
  });

  // local preview of the chosen file; revoke the object URL when it changes
  const [preview, setPreview] = useState(null);
  useEffect(() => {
    if (!values.image) { setPreview(null); return; }
    const url = URL.createObjectURL(values.image);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [values.image]);

  return (
    <form onSubmit={handleSubmit} noValidate className="form-card">
      <h3>Add a service</h3>
      <Field label="Service name" error={errors.name}><input placeholder="e.g. Eye test" {...field('name')} /></Field>
      <Field label="Description (optional)" error={errors.description}><input placeholder="What the customer can expect" {...field('description')} /></Field>
      <div className="two">
        <Field label="Duration (minutes)" error={errors.duration_minutes}><input type="number" inputMode="numeric" {...field('duration_minutes')} /></Field>
        <Field label="Price (₹)" error={errors.price}><input type="number" inputMode="numeric" {...field('price')} /></Field>
      </div>
      <Field label={`Photo (optional, JPG, PNG or WebP, up to ${MAX_IMAGE_MB} MB)`} error={errors.image}>
        <span className="upload">
          {preview && <img className="svc-photo" src={preview} alt="Selected photo preview" />}
          <input key={values.image ? 'chosen' : 'empty'} type="file" accept="image/jpeg,image/png,image/webp" onChange={(e) => setValue('image', e.target.files[0] ?? null)} />
          {values.image && <button type="button" className="link" onClick={() => setValue('image', null)}>Remove photo</button>}
        </span>
      </Field>
      {errors.form && <p className="error" role="alert">{errors.form}</p>}
      <button className="btn btn-primary" disabled={submitting}>{submitting ? 'Adding…' : 'Add service'}</button>
    </form>
  );
}

function ChangePhoto({ service, onUpload, onRemove }) {
  const input = useRef(null);
  return (
    <>
      <input ref={input} type="file" hidden accept="image/jpeg,image/png,image/webp"
        onChange={(e) => { const f = e.target.files[0]; e.target.value = ''; if (f) onUpload(service, f); }} />
      <button className="btn" onClick={() => input.current.click()}>{service.image_url ? 'Change photo' : 'Add photo'}</button>
      {service.image_url && <button className="btn" onClick={() => onRemove(service)}>Remove photo</button>}
    </>
  );
}

export function ServicesManager() {
  const { token, user } = useAuth();
  const [result, setResult] = useState(null);      // { data, meta }
  const [page, setPage] = useState(1);
  const [reload, setReload] = useState(0);
  const [notice, setNotice] = useState(null);
  const setData = (fn) => setResult((r) => r && { ...r, data: fn(r.data) });

  useEffect(() => {
    const controller = new AbortController();
    api(`/services?mine=1&per_page=5&page=${page}`, { token, signal: controller.signal })
      .then((r) => {
        // deleted the last item of the last page: step back instead of showing an empty page
        if (r.data.length === 0 && r.meta.current_page > 1) setPage(r.meta.last_page);
        else setResult(r);
      })
      .catch((e) => e.name !== 'AbortError' && setNotice(e.message));
    return () => controller.abort();
  }, [token, page, reload]);

  // optimistic create (with an optional file)
  async function create(input) {
    const tempId = `temp-${Date.now()}`;
    const { image, ...rest } = input;
    setPage(1);
    setData((s) => [{ id: tempId, ...rest, image_url: image ? URL.createObjectURL(image) : null, active: true, pending: true }, ...s]);
    try {
      await api('/services', { method: 'POST', token, body: toFormData(input) });
      setReload((n) => n + 1);                    // refetch so meta.total and page contents are real
    } catch (err) {
      setData((s) => s.filter((x) => x.id !== tempId));
      throw err;
    }
  }

  async function uploadPhoto(s, file) {
    const problem = checkImage(file);
    if (problem) return setNotice(problem);
    setNotice(null);
    setData((list) => list.map((x) => (x.id === s.id ? { ...x, image_url: URL.createObjectURL(file), pending: true } : x)));
    try {
      const { data } = await api(`/services/${s.id}/image`, { method: 'POST', token, body: toFormData({ image: file }) });
      setData((list) => list.map((x) => (x.id === s.id ? data : x)));
    } catch (err) {
      setData((list) => list.map((x) => (x.id === s.id ? s : x)));
      setNotice(err.errors?.image?.[0] || err.message);
    }
  }

  async function removePhoto(s) {
    setData((list) => list.map((x) => (x.id === s.id ? { ...x, image_url: null } : x)));
    try { await api(`/services/${s.id}/image`, { method: 'DELETE', token }); }
    catch (err) { setData((list) => list.map((x) => (x.id === s.id ? s : x))); setNotice(err.message); }
  }

  async function remove(id) {
    let snapshot;
    setResult((r) => { snapshot = r; return { ...r, data: r.data.filter((x) => x.id !== id) }; });
    try { await api(`/services/${id}`, { method: 'DELETE', token }); setReload((n) => n + 1); }
    catch (err) { setResult(snapshot); setNotice(`Could not delete the service: ${err.message}`); }
  }

  async function toggle(s) {
    const next = !s.active;
    setData((list) => list.map((x) => (x.id === s.id ? { ...x, active: next } : x)));
    try {
      await api(`/services/${s.id}`, { method: 'PUT', token, body: { name: s.name, description: s.description, duration_minutes: s.duration_minutes, price: s.price, active: next } });
    } catch (err) {
      setData((list) => list.map((x) => (x.id === s.id ? { ...x, active: !next } : x)));
      setNotice(`Could not update the service: ${err.message}`);
    }
  }

  if (!result) return <p className={notice ? 'notice bad' : 'muted'}>{notice || 'Loading…'}</p>;

  return (
    <div className="stack">
      <ServiceForm onCreate={create} />
      {notice && <p className="notice bad" role="alert">{notice} <button className="link" onClick={() => setNotice(null)}>Dismiss</button></p>}
      <DataList
        items={result.data}
        empty="You haven't added a service yet. Add your first one above so customers can book it."
        renderItem={(s) => (
          <article className={`svc ${s.active ? '' : 'paused'}`}>
            <div className="svc-row">
              <ServiceVisual service={s} />
              <div className="svc-main">
                <h3>{s.name} {s.pending && <em className="muted small">Saving…</em>} {!s.active && <span className="badge badge-cancelled">Paused</span>}</h3>
                {s.description && <p className="muted">{s.description}</p>}
                <ServiceChips service={{ ...s, provider: null }} />
              </div>
              {!s.pending && s.provider_id === user.id && (
                <div className="row-actions">
                  <ChangePhoto service={s} onUpload={uploadPhoto} onRemove={removePhoto} />
                  <button className="btn" onClick={() => toggle(s)}>{s.active ? 'Pause' : 'Activate'}</button>
                  <button className="btn btn-danger" onClick={() => confirm(`Delete "${s.name}"?`) && remove(s.id)}>Delete</button>
                </div>
              )}
            </div>
          </article>
        )}
      />
      <Pager meta={result.meta} onPage={setPage} />
    </div>
  );
}
