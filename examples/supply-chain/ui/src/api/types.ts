// Mirrors the chaincode's JSON documents (examples/supply-chain/chaincode/model.go).

export type BatchStatus = "ACTIVE" | "IN_TRANSFER" | "SPLIT" | "MERGED";

export interface PendingTransfer {
  to: string;
  termsHash: string;
  collection: string;
  proposedAt: string;
}

export interface Batch {
  id: string;
  gtin: string;
  lot: string;
  product: string;
  quantity: number;
  unit: string;
  owner: string;
  status: BatchStatus;
  parents?: string[];
  children?: string[];
  pendingTransfer?: PendingTransfer;
  createdAt: string;
  updatedAt: string;
}

export interface CustodyRecord {
  from: string;
  to: string;
  termsHash: string;
  at: string;
  txID: string;
}

export interface ShipmentEvent {
  type: string;
  location: string;
  eventTime: string;
  dataHash?: string;
  uri?: string;
  recordedBy: string;
  recordedAt: string;
}

export interface Inspection {
  result: "PASS" | "FAIL";
  certificateHash?: string;
  uri?: string;
  notes?: string;
  org: string;
  at: string;
}

export interface DocumentRef {
  kind: string;
  sha256: string;
  uri: string;
  addedBy: string;
  addedAt: string;
}

export interface Recall {
  gtin: string;
  lot: string;
  active: boolean;
  reason: string;
  flaggedBy: string;
  at: string;
}

export interface HistoryEntry {
  txID: string;
  timestamp: string;
  owner?: string;
  status?: string;
}

export interface Provenance {
  batch: Batch;
  recalled: boolean;
  recalls?: Recall[];
  history?: HistoryEntry[];
  custody?: CustodyRecord[];
  shipments?: ShipmentEvent[];
  inspections?: Inspection[];
  documents?: DocumentRef[];
  ancestors?: Batch[];
}

export interface ImpactedBatch {
  id: string;
  lot: string;
  product: string;
  owner: string;
  status: string;
  quantity: number;
  depth: number;
}

export interface Terms {
  price: number;
  currency: string;
  note?: string;
}

export interface LotTrace {
  gtin: string;
  lot: string;
  recalled: boolean;
  recallReason?: string;
  batches: {
    id: string;
    product: string;
    status: string;
    custodians: string[];
    shipments?: ShipmentEvent[];
    inspections?: string[];
    origins?: string[];
  }[];
}

export interface ChaincodeEvent {
  name: string;
  block: number;
  txID: string;
  payload: unknown;
}
