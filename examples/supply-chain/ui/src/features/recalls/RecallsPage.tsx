import { useState } from "react";
import { Link } from "react-router-dom";
import type { ImpactedBatch } from "../../api/types";
import { Card, Field, Notice } from "../../components/ui";
import { usePersona } from "../../context/PersonaContext";
import { useAction } from "../../hooks/useAction";

/** Flag/clear a recall (Regulator recall officers only) and see every affected batch. */
export function RecallsPage() {
  const { api } = usePersona();
  const [gtin, setGtin] = useState("09506000134352");
  const [lot, setLot] = useState("");
  const [reason, setReason] = useState("");
  const [impact, setImpact] = useState<ImpactedBatch[] | null>(null);
  const action = useAction();
  const loadImpact = () => void action.run(async () => setImpact(await api.recallImpact(gtin, lot)), "");
  return (
    <Card title="Recalls">
      <form className="form inline" onSubmit={(e) => e.preventDefault()}>
        <Field label="GTIN">
          <input value={gtin} onChange={(e) => setGtin(e.target.value)} />
        </Field>
        <Field label="Lot">
          <input value={lot} onChange={(e) => setLot(e.target.value)} required />
        </Field>
        <Field label="Reason">
          <input value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <button type="button" className="danger" disabled={!lot} onClick={() => void action.run(() => api.flagRecall(gtin, lot, reason), `Lot ${lot} recalled.`, loadImpact)}>
          Flag recall
        </button>
        <button type="button" className="secondary" disabled={!lot} onClick={() => void action.run(() => api.clearRecall(gtin, lot, reason), `Recall of ${lot} cleared.`)}>
          Clear recall
        </button>
        <button type="button" disabled={!lot} onClick={loadImpact}>
          Show impact
        </button>
      </form>
      <Notice state={action} />
      {impact && (
        <table>
          <thead>
            <tr>
              <th>Affected batch</th>
              <th>Lot</th>
              <th>Product</th>
              <th>Now held by</th>
              <th>Status</th>
              <th>Lineage depth</th>
            </tr>
          </thead>
          <tbody>
            {impact.map((b) => (
              <tr key={b.id}>
                <td>
                  <Link to={`/batches/${encodeURIComponent(b.id)}`}>{b.id}</Link>
                </td>
                <td>{b.lot}</td>
                <td>{b.product}</td>
                <td>{b.owner}</td>
                <td>{b.status}</td>
                <td>{b.depth === 0 ? "the lot itself" : `derived (${b.depth})`}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}
