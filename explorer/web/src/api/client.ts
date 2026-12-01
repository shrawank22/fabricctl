import type { Block, BlockSummary, ChainInfo, Chaincode, ConfigSummary, Tx } from "./types";

/** Error carrying the API's error message and HTTP status. */
export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

async function get<T>(path: string): Promise<T> {
  const res = await fetch(`/api${path}`);
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError((body as { error?: string }).error ?? res.statusText, res.status);
  return body as T;
}

const ch = (c: string) => `/channels/${encodeURIComponent(c)}`;

export const api = {
  channels: () => get<ChainInfo[]>("/channels"),
  info: (c: string) => get<ChainInfo>(ch(c)),
  blocks: (c: string, before = 0, limit = 20) => get<BlockSummary[]>(`${ch(c)}/blocks?before=${before}&limit=${limit}`),
  block: (c: string, n: number) => get<Block>(`${ch(c)}/blocks/${n}`),
  transaction: (c: string, id: string) => get<Tx>(`${ch(c)}/transactions/${encodeURIComponent(id)}`),
  chaincodes: (c: string) => get<Chaincode[]>(`${ch(c)}/chaincodes`),
  config: (c: string) => get<ConfigSummary>(`${ch(c)}/config`),
  eventsUrl: (c: string) => `/api${ch(c)}/events`,
};
