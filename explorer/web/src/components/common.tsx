import type { ReactNode } from "react";

export function Card({ title, children, actions }: { title: string; children: ReactNode; actions?: ReactNode }) {
  return (
    <section className="card">
      <div className="card-head">
        <h2>{title}</h2>
        {actions}
      </div>
      {children}
    </section>
  );
}

/** Shortened hash with the full value on hover and click-to-copy. */
export function Hash({ value, n = 12 }: { value: string; n?: number }) {
  if (!value) return <span className="muted">—</span>;
  return (
    <code title={value} className="hash" onClick={() => navigator.clipboard?.writeText(value)}>
      {value.length > n ? `${value.slice(0, n)}…` : value}
    </code>
  );
}

export function Time({ value }: { value?: string }) {
  if (!value) return <span className="muted">—</span>;
  return <span title={value}>{new Date(value).toLocaleString()}</span>;
}

export function Status({ ok, children }: { ok: boolean; children: ReactNode }) {
  return <span className={`badge ${ok ? "ok" : "bad"}`}>{children}</span>;
}

export function Loading({ error, loading }: { error?: string; loading: boolean }) {
  if (error) return <p className="error">{error}</p>;
  if (loading) return <p className="muted">Loading…</p>;
  return null;
}
