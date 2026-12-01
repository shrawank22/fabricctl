import { useEffect, useState } from "react";
import type { ChaincodeEvent } from "../api/types";

/** Live chaincode events (server-sent events from the persona's REST API). */
export function useEvents(url: string, cap = 30): ChaincodeEvent[] {
  const [events, setEvents] = useState<ChaincodeEvent[]>([]);
  useEffect(() => {
    const es = new EventSource(url);
    es.addEventListener("chaincode", (e) => {
      const ev = JSON.parse((e as MessageEvent).data) as ChaincodeEvent;
      setEvents((prev) => [ev, ...prev].slice(0, cap));
    });
    return () => es.close();
  }, [url, cap]);
  return events;
}
