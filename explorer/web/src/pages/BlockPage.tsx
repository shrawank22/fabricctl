import { Link, useParams } from "react-router-dom";
import { api } from "../api/client";
import { Card, Hash, Loading, Time } from "../components/common";
import { TxTable } from "../components/TxTable";
import { useApi } from "../hooks/useApi";

export function BlockPage() {
  const { channel = "", n = "0" } = useParams();
  const num = Number(n);
  const block = useApi(() => api.block(channel, num), [channel, num]);
  const b = block.data;
  return (
    <Card
      title={`Block #${num}`}
      actions={
        <div className="pager">
          {num > 0 && <Link to={`/${channel}/blocks/${num - 1}`}>← #{num - 1}</Link>}
          <Link to={`/${channel}/blocks/${num + 1}`}>#{num + 1} →</Link>
        </div>
      }
    >
      <Loading {...block} />
      {b && (
        <>
          <dl className="kv">
            <dt>Data hash</dt>
            <dd>
              <Hash value={b.dataHash} n={64} />
            </dd>
            <dt>Previous hash</dt>
            <dd>
              <Hash value={b.previousHash} n={64} />
            </dd>
            <dt>Time</dt>
            <dd>
              <Time value={b.timestamp} />
            </dd>
            <dt>Size</dt>
            <dd>{b.sizeBytes} bytes</dd>
          </dl>
          <TxTable channel={channel} txs={b.transactions} />
        </>
      )}
    </Card>
  );
}
