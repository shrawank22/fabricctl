package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hyperledger/fabric-chaincode-go/v2/pkg/statebased"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// SupplyChainContract implements batch traceability with custody transfers, lineage, private
// commercial terms, inspections, off-chain document anchoring and recalls.
type SupplyChainContract struct {
	contractapi.Contract
}

var (
	gtinRE = regexp.MustCompile(`^\d{8}$|^\d{12,14}$`) // GTIN-8/12/13/14
	idRE   = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
	hexRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ---- keys and helpers ----

func batchKey(id string) string             { return "BATCH_" + id }
func recallKey(gtin, lot string) string     { return "RECALL_" + gtin + "|" + lot }
func termsKey(id string) string             { return "TERMS_" + id }
func eventKey(prefix, id, tx string) string { return prefix + "_" + id + "_" + tx }

// termsCollection returns the private data collection shared by exactly two trading
// partners (collections are defined pairwise in collections_config.json).
func termsCollection(a, b string) string {
	pair := []string{a, b}
	sort.Strings(pair)
	return "terms" + strings.TrimSuffix(pair[0], "MSP") + strings.TrimSuffix(pair[1], "MSP")
}

func txTime(ctx contractapi.TransactionContextInterface) (string, error) {
	ts, err := ctx.GetStub().GetTxTimestamp()
	if err != nil {
		return "", err
	}
	return ts.AsTime().UTC().Format(time.RFC3339), nil
}

func put(ctx contractapi.TransactionContextInterface, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ctx.GetStub().PutState(key, data)
}

func emit(ctx contractapi.TransactionContextInterface, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ctx.GetStub().SetEvent(name, data)
}

// setOwnerPolicy sets the batch key's state-based endorsement policy: changes to the batch
// require endorsement by ALL listed orgs' peers, in addition to the chaincode policy.
func setOwnerPolicy(ctx contractapi.TransactionContextInterface, id string, msps ...string) error {
	ep, err := statebased.NewStateEP(nil)
	if err != nil {
		return err
	}
	if err := ep.AddOrgs(statebased.RoleTypePeer, msps...); err != nil {
		return err
	}
	pol, err := ep.Policy()
	if err != nil {
		return err
	}
	return ctx.GetStub().SetStateValidationParameter(batchKey(id), pol)
}

func (s *SupplyChainContract) getBatch(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	data, err := ctx.GetStub().GetState(batchKey(id))
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("batch %q does not exist", id)
	}
	var b Batch
	return &b, json.Unmarshal(data, &b)
}

func (s *SupplyChainContract) saveBatch(ctx contractapi.TransactionContextInterface, b *Batch) error {
	now, err := txTime(ctx)
	if err != nil {
		return err
	}
	b.UpdatedAt = now
	return put(ctx, batchKey(b.ID), b)
}

func validateNewBatch(id, gtin, lot string, quantity float64) error {
	switch {
	case !idRE.MatchString(id):
		return fmt.Errorf("invalid batch id %q", id)
	case !gtinRE.MatchString(gtin):
		return fmt.Errorf("invalid GTIN %q (8, 12, 13 or 14 digits)", gtin)
	case !idRE.MatchString(lot):
		return fmt.Errorf("invalid lot %q", lot)
	case quantity <= 0:
		return errors.New("quantity must be positive")
	}
	return nil
}

// ---- lifecycle ----

