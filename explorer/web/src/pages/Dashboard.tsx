import { useParams } from "react-router-dom";
import { api } from "../api/client";
import { BlockTable } from "../components/BlockTable";
import { Card, Hash, Loading } from "../components/common";
import { ConfigView } from "../components/ConfigView";
import { useApi } from "../hooks/useApi";
import { useBlockStream } from "../hooks/useBlockStream";

export function Dashboard() {
  const { channel = "" } = useParams();
  const info = useApi(() => api.info(channel), [channel]);
  const recent = useApi(() => api.blocks(channel, 0, 10), [channel]);
  const chaincodes = useApi(() => api.chaincodes(channel), [channel]);
  const config = useApi(() => api.config(channel), [channel]);
  const live = useBlockStream(channel);
  // Live blocks first, then the initially loaded ones (deduplicated).
  const seen = new Set(live.map((b) => b.number));
  const blocks = [...live, ...(recent.data ?? []).filter((b) => !seen.has(b.number))].slice(0, 10);
  const height = Math.max(info.data?.height ?? 0, (live[0]?.number ?? -1) + 1);
  return (
    <>
      <div className="stats">
        <div className="stat">
          <span>Blocks</span>
          <b>{height}</b>
        </div>
        <div className="stat">
          <span>Chaincodes</span>
          <b>{chaincodes.data?.length ?? "…"}</b>
        </div>
        <div className="stat">
          <span>Organisations</span>
          <b>{config.data?.applicationOrgs.length ?? "…"}</b>
        </div>
        <div className="stat">
          <span>Consenters</span>
          <b>{config.data?.consenters?.length ?? "…"}</b>
        </div>
        <div className="stat">
          <span>Latest hash</span>
          <Hash value={info.data?.currentBlockHash ?? ""} />
        </div>
      </div>
      <Card title="Latest blocks" actions={<span className="live">● live</span>}>
        <Loading {...recent} />
        <BlockTable channel={channel} blocks={blocks} />
      </Card>
      {config.data && (
        <Card title="Channel configuration">
          <ConfigView config={config.data} />
        </Card>
      )}
    </>
  );
}
