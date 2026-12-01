import { Link } from "react-router-dom";
import { BatchTable } from "../../components/BatchTable";
import { Card, Loading } from "../../components/ui";
import { usePersona } from "../../context/PersonaContext";
import { useAsync } from "../../hooks/useAsync";

/** Batches held by the acting org, and transfers waiting for its acceptance. */
export function MyBatchesPage() {
  const { api, persona } = usePersona();
  const mine = useAsync(() => api.batchesByOwner(persona.msp), [api]);
  const pending = useAsync(() => api.batchesByStatus("IN_TRANSFER"), [api]);
  const incoming = (pending.data ?? []).filter((b) => b.pendingTransfer?.to === persona.msp);
  const active = (mine.data ?? []).filter((b) => b.status === "ACTIVE" || b.status === "IN_TRANSFER");
  const history = (mine.data ?? []).filter((b) => b.status === "SPLIT" || b.status === "MERGED");
  return (
    <>
      <Card title={`Incoming transfers for ${persona.msp}`} actions={<button onClick={pending.reload}>Refresh</button>}>
        <Loading {...pending} />
        <BatchTable batches={incoming} empty="Nothing waiting for your acceptance." />
        {incoming.length > 0 && <p className="muted">Open a batch to accept it with the agreed terms.</p>}
      </Card>
      <Card
        title={`Batches held by ${persona.msp}`}
        actions={
          <div className="row">
            <button onClick={mine.reload}>Refresh</button>
            <Link className="button" to="/batches/new">
              Produce batch
            </Link>
          </div>
        }
      >
        <Loading {...mine} />
        <BatchTable batches={active} empty="You hold no active batches." />
      </Card>
      {history.length > 0 && (
        <Card title="Split or merged (history)">
          <BatchTable batches={history} />
        </Card>
      )}
    </>
  );
}
