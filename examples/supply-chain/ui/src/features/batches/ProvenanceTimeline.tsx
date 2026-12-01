import { Link } from "react-router-dom";
import type { Provenance } from "../../api/types";
import { Short, Time } from "../../components/ui";

interface Entry {
  at: string;
  kind: string;
  text: string;
  detail?: string;
}

/** Everything that happened to a batch, in time order, plus its origin lots. */
export function ProvenanceTimeline({ p }: { p: Provenance }) {
  const entries: Entry[] = [
    { at: p.batch.createdAt, kind: "created", text: `Created by ${p.history?.[0]?.owner ?? p.batch.owner}` },
    ...(p.custody ?? []).map((c) => ({ at: c.at, kind: "custody", text: `Custody ${c.from} → ${c.to}`, detail: `terms hash ${c.termsHash.slice(0, 12)}…` })),
    ...(p.shipments ?? []).map((s) => ({
      at: s.recordedAt,
      kind: "shipment",
      text: `${s.type} at ${s.location} (by ${s.recordedBy})`,
      detail: s.dataHash ? `sensor data hash ${s.dataHash.slice(0, 12)}…` : undefined,
    })),
    ...(p.inspections ?? []).map((i) => ({ at: i.at, kind: i.result === "PASS" ? "pass" : "fail", text: `Inspection ${i.result} by ${i.org}`, detail: i.notes })),
    ...(p.documents ?? []).map((d) => ({ at: d.addedAt, kind: "document", text: `Document ${d.kind} anchored by ${d.addedBy}`, detail: `sha256 ${d.sha256.slice(0, 12)}…` })),
    ...(p.recalls ?? []).map((r) => ({ at: r.at, kind: r.active ? "fail" : "pass", text: `${r.active ? "RECALL" : "Recall cleared"} of lot ${r.lot}`, detail: r.reason })),
  ].sort((x, y) => x.at.localeCompare(y.at));
  return (
    <>
      <ol className="timeline">
        {entries.map((e, i) => (
          <li key={i} className={`t-${e.kind}`}>
            <Time value={e.at} />
            <div>{e.text}</div>
            {e.detail && <div className="muted small">{e.detail}</div>}
          </li>
        ))}
      </ol>
      {(p.ancestors ?? []).length > 0 && (
        <>
          <h3>Origins (lineage)</h3>
          <ul>
            {p.ancestors!.map((a) => (
              <li key={a.id}>
                <Link to={`/batches/${encodeURIComponent(a.id)}`}>{a.id}</Link> — lot {a.lot}, {a.quantity} {a.unit} <Short value={a.owner} n={20} />
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}
