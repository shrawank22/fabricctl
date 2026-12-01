import { useState } from "react";
import type { Batch } from "../../api/types";
import { Field, Notice } from "../../components/ui";
import { tradingMSPs } from "../../config/personas";
import { usePersona } from "../../context/PersonaContext";
import { sha256Hex } from "../../hooks/sha256";
import { useAction } from "../../hooks/useAction";

interface ActionProps {
  batch: Batch;
  onDone: () => void;
}

/** Owner proposes a custody transfer; the price goes to the pair's private collection. */
export function TransferForm({ batch, onDone }: ActionProps) {
  const { api, persona } = usePersona();
  const action = useAction();
  const [to, setTo] = useState(tradingMSPs.find((m) => m !== persona.msp) ?? "");
  const [price, setPrice] = useState(1000);
  const [currency, setCurrency] = useState("EUR");
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(() => api.proposeTransfer(batch.id, to, { price, currency }), `Transfer to ${to} proposed.`, onDone);
      }}
    >
      <Field label="To">
        <select value={to} onChange={(e) => setTo(e.target.value)}>
          {tradingMSPs.filter((m) => m !== persona.msp).map((m) => (
            <option key={m}>{m}</option>
          ))}
        </select>
      </Field>
      <Field label="Price (private)">
        <input type="number" min="0" step="any" value={price} onChange={(e) => setPrice(Number(e.target.value))} />
      </Field>
      <Field label="Currency">
        <input value={currency} onChange={(e) => setCurrency(e.target.value)} size={4} />
      </Field>
      <button disabled={action.busy}>Propose transfer</button>
      <Notice state={action} />
    </form>
  );
}

/** Receiver accepts by presenting the same terms (their hash must match the proposal). */
export function AcceptForm({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  const [price, setPrice] = useState(0);
  const [currency, setCurrency] = useState("EUR");
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(() => api.acceptTransfer(batch.id, { price, currency }), "Custody transferred to you.", onDone);
      }}
    >
      <p className="muted">
        Enter the terms agreed with {batch.owner}. Only their hash is public (<code>{batch.pendingTransfer?.termsHash.slice(0, 12)}…</code>).
      </p>
      <Field label="Agreed price">
        <input type="number" min="0" step="any" value={price} onChange={(e) => setPrice(Number(e.target.value))} />
      </Field>
      <Field label="Currency">
        <input value={currency} onChange={(e) => setCurrency(e.target.value)} size={4} />
      </Field>
      <button disabled={action.busy}>Accept custody</button>
      <Notice state={action} />
    </form>
  );
}

export function CancelButton({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  return (
    <div className="row">
      <button className="secondary" disabled={action.busy} onClick={() => void action.run(() => api.cancelTransfer(batch.id), "Transfer cancelled.", onDone)}>
        Cancel transfer
      </button>
      <Notice state={action} />
    </div>
  );
}

/** Split into two child batches. */
export function SplitForm({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  const [a, setA] = useState(Math.round(batch.quantity / 2));
  const children = [
    { id: `${batch.id}-A`, quantity: a },
    { id: `${batch.id}-B`, quantity: batch.quantity - a },
  ];
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(() => api.split(batch.id, children), `Split into ${children[0].id} and ${children[1].id}.`, onDone);
      }}
    >
      <Field label={`${children[0].id} (${batch.unit})`}>
        <input type="number" min="0" max={batch.quantity} value={a} onChange={(e) => setA(Number(e.target.value))} />
      </Field>
      <span className="muted">
        {children[1].id}: {children[1].quantity} {batch.unit}
      </span>
      <button disabled={action.busy}>Split</button>
      <Notice state={action} />
    </form>
  );
}

/** Logistics milestone or sensor finding; raw IoT data stays off-chain (hash + URI only). */
export function ShipmentForm({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  const [type, setType] = useState("IN_TRANSIT");
  const [location, setLocation] = useState("");
  const [file, setFile] = useState<File | null>(null);
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(
          async () =>
            api.shipmentEvent(batch.id, {
              type,
              location,
              eventTime: new Date().toISOString(),
              dataHash: file ? await sha256Hex(file) : undefined,
              uri: file ? `file://${file.name}` : undefined,
            }),
          `${type} recorded.`,
          onDone,
        );
      }}
    >
      <Field label="Event">
        <select value={type} onChange={(e) => setType(e.target.value)}>
          {["PICKED_UP", "IN_TRANSIT", "TEMP_EXCURSION", "ARRIVED", "DELIVERED_TO_STORE"].map((t) => (
            <option key={t}>{t}</option>
          ))}
        </select>
      </Field>
      <Field label="Location">
        <input value={location} onChange={(e) => setLocation(e.target.value)} required />
      </Field>
      <Field label="Sensor log (hashed locally)">
        <input type="file" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
      </Field>
      <button disabled={action.busy}>Record event</button>
      <Notice state={action} />
    </form>
  );
}

export function InspectionForm({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  const [result, setResult] = useState("PASS");
  const [notes, setNotes] = useState("");
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(() => api.inspection(batch.id, { result, notes }), `Inspection ${result} recorded.`, onDone);
      }}
    >
      <Field label="Result">
        <select value={result} onChange={(e) => setResult(e.target.value)}>
          <option>PASS</option>
          <option>FAIL</option>
        </select>
      </Field>
      <Field label="Notes">
        <input value={notes} onChange={(e) => setNotes(e.target.value)} />
      </Field>
      <button disabled={action.busy}>Record inspection</button>
      <Notice state={action} />
    </form>
  );
}

/** Anchor a document: the SHA-256 is computed in the browser; the file is never uploaded. */
export function DocumentForm({ batch, onDone }: ActionProps) {
  const { api } = usePersona();
  const action = useAction();
  const [kind, setKind] = useState("certificate-of-origin");
  const [file, setFile] = useState<File | null>(null);
  const [uri, setUri] = useState("");
  return (
    <form
      className="form inline"
      onSubmit={(e) => {
        e.preventDefault();
        if (!file) return;
        void action.run(
          async () => api.document(batch.id, { kind, sha256: await sha256Hex(file), uri: uri || `file://${file.name}` }),
          "Document hash anchored on the ledger (the file stayed on your machine).",
          onDone,
        );
      }}
    >
      <Field label="Kind">
        <input value={kind} onChange={(e) => setKind(e.target.value)} />
      </Field>
      <Field label="File">
        <input type="file" onChange={(e) => setFile(e.target.files?.[0] ?? null)} required />
      </Field>
      <Field label="Where it is stored (URI)">
        <input value={uri} onChange={(e) => setUri(e.target.value)} placeholder="s3://… or https://…" />
      </Field>
      <button disabled={action.busy || !file}>Anchor hash</button>
      <Notice state={action} />
    </form>
  );
}