// CreateBatch registers a newly produced batch. Manufacturer production staff only.
func (s *SupplyChainContract) CreateBatch(ctx contractapi.TransactionContextInterface, id, gtin, lot, product string, quantity float64, unit string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require(ManufacturerMSP, RoleProduction); err != nil {
		return nil, err
	}
	if err := validateNewBatch(id, gtin, lot, quantity); err != nil {
		return nil, err
	}
	if existing, _ := ctx.GetStub().GetState(batchKey(id)); existing != nil {
		return nil, fmt.Errorf("batch %q already exists", id)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	b := &Batch{DocType: docBatch, ID: id, GTIN: gtin, Lot: lot, Product: product, Quantity: quantity, Unit: unit,
		Owner: c.MSP, Status: StatusActive, CreatedAt: now, UpdatedAt: now}
	if err := put(ctx, batchKey(id), b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "BatchCreated", b)
}

// ChildSpec describes one output batch of a split.
type ChildSpec struct {
	ID       string  `json:"id"`
	Quantity float64 `json:"quantity"`
}

// SplitBatch divides a batch into child batches (same GTIN and lot) that keep a lineage link
// to the parent. Owner only.
func (s *SupplyChainContract) SplitBatch(ctx contractapi.TransactionContextInterface, parentID string, children []ChildSpec) ([]*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.getBatch(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if p.Owner != c.MSP || p.Status != StatusActive {
		return nil, fmt.Errorf("only the owner (%s) can split an active batch (status %s)", p.Owner, p.Status)
	}
	if len(children) < 2 {
		return nil, errors.New("a split needs at least two children")
	}
	total := 0.0
	for _, ch := range children {
		total += ch.Quantity
	}
	if total > p.Quantity+1e-9 {
		return nil, fmt.Errorf("children total %.3f exceeds parent quantity %.3f", total, p.Quantity)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	var out []*Batch
	for _, ch := range children {
		if err := validateNewBatch(ch.ID, p.GTIN, p.Lot, ch.Quantity); err != nil {
			return nil, err
		}
		if existing, _ := ctx.GetStub().GetState(batchKey(ch.ID)); existing != nil {
			return nil, fmt.Errorf("batch %q already exists", ch.ID)
		}
		b := &Batch{DocType: docBatch, ID: ch.ID, GTIN: p.GTIN, Lot: p.Lot, Product: p.Product, Quantity: ch.Quantity,
			Unit: p.Unit, Owner: p.Owner, Status: StatusActive, Parents: []string{p.ID}, CreatedAt: now, UpdatedAt: now}
		if err := put(ctx, batchKey(b.ID), b); err != nil {
			return nil, err
		}
		if err := setOwnerPolicy(ctx, b.ID, b.Owner); err != nil {
			return nil, err
		}
		p.Children = append(p.Children, b.ID)
		out = append(out, b)
	}
	p.Quantity -= total
	if p.Quantity <= 1e-9 {
		p.Status = StatusSplit
	}
	if err := s.saveBatch(ctx, p); err != nil {
		return nil, err
	}
	return out, emit(ctx, "BatchSplit", map[string]any{"parent": p.ID, "children": p.Children})
}

// MergeBatch combines batches of the same GTIN owned by the caller into a new batch with its
// own lot number, preserving lineage to every input.
func (s *SupplyChainContract) MergeBatch(ctx contractapi.TransactionContextInterface, newID, newLot string, parentIDs []string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if len(parentIDs) < 2 {
		return nil, errors.New("a merge needs at least two input batches")
	}
	var parents []*Batch
	total := 0.0
	for _, id := range parentIDs {
		p, err := s.getBatch(ctx, id)
		if err != nil {
			return nil, err
		}
		if p.Owner != c.MSP || p.Status != StatusActive {
			return nil, fmt.Errorf("batch %s: only its owner can merge an active batch", id)
		}
		if len(parents) > 0 && p.GTIN != parents[0].GTIN {
			return nil, errors.New("only batches of the same GTIN can be merged")
		}
		if recalled, _ := s.isRecalled(ctx, p, 0); recalled {
			return nil, fmt.Errorf("batch %s is under recall and cannot be merged", id)
		}
		parents = append(parents, p)
		total += p.Quantity
	}
	if err := validateNewBatch(newID, parents[0].GTIN, newLot, total); err != nil {
		return nil, err
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	m := &Batch{DocType: docBatch, ID: newID, GTIN: parents[0].GTIN, Lot: newLot, Product: parents[0].Product, Quantity: total,
		Unit: parents[0].Unit, Owner: c.MSP, Status: StatusActive, Parents: parentIDs, CreatedAt: now, UpdatedAt: now}
	if err := put(ctx, batchKey(newID), m); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, newID, c.MSP); err != nil {
		return nil, err
	}
	for _, p := range parents {
		p.Status = StatusMerged
		p.Children = append(p.Children, newID)
		if err := s.saveBatch(ctx, p); err != nil {
			return nil, err
		}
	}
	return m, emit(ctx, "BatchMerged", m)
}

// ---- custody transfer (state-based endorsement + private terms) ----

func transientTerms(ctx contractapi.TransactionContextInterface) ([]byte, *Terms, error) {
	tm, err := ctx.GetStub().GetTransient()
	if err != nil {
		return nil, nil, err
	}
	raw, ok := tm["terms"]
	if !ok {
		return nil, nil, errors.New(`commercial terms must be passed as transient data under key "terms"`)
	}
	var t Terms
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, nil, fmt.Errorf("invalid terms: %w", err)
	}
	if t.Price < 0 || t.Currency == "" {
		return nil, nil, errors.New("terms need a non-negative price and a currency")
	}
	canonical, err := json.Marshal(t) // canonical form, so both parties hash the same bytes
	return canonical, &t, err
}

func sha256hex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// ProposeTransfer starts a custody transfer. The current owner records the commercial terms in
// the pair's private collection (only their hash is public) and from now on the batch can
// only change with endorsement by BOTH owner and receiver.
func (s *SupplyChainContract) ProposeTransfer(ctx contractapi.TransactionContextInterface, id, to string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP {
		return nil, fmt.Errorf("only the owner (%s) can transfer batch %s", b.Owner, id)
	}
	if b.Status != StatusActive {
		return nil, fmt.Errorf("batch %s is %s", id, b.Status)
	}
	if to == c.MSP || to == "" {
		return nil, errors.New("invalid receiver")
	}
	if recalled, err := s.isRecalled(ctx, b, 0); err != nil || recalled {
		return nil, fmt.Errorf("batch %s (or a batch it derives from) is under recall and cannot be transferred", id)
	}
	canonical, _, err := transientTerms(ctx)
	if err != nil {
		return nil, err
	}
	coll := termsCollection(c.MSP, to)
	if err := ctx.GetStub().PutPrivateData(coll, termsKey(id), canonical); err != nil {
		return nil, fmt.Errorf("store terms in %s: %w", coll, err)
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	b.Pending = &PendingTransfer{To: to, TermsHash: sha256hex(canonical), Collection: coll, ProposedAt: now}
	b.Status = StatusInTransfer
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP, to); err != nil {
		return nil, err
	}
	return b, emit(ctx, "TransferProposed", map[string]string{"batch": id, "from": c.MSP, "to": to, "termsHash": b.Pending.TermsHash})
}

// AcceptTransfer completes a transfer. The receiver must present the same terms (their hash
// must match), and the transaction needs endorsement by both owner and receiver.
func (s *SupplyChainContract) AcceptTransfer(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Pending == nil || b.Pending.To != c.MSP {
		return nil, fmt.Errorf("batch %s has no transfer pending to %s", id, c.MSP)
	}
	canonical, _, err := transientTerms(ctx)
	if err != nil {
		return nil, err
	}
	if sha256hex(canonical) != b.Pending.TermsHash {
		return nil, errors.New("terms do not match the terms proposed by the owner")
	}
	onChain, err := ctx.GetStub().GetPrivateDataHash(b.Pending.Collection, termsKey(id))
	if err != nil {
		return nil, err
	}
	if hex.EncodeToString(onChain) != b.Pending.TermsHash {
		return nil, errors.New("private terms on the ledger do not match the agreed hash")
	}
	// Both endorsing peers (owner and receiver) store the terms in their private store.
	if err := ctx.GetStub().PutPrivateData(b.Pending.Collection, termsKey(id), canonical); err != nil {
		return nil, err
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	rec := CustodyRecord{DocType: docCustody, BatchID: id, From: b.Owner, To: c.MSP, TermsHash: b.Pending.TermsHash,
		Collection: b.Pending.Collection, At: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("CUSTODY", id, rec.TxID), rec); err != nil {
		return nil, err
	}
	b.Owner, b.Status, b.Pending = c.MSP, StatusActive, nil
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "CustodyTransferred", rec)
}

// CancelTransfer withdraws a pending transfer (owner). Needs both parties' endorsement, like
// any change while the transfer is pending.
func (s *SupplyChainContract) CancelTransfer(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP || b.Pending == nil {
		return nil, fmt.Errorf("no transfer of %s pending by %s", id, c.MSP)
	}
	b.Pending, b.Status = nil, StatusActive
	if err := s.saveBatch(ctx, b); err != nil {
		return nil, err
	}
	if err := setOwnerPolicy(ctx, id, c.MSP); err != nil {
		return nil, err
	}
	return b, emit(ctx, "TransferCancelled", map[string]string{"batch": id})
}

// GetTerms returns the private terms agreed between partyA and partyB for a batch. Access is
// enforced by Fabric itself: the pair's collection is memberOnlyRead, so the peer refuses the
// read for any identity outside the two trading partners, and non-member peers never even
// receive the data.
func (s *SupplyChainContract) GetTerms(ctx contractapi.TransactionContextInterface, id, partyA, partyB string) (*Terms, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	data, err := ctx.GetStub().GetPrivateData(termsCollection(partyA, partyB), termsKey(id))
	if err != nil {
		return nil, fmt.Errorf("terms not available to %s: %w", c.MSP, err)
	}
	if data == nil {
		return nil, fmt.Errorf("no terms between %s and %s for batch %s", partyA, partyB, id)
	}
	var t Terms
	return &t, json.Unmarshal(data, &t)
}

// ---- events, inspections, documents ----

// RecordShipmentEvent records a logistics milestone or sensor finding. Allowed for the
// current owner and for carriers (role=carrier) of any org.
func (s *SupplyChainContract) RecordShipmentEvent(ctx contractapi.TransactionContextInterface, id, eventType, location, eventTime, dataHash, uri string) (*ShipmentEvent, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	isReceiver := b.Pending != nil && b.Pending.To == c.MSP
	if b.Owner != c.MSP && !isReceiver && c.Role != RoleCarrier {
		return nil, errors.New("access denied: only the owner, the pending receiver or a carrier (role=carrier) can record shipment events")
	}
	if eventType == "" {
		return nil, errors.New("event type is required")
	}
	if dataHash != "" && !hexRE.MatchString(dataHash) {
		return nil, errors.New("dataHash must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	ev := &ShipmentEvent{DocType: docShipment, BatchID: id, Type: strings.ToUpper(eventType), Location: location, EventTime: eventTime,
		DataHash: dataHash, URI: uri, RecordedBy: c.MSP, RecordedAt: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("SHIP", id, ev.TxID), ev); err != nil {
		return nil, err
	}
	return ev, emit(ctx, "ShipmentEvent", ev)
}

// RecordInspection records a quality inspection/certificate (role=inspector).
func (s *SupplyChainContract) RecordInspection(ctx contractapi.TransactionContextInterface, id, result, certificateHash, uri, notes string) (*Inspection, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require("", RoleInspector); err != nil {
		return nil, err
	}
	if _, err := s.getBatch(ctx, id); err != nil {
		return nil, err
	}
	result = strings.ToUpper(result)
	if result != "PASS" && result != "FAIL" {
		return nil, errors.New("result must be PASS or FAIL")
	}
	if certificateHash != "" && !hexRE.MatchString(certificateHash) {
		return nil, errors.New("certificateHash must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	in := &Inspection{DocType: docInspection, BatchID: id, Result: result, CertificateHash: certificateHash, URI: uri, Notes: notes,
		Inspector: c.ID, Org: c.MSP, At: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("INSP", id, in.TxID), in); err != nil {
		return nil, err
	}
	return in, emit(ctx, "InspectionRecorded", in)
}

// AttachDocumentHash anchors an off-chain document by its SHA-256 and location. The owner or
// an inspector may attach documents.
func (s *SupplyChainContract) AttachDocumentHash(ctx contractapi.TransactionContextInterface, id, kind, sha, uri string) (*Document, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	if b.Owner != c.MSP && c.Role != RoleInspector {
		return nil, errors.New("access denied: only the owner or an inspector can attach documents")
	}
	if !hexRE.MatchString(sha) {
		return nil, errors.New("sha256 must be a lowercase hex SHA-256")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	d := &Document{DocType: docDocument, BatchID: id, Kind: kind, SHA256: sha, URI: uri, AddedBy: c.MSP, AddedAt: now, TxID: ctx.GetStub().GetTxID()}
	if err := put(ctx, eventKey("DOC", id, d.TxID), d); err != nil {
		return nil, err
	}
	return d, emit(ctx, "DocumentAttached", d)
}

// ---- recalls ----

func (s *SupplyChainContract) setRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string, active bool) (*Recall, error) {
	c, err := whoami(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.require(RegulatorMSP, RoleRecallOfficer); err != nil {
		return nil, err
	}
	if !gtinRE.MatchString(gtin) || !idRE.MatchString(lot) {
		return nil, errors.New("invalid GTIN or lot")
	}
	now, err := txTime(ctx)
	if err != nil {
		return nil, err
	}
	r := &Recall{DocType: docRecall, GTIN: gtin, Lot: lot, Active: active, Reason: reason, FlaggedBy: c.MSP, At: now}
	// Recall flags live in their own key (no state-based endorsement), so the regulator can
	// act without the custodian's consent.
	if err := put(ctx, recallKey(gtin, lot), r); err != nil {
		return nil, err
	}
	name := "RecallFlagged"
	if !active {
		name = "RecallCleared"
	}
	return r, emit(ctx, name, r)
}

// FlagRecall recalls a lot (Regulator recall officers only). Everything derived from the lot
// is affected through lineage.
func (s *SupplyChainContract) FlagRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string) (*Recall, error) {
	return s.setRecall(ctx, gtin, lot, reason, true)
}

// ClearRecall lifts a recall (Regulator recall officers only).
func (s *SupplyChainContract) ClearRecall(ctx contractapi.TransactionContextInterface, gtin, lot, reason string) (*Recall, error) {
	return s.setRecall(ctx, gtin, lot, reason, false)
}

func (s *SupplyChainContract) recallOf(ctx contractapi.TransactionContextInterface, gtin, lot string) (*Recall, error) {
	data, err := ctx.GetStub().GetState(recallKey(gtin, lot))
	if err != nil || data == nil {
		return nil, err
	}
	var r Recall
	return &r, json.Unmarshal(data, &r)
}

// isRecalled reports whether a batch's lot, or the lot of any ancestor, is under recall.
func (s *SupplyChainContract) isRecalled(ctx contractapi.TransactionContextInterface, b *Batch, depth int) (bool, error) {
	if depth > 64 {
		return false, errors.New("lineage too deep")
	}
	r, err := s.recallOf(ctx, b.GTIN, b.Lot)
	if err != nil {
		return false, err
	}
	if r != nil && r.Active {
		return true, nil
	}
	for _, pid := range b.Parents {
		p, err := s.getBatch(ctx, pid)
		if err != nil {
			return false, err
		}
		if rec, err := s.isRecalled(ctx, p, depth+1); err != nil || rec {
			return rec, err
		}
	}
	return false, nil
}

// ---- queries ----

func query[T any](ctx contractapi.TransactionContextInterface, selector map[string]any) ([]T, error) {
	q, err := json.Marshal(map[string]any{"selector": selector})
	if err != nil {
		return nil, err
	}
	it, err := ctx.GetStub().GetQueryResult(string(q))
	if err != nil {
		return nil, err
	}
	defer func() { _ = it.Close() }()
	out := []T{}
	for it.HasNext() {
		kv, err := it.Next()
		if err != nil {
			return nil, err
		}
		var v T
		if err := json.Unmarshal(kv.Value, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// ReadBatch returns a batch.
func (s *SupplyChainContract) ReadBatch(ctx contractapi.TransactionContextInterface, id string) (*Batch, error) {
	return s.getBatch(ctx, id)
}

// QueryByLot returns all batches of a GTIN + lot (CouchDB index gtin-lot).
func (s *SupplyChainContract) QueryByLot(ctx contractapi.TransactionContextInterface, gtin, lot string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "gtin": gtin, "lot": lot})
}

// QueryByOwner returns the batches held by an org (CouchDB index owner-status).
func (s *SupplyChainContract) QueryByOwner(ctx contractapi.TransactionContextInterface, owner string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "owner": owner})
}

// QueryByStatus returns batches in a status (CouchDB index owner-status / status).
func (s *SupplyChainContract) QueryByStatus(ctx contractapi.TransactionContextInterface, status string) ([]Batch, error) {
	return query[Batch](ctx, map[string]any{"docType": docBatch, "status": status})
}

// GetProvenance returns the full story of a batch: its ledger history, custody records,
// shipment events, inspections, anchored documents, recall status and its ancestors.
func (s *SupplyChainContract) GetProvenance(ctx contractapi.TransactionContextInterface, id string) (*Provenance, error) {
	b, err := s.getBatch(ctx, id)
	if err != nil {
		return nil, err
	}
	p := &Provenance{Batch: b, History: []HistoryEntry{}}
	it, err := ctx.GetStub().GetHistoryForKey(batchKey(id))
	if err != nil {
		return nil, err
	}
	for it.HasNext() {
		m, err := it.Next()
		if err != nil {
			_ = it.Close()
			return nil, err
		}
		h := HistoryEntry{TxID: m.TxId, Timestamp: m.Timestamp.AsTime().UTC().Format(time.RFC3339), IsDelete: m.IsDelete}
		var v Batch
		if json.Unmarshal(m.Value, &v) == nil {
			h.Owner, h.Status = v.Owner, v.Status
		}
		p.History = append(p.History, h)
	}
	_ = it.Close()
	// Fabric returns key history newest first (exact ledger order, unlike second-resolution
	// timestamps); provenance reads oldest first.
	slices.Reverse(p.History)
	byBatch := map[string]any{"batchID": id}
	sel := func(doc string) map[string]any {
		m := map[string]any{"docType": doc}
		for k, v := range byBatch {
			m[k] = v
		}
		return m
	}
	if p.Custody, err = query[CustodyRecord](ctx, sel(docCustody)); err != nil {
		return nil, err
	}
	if p.Shipments, err = query[ShipmentEvent](ctx, sel(docShipment)); err != nil {
		return nil, err
	}
	if p.Inspections, err = query[Inspection](ctx, sel(docInspection)); err != nil {
		return nil, err
	}
	if p.Documents, err = query[Document](ctx, sel(docDocument)); err != nil {
		return nil, err
	}
	sortByTime(p)
	// Lineage walk up to the origin lots (breadth-first, each batch once).
	seen := map[string]bool{id: true}
	queue := append([]string(nil), b.Parents...)
	for len(queue) > 0 && len(seen) < 1000 {
		pid := queue[0]
		queue = queue[1:]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		a, err := s.getBatch(ctx, pid)
		if err != nil {
			return nil, err
		}
		p.Ancestors = append(p.Ancestors, a)
		queue = append(queue, a.Parents...)
	}
	// One recall record per lot (a batch and its ancestors often share a lot).
	seenLots := map[string]bool{}
	for _, x := range append([]*Batch{b}, p.Ancestors...) {
		if seenLots[x.GTIN+"|"+x.Lot] {
			continue
		}
		seenLots[x.GTIN+"|"+x.Lot] = true
		if r, err := s.recallOf(ctx, x.GTIN, x.Lot); err == nil && r != nil {
			p.RecallInfo = append(p.RecallInfo, r)
			p.Recalled = p.Recalled || r.Active
		}
	}
	return p, nil
}

func sortByTime(p *Provenance) {
	sort.SliceStable(p.Custody, func(i, j int) bool { return p.Custody[i].At < p.Custody[j].At })
	// Ledger time first; events recorded in the same second fall back to the reported event time.
	sort.SliceStable(p.Shipments, func(i, j int) bool {
		a, b := p.Shipments[i], p.Shipments[j]
		if a.RecordedAt != b.RecordedAt {
			return a.RecordedAt < b.RecordedAt
		}
		return a.EventTime < b.EventTime
	})
	sort.SliceStable(p.Inspections, func(i, j int) bool { return p.Inspections[i].At < p.Inspections[j].At })
	sort.SliceStable(p.Documents, func(i, j int) bool { return p.Documents[i].AddedAt < p.Documents[j].AddedAt })
}

// GetRecallImpact returns every batch affected by recalling a lot: the lot's own batches and,
// through split/merge lineage, all batches derived from them, wherever they are now.
func (s *SupplyChainContract) GetRecallImpact(ctx contractapi.TransactionContextInterface, gtin, lot string) ([]ImpactedBatch, error) {
	roots, err := s.QueryByLot(ctx, gtin, lot)
	if err != nil {
		return nil, err
	}
	type item struct {
		id    string
		depth int
	}
	var queue []item
	for _, r := range roots {
		queue = append(queue, item{r.ID, 0})
	}
	seen := map[string]bool{}
	out := []ImpactedBatch{}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		if seen[it.id] {
			continue
		}
		seen[it.id] = true
		b, err := s.getBatch(ctx, it.id)
		if err != nil {
			return nil, err
		}
		out = append(out, ImpactedBatch{ID: b.ID, Lot: b.Lot, Product: b.Product, Owner: b.Owner, Status: b.Status, Quantity: b.Quantity, Depth: it.depth})
		for _, c := range b.Children {
			queue = append(queue, item{c, it.depth + 1})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// TraceLot is the consumer-facing view of a lot (scanned from a GS1 Digital Link QR code):
// custody chain, shipment milestones, inspection results and recall status, without private
// terms or internal identities.
func (s *SupplyChainContract) TraceLot(ctx contractapi.TransactionContextInterface, gtin, lot string) (*LotTrace, error) {
	batches, err := s.QueryByLot(ctx, gtin, lot)
	if err != nil {
		return nil, err
	}
	if len(batches) == 0 {
		return nil, fmt.Errorf("no batches for GTIN %s lot %s", gtin, lot)
	}
	t := &LotTrace{GTIN: gtin, Lot: lot, Batches: []PublicBatch{}}
	sort.Slice(batches, func(i, j int) bool { return batches[i].ID < batches[j].ID })
	for _, b := range batches {
		p, err := s.GetProvenance(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		if p.Recalled {
			t.Recalled = true
			for _, r := range p.RecallInfo {
				if r.Active {
					t.Reason = r.Reason
				}
			}
		}
		pb := PublicBatch{ID: b.ID, Product: b.Product, Status: b.Status, Shipments: p.Shipments, Inspections: []string{}}
		custodians := []string{}
		for _, h := range p.History {
			if h.Owner != "" && (len(custodians) == 0 || custodians[len(custodians)-1] != h.Owner) {
				custodians = append(custodians, h.Owner)
			}
		}
		pb.Custodians = custodians
		for _, in := range p.Inspections {
			pb.Inspections = append(pb.Inspections, fmt.Sprintf("%s by %s at %s", in.Result, in.Org, in.At))
		}
		for _, a := range p.Ancestors {
			pb.Origins = append(pb.Origins, fmt.Sprintf("%s (GTIN %s, lot %s)", a.ID, a.GTIN, a.Lot))
		}
		for i := range pb.Shipments {
			pb.Shipments[i].TxID = "" // not useful to consumers
		}
		t.Batches = append(t.Batches, pb)
	}
	return t, nil
}
