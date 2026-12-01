import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Card, Field, Notice } from "../../components/ui";
import { usePersona } from "../../context/PersonaContext";
import { useAction } from "../../hooks/useAction";

/** Register a newly produced batch (chaincode allows ManufacturerMSP with role=production). */
export function CreateBatchPage() {
  const { api } = usePersona();
  const navigate = useNavigate();
  const action = useAction();
  const stamp = Date.now().toString().slice(-6);
  const [v, setV] = useState({ id: `B-${stamp}`, gtin: "09506000134352", lot: `LOT-${stamp}`, product: "Organic tomatoes", quantity: 1000, unit: "kg" });
  const set = (k: keyof typeof v) => (e: React.ChangeEvent<HTMLInputElement>) =>
    setV({ ...v, [k]: k === "quantity" ? Number(e.target.value) : e.target.value });
  return (
    <Card title="Produce a batch">
      <form
        className="form"
        onSubmit={(e) => {
          e.preventDefault();
          void action.run(() => api.createBatch(v), `Batch ${v.id} created.`, () => navigate(`/batches/${v.id}`));
        }}
      >
        <Field label="Batch ID">
          <input value={v.id} onChange={set("id")} required />
        </Field>
        <Field label="GTIN">
          <input value={v.gtin} onChange={set("gtin")} pattern="\d{8}|\d{12,14}" required />
        </Field>
        <Field label="Lot">
          <input value={v.lot} onChange={set("lot")} required />
        </Field>
        <Field label="Product">
          <input value={v.product} onChange={set("product")} required />
        </Field>
        <Field label="Quantity">
          <input type="number" min="0" step="any" value={v.quantity} onChange={set("quantity")} required />
        </Field>
        <Field label="Unit">
          <input value={v.unit} onChange={set("unit")} required />
        </Field>
        <button disabled={action.busy}>{action.busy ? "Submitting…" : "Create batch"}</button>
      </form>
      <Notice state={action} />
    </Card>
  );
}
