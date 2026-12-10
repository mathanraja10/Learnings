import { createContext, use, useState, useEffect, useRef } from 'react';
import { Icon } from './icons';

// ---- icons / brand ----
export function LogoMark({ size = 30 }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true">
      <rect width="32" height="32" rx="9" fill="currentColor" />
      <rect x="7" y="9" width="18" height="16" rx="3" fill="none" stroke="#fff" strokeWidth="2" />
      <path d="M7 14h18M12 7v4M20 7v4" stroke="#fff" strokeWidth="2" strokeLinecap="round" />
      <path d="M12.5 20l2.5 2.5 4.5-5" fill="none" stroke="#E9A62B" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function BellIcon() {
  return (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M6 9a6 6 0 1 1 12 0c0 5 2 6.5 2 6.5H4S6 14 6 9Z" /><path d="M10 19a2 2 0 0 0 4 0" />
    </svg>
  );
}

// stable colour per service name so the list isn't a wall of one colour
export const tintOf = (name = '') => [...name].reduce((n, c) => n + c.charCodeAt(0), 0) % 4;

export const initials = (name = '') => name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join('');

// ---- composition building blocks ----
export function Card({ children, className = '' }) {
  return <div className={`card ${className}`}>{children}</div>;
}

// render prop list with an empty state that tells people what to do next
export function DataList({ items, renderItem, empty = 'Nothing here yet.', grid = false }) {
  if (!items.length) return <div className="empty">{empty}</div>;
  return <div className={grid ? 'svc-grid' : 'list'}>{items.map((i) => <div key={i.id}>{renderItem(i)}</div>)}</div>;
}

export function Field({ label, error, children }) {
  return (
    <label className="field">
      {label && <span className="label">{label}</span>}
      {children}
      {error && <span className="error" role="alert">{error}</span>}
    </label>
  );
}

// Facts about a service as separate chips (instead of one long dotted string)
export function ServiceChips({ service }) {
  return (
    <div className="chips">
      <span className="chip">{service.duration_minutes} min</span>
      <span className="chip">₹{service.price}</span>
      {service.reviews > 0 && <span className="chip chip-star" title={`${service.reviews} ${service.reviews === 1 ? 'review' : 'reviews'}`}>★ {service.rating} <small>({service.reviews})</small></span>}
      {service.provider && <span className="chip chip-soft">{service.provider}</span>}
    </div>
  );
}

// Compound component: <Tabs><Tabs.List><Tabs.Tab/></Tabs.List><Tabs.Panel/></Tabs>
const TabsContext = createContext(null);

export function Tabs({ defaultValue, children }) {
  const [value, setValue] = useState(defaultValue);
  return <TabsContext value={{ value, setValue }}>{children}</TabsContext>;
}
Tabs.List = ({ children, variant = 'pill' }) => <div className={`tabs tabs-${variant}`} role="tablist">{children}</div>;
Tabs.Tab = ({ value, children }) => {
  const ctx = use(TabsContext);
  const active = ctx.value === value;
  return (
    <button role="tab" className={active ? 'tab active' : 'tab'} aria-selected={active} onClick={() => ctx.setValue(value)}>
      {children}
    </button>
  );
};
Tabs.Panel = ({ value, children }) => (use(TabsContext).value === value ? <div role="tabpanel">{children}</div> : null);

// ---- pagination + search helpers (the API returns Laravel's `meta`: current_page, last_page, total, from, to) ----
export function useDebounced(value, ms = 350) {
  const [v, setV] = useState(value);
  useEffect(() => { const t = setTimeout(() => setV(value), ms); return () => clearTimeout(t); }, [value, ms]);
  return v;
}

export function Pager({ meta, onPage, busy }) {
  if (!meta || meta.last_page <= 1) return meta ? <p className="muted small pager-note">{meta.total} {meta.total === 1 ? 'result' : 'results'}</p> : null;
  return (
    <nav className="pager" aria-label="Pagination">
      <span className="muted small">{meta.from}–{meta.to} of {meta.total}</span>
      <div>
        <button className="btn" disabled={busy || meta.current_page <= 1} onClick={() => onPage(meta.current_page - 1)}>Previous</button>
        <span className="pager-page" aria-current="page">Page {meta.current_page} of {meta.last_page}</span>
        <button className="btn" disabled={busy || meta.current_page >= meta.last_page} onClick={() => onPage(meta.current_page + 1)}>Next</button>
      </div>
    </nav>
  );
}

// the service's uploaded photo, or a tinted initial when it has none
export function ServiceVisual({ service }) {
  if (service.image_url) return <img className="svc-photo" src={service.image_url} alt="" loading="lazy" />;
  return <div className={`svc-icon tint-${tintOf(service.name)}`} aria-hidden="true">{service.name[0]}</div>;
}

export const IMAGE_TYPES = ['image/jpeg', 'image/png', 'image/webp'];
export const MAX_IMAGE_MB = 2;
// client-side check mirrors the server rule so people get feedback before uploading
export function checkImage(file) {
  if (!file) return null;
  if (!IMAGE_TYPES.includes(file.type)) return 'Use a JPG, PNG or WebP image.';
  if (file.size > MAX_IMAGE_MB * 1024 * 1024) return `The image must be under ${MAX_IMAGE_MB} MB.`;
  return null;
}

// Five tappable stars. `value` 0 = none chosen. Radio semantics so keyboard + screen readers work.
export function Stars({ value, onChange, readOnly = false, label = 'Rating' }) {
  return (
    <div className={readOnly ? 'stars ro' : 'stars'} role={readOnly ? 'img' : 'radiogroup'} aria-label={readOnly ? `${label}: ${value} out of 5` : label}>
      {[1, 2, 3, 4, 5].map((n) => readOnly
        ? <span key={n} className={n <= value ? 'on' : ''} aria-hidden="true">★</span>
        : <button type="button" key={n} role="radio" aria-checked={n === value} aria-label={`${n} ${n === 1 ? 'star' : 'stars'}`} className={n <= value ? 'on' : ''} onClick={() => onChange(n)}>★</button>)}
    </div>
  );
}

// Service picture for a card: the uploaded photo, or a tinted block with a big initial
export function ServiceCover({ service }) {
  if (service.image_url) return <img className="cover" src={service.image_url} alt="" loading="lazy" />;
  return <div className={`cover cover-${tintOf(service.name)}`} aria-hidden="true"><span>{service.name[0]}</span></div>;
}

// Slide-over dialog (bottom sheet on phones). Esc or a click outside closes it; focus returns to where it came from.
export function Drawer({ open, onClose, title, children }) {
  const panel = useRef(null);
  useEffect(() => {
    if (!open) return;
    const before = document.activeElement;
    panel.current?.focus();
    const onKey = (e) => e.key === 'Escape' && onClose();
    document.addEventListener('keydown', onKey);
    document.body.style.overflow = 'hidden';
    return () => { document.removeEventListener('keydown', onKey); document.body.style.overflow = ''; before?.focus?.(); };
  }, [open, onClose]);
  if (!open) return null;
  return (
    <div className="overlay" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <aside className="drawer" role="dialog" aria-modal="true" aria-label={title} tabIndex={-1} ref={panel}>
        <button className="icon-btn drawer-close" onClick={onClose} aria-label="Close"><Icon name="close" /></button>
        {children}
      </aside>
    </div>
  );
}
