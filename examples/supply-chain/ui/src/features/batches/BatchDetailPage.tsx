import { Link, useParams } from "react-router-dom";
import { Card, Loading, StatusBadge } from "../../components/ui";
import { publicPersona } from "../../config/personas";
import { usePersona } from "../../context/PersonaContext";
import { createApi } from "../../api/client";
import { useAsync } from "../../hooks/useAsync";
import { AcceptForm, CancelButton, DocumentForm, InspectionForm, ShipmentForm, SplitForm, TransferForm } from "./actions";
import { ProvenanceTimeline } from "./ProvenanceTimeline";
import { TermsPanel } from "./TermsPanel";

/** One batch: state, the actions available to the acting identity, and its provenance. */
export function BatchDetailPage() {
  const { id = "" } = useParams();
  const { api, persona } = usePersona();
  const prov = useAsync(() => api.provenance(id), [api, id]);
  const p = prov.data;
  const b = p?.batch;
  const isOwner = b?.owner === persona.msp;
  const isReceiver = b?.pendingTransfer?.to === persona.msp;
  const qr = b ? createApi(publicPersona).publicQrUrl(b.gtin, b.lot) : "";
  return (
    <>
      <Loading {...prov} />
      {b && p && (
        <>
          <Card title={`Batch ${b.id}`} actions={<button onClick={prov.reload}>Refresh</button>}>
            <div className="grid2">
              <dl className="kv">
                <dt>Product</dt>
                <dd>{b.product}</dd>
                <dt>GTIN / lot</dt>
                <dd>
                  {b.gtin} / {b.lot}
                </dd>
                <dt>Quantity</dt>
                <dd>
                  {b.quantity} {b.unit}
                </dd>
                <dt>Owner</dt>
                <dd>{b.owner}</dd>
                <dt>Status</dt>
                <dd>
                  <StatusBadge status={b.status} /> {p.recalled && <span className="badge s-recalled">RECALLED</span>}
                </dd>
                {b.pendingTransfer && (
                  <>
                    <dt>Pending transfer</dt>
                    <dd>to {b.pendingTransfer.to}</dd>
                  </>
                )}
                {(b.children ?? []).length > 0 && (
                  <>
                    <dt>Derived batches</dt>
                    <dd>
                      {b.children!.map((c) => (
                        <Link key={c} to={`/batches/${encodeURIComponent(c)}`}>
                          {c}{" "}
                        </Link>
                      ))}
                    </dd>
                  </>
                )}
              </dl>
              <div className="qr">
                <img src={qr} alt="QR code of the public trace" width={128} height={128} />
                <Link to={`/trace?gtin=${b.gtin}&lot=${encodeURIComponent(b.lot)}`}>Consumer view</Link>
              </div>
            </div>
          </Card>
          <Card title="Actions">
            <p className="muted">
              Shown as {persona.label}. The chaincode enforces every rule; refused actions show its reason.
            </p>
            {isOwner && b.status === "ACTIVE" && (
              <>
                <h3>Transfer custody</h3>
                <TransferForm batch={b} onDone={prov.reload} />
                <h3>Split</h3>
                <SplitForm batch={b} onDone={prov.reload} />
              </>
            )}
            {isReceiver && (
              <>
                <h3>Accept transfer</h3>
                <AcceptForm batch={b} onDone={prov.reload} />
              </>
            )}
            {isOwner && b.pendingTransfer && <CancelButton batch={b} onDone={prov.reload} />}
            <h3>Shipment event</h3>
            <ShipmentForm batch={b} onDone={prov.reload} />
            <h3>Inspection</h3>
            <InspectionForm batch={b} onDone={prov.reload} />
            <h3>Anchor a document</h3>
            <DocumentForm batch={b} onDone={prov.reload} />
          </Card>
          <Card title="Private commercial terms">
            <TermsPanel batchId={b.id} />
          </Card>
          <Card title="Provenance">
            <ProvenanceTimeline p={p} />
          </Card>
        </>
      )}
    </>
  );
}
