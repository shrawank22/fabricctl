import { usePersona } from "../../context/PersonaContext";
import { useEvents } from "../../hooks/useEvents";

/** Live feed of chaincode events (one per state change), via the persona's REST API. */
export function EventFeed() {
  const { api } = usePersona();
  const events = useEvents(api.eventsUrl);
  return (
    <section className="card feed">
      <h2>
        Live events <span className="live">●</span>
      </h2>
      {events.length === 0 && <p className="muted">Waiting for transactions…</p>}
      <ul>
        {events.map((e) => (
          <li key={e.txID + e.name}>
            <b>{e.name}</b> <span className="muted">block {e.block}</span>
            <div className="muted small">{summarise(e.payload)}</div>
          </li>
        ))}
      </ul>
    </section>
  );
}

function summarise(p: unknown): string {
  if (!p || typeof p !== "object") return String(p ?? "");
  const o = p as Record<string, unknown>;
  const id = o.id ?? o.batch ?? o.batchID ?? o.parent ?? o.lot;
  const extra = o.to ? ` → ${o.to}` : o.type ? ` ${o.type}` : o.result ? ` ${o.result}` : "";
  return `${id ?? ""}${extra}`;
}
