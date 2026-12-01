import type { Persona } from "../config/personas";
import type { Batch, ImpactedBatch, LotTrace, Provenance, Terms } from "./types";

/** API error carrying the chaincode's reason (as returned by the REST API). */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

async function request<T>(base: string, method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`${base}${path}`, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  const data = text ? JSON.parse(text) : undefined;
  if (!res.ok) throw new ApiError((data as { error?: string })?.error ?? res.statusText, res.status);
  return data as T;
}

/** Typed client for one persona's REST API (proxied under /api/<persona>). */
export function createApi(persona: Persona) {
  const base = `/api/${persona.id}`;
  const get = <T>(p: string) => request<T>(base, "GET", p);
  const post = <T>(p: string, body: unknown) => request<T>(base, "POST", p, body);
  const b = (id: string) => `/batches/${encodeURIComponent(id)}`;
  return {
    persona,
    eventsUrl: `${base}/events`,
    batchesByOwner: (msp: string) => get<Batch[]>(`/batches?owner=${encodeURIComponent(msp)}`),
    batchesByStatus: (status: string) => get<Batch[]>(`/batches?status=${status}`),
    batchesByLot: (gtin: string, lot: string) => get<Batch[]>(`/batches?gtin=${gtin}&lot=${encodeURIComponent(lot)}`),
    batch: (id: string) => get<Batch>(b(id)),
    provenance: (id: string) => get<Provenance>(`${b(id)}/provenance`),
    createBatch: (v: { id: string; gtin: string; lot: string; product: string; quantity: number; unit: string }) => post<Batch>("/batches", v),
    split: (id: string, children: { id: string; quantity: number }[]) => post<Batch[]>(`${b(id)}/split`, { children }),
    merge: (id: string, lot: string, parents: string[]) => post<Batch>("/batches/merge", { id, lot, parents }),
    proposeTransfer: (id: string, to: string, terms: Terms) => post<Batch>(`${b(id)}/transfer`, { to, terms }),
    acceptTransfer: (id: string, terms: Terms) => post<Batch>(`${b(id)}/accept`, { terms }),
    cancelTransfer: (id: string) => post<Batch>(`${b(id)}/cancel`, {}),
    terms: (id: string, partyA: string, partyB: string) => get<Terms>(`${b(id)}/terms?between=${partyA},${partyB}`),
    shipmentEvent: (id: string, v: { type: string; location: string; eventTime: string; dataHash?: string; uri?: string }) =>
      post(`${b(id)}/shipment-events`, v),
    inspection: (id: string, v: { result: string; certificateHash?: string; uri?: string; notes?: string }) =>
      post(`${b(id)}/inspections`, v),
    document: (id: string, v: { kind: string; sha256: string; uri: string }) => post(`${b(id)}/documents`, v),
    flagRecall: (gtin: string, lot: string, reason: string) => post("/recalls", { gtin, lot, reason }),
    clearRecall: (gtin: string, lot: string, reason: string) => post("/recalls/clear", { gtin, lot, reason }),
    recallImpact: (gtin: string, lot: string) => get<ImpactedBatch[]>(`/recalls/${gtin}/${encodeURIComponent(lot)}/impact`),
    publicTrace: (gtin: string, lot: string) => get<LotTrace>(`/public/01/${gtin}/10/${encodeURIComponent(lot)}`),
    publicQrUrl: (gtin: string, lot: string) => `${base}/public/qr/01/${gtin}/10/${encodeURIComponent(lot)}`,
  };
}

export type Api = ReturnType<typeof createApi>;
