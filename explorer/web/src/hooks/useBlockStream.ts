import { useEffect, useState } from "react";
import { api } from "../api/client";
import type { BlockSummary } from "../api/types";

/** Subscribes to new blocks of a channel (server-sent events); newest first, capped. */
export function useBlockStream(channel: string, cap = 20): BlockSummary[] {
  const [blocks, setBlocks] = useState<BlockSummary[]>([]);
  useEffect(() => {
    setBlocks([]);
    const es = new EventSource(api.eventsUrl(channel));
    es.addEventListener("block", (e) => {
      const b = JSON.parse((e as MessageEvent).data) as BlockSummary;
      setBlocks((prev) => [b, ...prev.filter((x) => x.number !== b.number)].slice(0, cap));
    });
    return () => es.close();
  }, [channel, cap]);
  return blocks;
}
