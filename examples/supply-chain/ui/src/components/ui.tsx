import type { ReactNode } from "react";
import type { ActionState } from "../hooks/useAction";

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

export function StatusBadge({ status }: { status: string }) {
  return <span className={`badge s-${status.toLowerCase()}`}>{status}</span>;
}

export function Loading({ loading, error }: { loading: boolean; error?: string }) {
  if (error) return <p className="notice error">{error}</p>;
  if (loading) return <p className="muted">Loading…</p>;
  return null;
}

/** Shows the outcome of an action; errors carry the chaincode's reason (e.g. access denied). */
export function Notice({ state }: { state: ActionState }) {
  if (state.error) return <p className="notice error">{state.error}</p>;
  if (state.done) return <p className="notice ok">{state.done}</p>;
  return null;
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
    </label>
  );
}

export function Time({ value }: { value?: string }) {
  return value ? <span title={value}>{new Date(value).toLocaleString()}</span> : <span className="muted">—</span>;
}

export function Short({ value, n = 10 }: { value?: string; n?: number }) {
  if (!value) return <span className="muted">—</span>;
  return <code title={value}>{value.length > n ? `${value.slice(0, n)}…` : value}</code>;
}
