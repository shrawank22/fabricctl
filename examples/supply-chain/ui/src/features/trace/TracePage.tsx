import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { createApi } from "../../api/client";
import type { LotTrace } from "../../api/types";
import { Card, Field, Notice } from "../../components/ui";
import { publicPersona } from "../../config/personas";
import { useAction } from "../../hooks/useAction";

/** Consumer view of a lot (what a QR code on the package opens): public data only. */
export function TracePage() {
  const [params] = useSearchParams();
  const pub = createApi(publicPersona);
  const [gtin, setGtin] = useState(params.get("gtin") ?? "09506000134352");
  const [lot, setLot] = useState(params.get("lot") ?? "");
  const [trace, setTrace] = useState<LotTrace | null>(null);
  const action = useAction();
  const lookup = () => void action.run(async () => setTrace(await pub.publicTrace(gtin, lot)), "");
  // Opened from a QR code / link with ?gtin=&lot=: look up immediately.
  useEffect(() => {
    if (params.get("lot")) lookup();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return (
    <Card title="Trace a product (public, no login)">
      <form className="form inline" onSubmit={(e) => (e.preventDefault(), lookup())}>
        <Field label="GTIN">
          <input value={gtin} onChange={(e) => setGtin(e.target.value)} />
        </Field>
        <Field label="Lot">
          <input value={lot} onChange={(e) => setLot(e.target.value)} required />
        </Field>
        <button>Trace</button>
      </form>
      {action.error && <Notice state={action} />}
      {trace && (
        <>
          {trace.recalled ? (
            <p className="notice error">
              RECALLED: {trace.recallReason}. Do not consume; return to the store.
            </p>
          ) : (
            <p className="notice ok">No active recall for this lot.</p>
          )}
          <img src={pub.publicQrUrl(gtin, lot)} alt="GS1 Digital Link QR code" width={140} height={140} />
          {trace.batches.map((b) => (
            <div key={b.id} className="trace">
              <h3>
                {b.product} <span className="muted">({b.id})</span>
              </h3>
              <p>
                <b>Journey:</b> {b.custodians.join(" → ")}
              </p>
              {(b.origins ?? []).length > 0 && (
                <p>
                  <b>Made from:</b> {b.origins!.join(", ")}
                </p>
              )}
              <ul>
                {(b.shipments ?? []).map((s, i) => (
                  <li key={i}>
                    {s.type} — {s.location} ({new Date(s.eventTime || s.recordedAt).toLocaleString()})
                  </li>
                ))}
                {(b.inspections ?? []).map((s, i) => (
                  <li key={`i${i}`}>Inspection: {s}</li>
                ))}
              </ul>
            </div>
          ))}
        </>
      )}
    </Card>
  );
}
