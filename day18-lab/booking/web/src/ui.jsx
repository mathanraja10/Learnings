import { createContext, use, useState } from 'react';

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
export function DataList({ items, renderItem, empty = 'Nothing here yet.' }) {
  if (!items.length) return <div className="empty">{empty}</div>;
  return <div className="list">{items.map((i) => <div key={i.id}>{renderItem(i)}</div>)}</div>;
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
