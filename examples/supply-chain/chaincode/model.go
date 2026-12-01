package main

// Document types stored in the world state. Every document carries docType so CouchDB rich
// queries (with the indexes in META-INF) can select by type and field.
const (
	docBatch      = "batch"
	docCustody    = "custody"
	docShipment   = "shipmentEvent"
	docInspection = "inspection"
	docDocument   = "document"
	docRecall     = "recall"
)

// Batch statuses.
const (
	StatusActive     = "ACTIVE"
	StatusInTransfer = "IN_TRANSFER"
	StatusSplit      = "SPLIT"  // fully divided into child batches
	StatusMerged     = "MERGED" // consumed into a merged batch
)

// Batch is a product lot (or part of one) identified GS1-style by GTIN + lot number.
type Batch struct {
	DocType   string           `json:"docType"`
	ID        string           `json:"id"`
	GTIN      string           `json:"gtin"`
	Lot       string           `json:"lot"`
	Serials   []string         `json:"serials,omitempty" metadata:",optional"`
	Product   string           `json:"product"`
	Quantity  float64          `json:"quantity"`
	Unit      string           `json:"unit"`
	Owner     string           `json:"owner"` // MSP ID of the current custodian
	Status    string           `json:"status"`
	Parents   []string         `json:"parents,omitempty" metadata:",optional"`  // lineage: batches this one came from
	Children  []string         `json:"children,omitempty" metadata:",optional"` // lineage: batches derived from this one
	Pending   *PendingTransfer `json:"pendingTransfer,omitempty" metadata:",optional"`
	CreatedAt string           `json:"createdAt"`
	UpdatedAt string           `json:"updatedAt"`
}

// PendingTransfer is a proposed custody transfer awaiting the receiver's acceptance.
type PendingTransfer struct {
	To         string `json:"to"`
	TermsHash  string `json:"termsHash"`  // sha256 of the private commercial terms
	Collection string `json:"collection"` // private data collection of the trading pair
	ProposedAt string `json:"proposedAt"`
}

// CustodyRecord documents one completed change of custody.
type CustodyRecord struct {
	DocType    string `json:"docType"`
	BatchID    string `json:"batchID"`
	From       string `json:"from"`
	To         string `json:"to"`
	TermsHash  string `json:"termsHash"`
	Collection string `json:"collection"`
	At         string `json:"at"`
	TxID       string `json:"txID"`
}

// ShipmentEvent is a logistics milestone or sensor finding. Raw IoT readings stay off-chain:
// only their hash and a URI are recorded.
type ShipmentEvent struct {
	DocType    string `json:"docType"`
	BatchID    string `json:"batchID"`
	Type       string `json:"type"` // PICKED_UP | IN_TRANSIT | ARRIVED | TEMP_EXCURSION | ...
	Location   string `json:"location"`
	EventTime  string `json:"eventTime"` // as reported by the device/operator
	DataHash   string `json:"dataHash,omitempty" metadata:",optional"`
	URI        string `json:"uri,omitempty" metadata:",optional"`
	RecordedBy string `json:"recordedBy"`
	RecordedAt string `json:"recordedAt"`
	TxID       string `json:"txID"`
}

// Inspection is a quality inspection or certificate issued for a batch.
type Inspection struct {
	DocType         string `json:"docType"`
	BatchID         string `json:"batchID"`
	Result          string `json:"result"` // PASS | FAIL
	CertificateHash string `json:"certificateHash,omitempty" metadata:",optional"`
	URI             string `json:"uri,omitempty" metadata:",optional"`
	Notes           string `json:"notes,omitempty" metadata:",optional"`
	Inspector       string `json:"inspector"`
	Org             string `json:"org"`
	At              string `json:"at"`
	TxID            string `json:"txID"`
}

// Document anchors an off-chain document (invoice, certificate PDF, sensor log) by hash.
type Document struct {
	DocType string `json:"docType"`
	BatchID string `json:"batchID"`
	Kind    string `json:"kind"`
	SHA256  string `json:"sha256"`
	URI     string `json:"uri"`
	AddedBy string `json:"addedBy"`
	AddedAt string `json:"addedAt"`
	TxID    string `json:"txID"`
}

// Recall flags every batch of a lot (and, through lineage, everything derived from it).
type Recall struct {
	DocType   string `json:"docType"`
	GTIN      string `json:"gtin"`
	Lot       string `json:"lot"`
	Active    bool   `json:"active"`
	Reason    string `json:"reason"`
	FlaggedBy string `json:"flaggedBy"`
	At        string `json:"at"`
}

// Terms are the private commercial terms of a transfer (never on the public ledger).
type Terms struct {
	Price    float64 `json:"price"`
	Currency string  `json:"currency"`
	Note     string  `json:"note,omitempty" metadata:",optional"`
}

// HistoryEntry is one version of a batch from the ledger history.
type HistoryEntry struct {
	TxID      string `json:"txID"`
	Timestamp string `json:"timestamp"`
	Owner     string `json:"owner,omitempty" metadata:",optional"`
	Status    string `json:"status,omitempty" metadata:",optional"`
	IsDelete  bool   `json:"isDelete"`
}

// Provenance is the full story of a batch.
type Provenance struct {
	Batch       *Batch          `json:"batch"`
	Recalled    bool            `json:"recalled"`
	RecallInfo  []*Recall       `json:"recalls,omitempty" metadata:",optional"`
	History     []HistoryEntry  `json:"history" metadata:",optional"`
	Custody     []CustodyRecord `json:"custody" metadata:",optional"`
	Shipments   []ShipmentEvent `json:"shipments" metadata:",optional"`
	Inspections []Inspection    `json:"inspections" metadata:",optional"`
	Documents   []Document      `json:"documents" metadata:",optional"`
	Ancestors   []*Batch        `json:"ancestors,omitempty" metadata:",optional"` // lineage walk up to the origin lots
}

// ImpactedBatch is a batch affected by a recall.
type ImpactedBatch struct {
	ID       string  `json:"id"`
	Lot      string  `json:"lot"`
	Product  string  `json:"product"`
	Owner    string  `json:"owner"`
	Status   string  `json:"status"`
	Quantity float64 `json:"quantity"`
	Depth    int     `json:"depth"` // 0 = the recalled lot itself
}

// LotTrace is the public, consumer-facing view of a lot (no private terms, no internals).
type LotTrace struct {
	GTIN     string        `json:"gtin"`
	Lot      string        `json:"lot"`
	Recalled bool          `json:"recalled"`
	Reason   string        `json:"recallReason,omitempty" metadata:",optional"`
	Batches  []PublicBatch `json:"batches"`
}

// PublicBatch is a batch as shown to consumers.
type PublicBatch struct {
	ID          string          `json:"id"`
	Product     string          `json:"product"`
	Status      string          `json:"status"`
	Custodians  []string        `json:"custodians"`
	Shipments   []ShipmentEvent `json:"shipments" metadata:",optional"`
	Inspections []string        `json:"inspections" metadata:",optional"` // "PASS by RegulatorMSP at ..."
	Origins     []string        `json:"origins,omitempty" metadata:",optional"`
}
