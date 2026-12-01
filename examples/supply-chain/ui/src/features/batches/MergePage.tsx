import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Card, Field, Loading, Notice } from "../../components/ui";
import { usePersona } from "../../context/PersonaContext";
import { useAction } from "../../hooks/useAction";
import { useAsync } from "../../hooks/useAsync";

/** Merge own active batches of the same GTIN into a new lot (lineage is kept). */
export function MergePage() {
  const { api, persona } = usePersona();
  const navigate = useNavigate();
  const batches = useAsync(() => api.batchesByOwner(persona.msp), [api]);
  const [selected, setSelected] = useState<string[]>([]);
  const stamp = Date.now().toString().slice(-6);
  const [id, setId] = useState(`M-${stamp}`);
  const [lot, setLot] = useState(`LOT-M-${stamp}`);
  const action = useAction();
  const active = (batches.data ?? []).filter((b) => b.status === "ACTIVE");
  const toggle = (bid: string) => setSelected((s) => (s.includes(bid) ? s.filter((x) => x !== bid) : [...s, bid]));
  return (
    <Card title="Merge batches">
      <Loading {...batches} />
      <ul className="checklist">
        {active.map((b) => (
          <li key={b.id}>
            <label>
              <input type="checkbox" checked={selected.includes(b.id)} onChange={() => toggle(b.id)} /> {b.id} — {b.product}, lot {b.lot},{" "}
              {b.quantity} {b.unit}
            </label>
          </li>
        ))}
      </ul>
      <form
        className="form"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(() => api.merge(id, lot, selected), `Merged into ${id}.`, () => navigate(`/batches/${id}`));
        }}
      >
        <Field label="New batch ID">
          <input value={id} onChange={(e) => setId(e.target.value)} required />
        </Field>
        <Field label="New lot">
          <input value={lot} onChange={(e) => setLot(e.target.value)} required />
        </Field>
        <button disabled={action.busy || selected.length < 2}>Merge {selected.length} batches</button>
      </form>
      <Notice state={action} />
    </Card>
  );
}
