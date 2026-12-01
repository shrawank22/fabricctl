// Types mirror the JSON of fabric-explorer's REST API (internal/explorer).

export interface ChainInfo {
  channel: string;
  height: number;
  currentBlockHash: string;
}

export interface BlockSummary {
  number: number;
  dataHash: string;
  previousHash: string;
  txCount: number;
  timestamp?: string;
  isConfig: boolean;
  sizeBytes: number;
}

export interface KVWrite {
  namespace: string;
  key: string;
  delete?: boolean;
  valueSize: number;
  private?: boolean;
}

export interface Consenter {
  id: number;
  host: string;
  port: number;
  msp: string;
}

export interface ConfigSummary {
  sequence: number;
  applicationOrgs: string[];
  ordererOrgs: string[];
  consenters: Consenter[] | null;
  consensusType: string;
}

export interface Tx {
  id: string;
  type: string;
  timestamp?: string;
  creatorMSP: string;
  creatorCN?: string;
  chaincode?: string;
  function?: string;
  args?: string[];
  validation: string;
  endorsers?: string[];
  writes?: KVWrite[];
  reads: number;
  block: number;
  config?: ConfigSummary;
}

export interface Block extends BlockSummary {
  transactions: Tx[];
}

export interface Chaincode {
  name: string;
  version: string;
  sequence: number;
  initRequired: boolean;
  collections: number;
}
