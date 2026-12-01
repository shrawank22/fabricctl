import { useState } from "react";
import { useParams } from "react-router-dom";
import { api } from "../api/client";
import { BlockTable } from "../components/BlockTable";
import { Card, Loading } from "../components/common";
import { useApi } from "../hooks/useApi";

const PAGE = 20;

export function BlocksPage() {
  const { channel = "" } = useParams();
  const [before, setBefore] = useState(0);
  const blocks = useApi(() => api.blocks(channel, before, PAGE), [channel, before]);
  const list = blocks.data ?? [];
  const last = list[list.length - 1];
  return (
    <Card
      title="Blocks"
      actions={
        <div className="pager">
          <button disabled={before === 0} onClick={() => setBefore(0)}>
            Newest
          </button>
          <button disabled={!last || last.number === 0} onClick={() => last && setBefore(last.number)}>
            Older →
          </button>
        </div>
      }
    >
      <Loading {...blocks} />
      <BlockTable channel={channel} blocks={list} />
    </Card>
  );
}
