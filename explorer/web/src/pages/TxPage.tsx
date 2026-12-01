import { Link, useParams } from "react-router-dom";
import { api } from "../api/client";
import { Card, Hash, Loading, Status, Time } from "../components/common";
import { ConfigView } from "../components/ConfigView";
import { useApi } from "../hooks/useApi";

export function TxPage() {
  const { channel = "", id = "" } = useParams();
  const tx = useApi(() => api.transaction(channel, id), [channel, id]);
  const t = tx.data;
  return (
    <Card title="Transaction">
      <Loading {...tx} />
      {t && (
        <>
          <dl className="kv">
            <dt>ID</dt>
            <dd>
              <Hash value={t.id} n={64} />
            </dd>
            <dt>Block</dt>
            <dd>
              <Link to={`/${channel}/blocks/${t.block}`}>#{t.block}</Link>
            </dd>
            <dt>Type</dt>
            <dd>{t.type}</dd>
            <dt>Validation</dt>
            <dd>
              <Status ok={t.validation === "VALID"}>{t.validation}</Status>
            </dd>
            <dt>Creator</dt>
            <dd>
              {t.creatorMSP} {t.creatorCN && <span className="muted">({t.creatorCN})</span>}
            </dd>
            <dt>Time</dt>
            <dd>
              <Time value={t.timestamp} />
            </dd>
            {t.chaincode && (
              <>
                <dt>Chaincode</dt>
                <dd>
                  {t.chaincode}.{t.function}({(t.args ?? []).map((a) => JSON.stringify(a)).join(", ")})
                </dd>
                <dt>Endorsed by</dt>
                <dd>{(t.endorsers ?? []).join(", ")}</dd>
                <dt>Reads</dt>
                <dd>{t.reads} keys</dd>
              </>
            )}
          </dl>
          {t.writes && t.writes.length > 0 && (
            <>
              <h3>Writes</h3>
              <table>
                <thead>
                  <tr>
                    <th>Namespace</th>
                    <th>Key</th>
                    <th>Value</th>
                  </tr>
                </thead>
                <tbody>
                  {t.writes.map((w, i) => (
                    <tr key={i}>
                      <td>{w.namespace}</td>
                      <td>
                        <code>{w.key}</code> {w.private && <span className="badge info">private (hash)</span>}
                      </td>
                      <td>{w.delete ? "deleted" : w.private ? "—" : `${w.valueSize} bytes`}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </>
          )}
          {t.config && <ConfigView config={t.config} />}
        </>
      )}
    </Card>
  );
}
