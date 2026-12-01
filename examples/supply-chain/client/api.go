package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	qrcode "github.com/skip2/go-qrcode"
	"google.golang.org/grpc/status"

	gatewaypb "github.com/hyperledger/fabric-protos-go-apiv2/gateway"
)

// API serves the supply chain chaincode over HTTP for one org identity.
type API struct {
	Contract  *client.Contract
	Network   *client.Network
	MSPID     string
	PublicURL string // base URL encoded into QR codes (GS1 Digital Link)
	Public    bool   // serve the unauthenticated read-only trace endpoints
	Log       *slog.Logger

	eventsOnce sync.Once
	events     *broker
}

func (a *API) broker() *broker {
	a.eventsOnce.Do(func() { a.events = newBroker() })
	return a.events
}

// Routes returns the HTTP handler. Endpoints act as the API's configured org identity; put
// an authenticating reverse proxy in front of the non-public routes in real deployments.
func (a *API) Routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /batches", a.createBatch)
	m.HandleFunc("GET /batches", a.queryBatches)
	m.HandleFunc("GET /batches/{id}", a.eval("ReadBatch", "id"))
	m.HandleFunc("GET /batches/{id}/provenance", a.eval("GetProvenance", "id"))
	m.HandleFunc("POST /batches/{id}/split", a.split)
	m.HandleFunc("POST /batches/merge", a.merge)
	m.HandleFunc("POST /batches/{id}/transfer", a.proposeTransfer)
	m.HandleFunc("POST /batches/{id}/accept", a.acceptTransfer)
	m.HandleFunc("POST /batches/{id}/cancel", a.cancelTransfer)
	m.HandleFunc("GET /batches/{id}/terms", a.terms)
	m.HandleFunc("POST /batches/{id}/shipment-events", a.shipmentEvent)
	m.HandleFunc("POST /batches/{id}/inspections", a.inspection)
	m.HandleFunc("POST /batches/{id}/documents", a.document)
	m.HandleFunc("POST /recalls", a.recall(true))
	m.HandleFunc("POST /recalls/clear", a.recall(false))
	m.HandleFunc("GET /recalls/{gtin}/{lot}/impact", a.eval("GetRecallImpact", "gtin", "lot"))
	a.broker()
	m.HandleFunc("GET /events", a.serveEvents)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, map[string]string{"msp": a.MSPID}) })
	if a.Public {
		// GS1 Digital Link style: /01/{gtin}/10/{lot}
		m.HandleFunc("GET /public/01/{gtin}/10/{lot}", a.eval("TraceLot", "gtin", "lot"))
		m.HandleFunc("GET /public/qr/01/{gtin}/10/{lot}", a.qr)
	}
	return m
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// fail maps chaincode/gateway errors to HTTP statuses. The useful reason (the chaincode's own
// error message) is in the per-peer ErrorDetail of the gRPC status, not in its summary.
func (a *API) fail(w http.ResponseWriter, err error) {
	var he *httpError
	if errors.As(err, &he) {
		writeJSON(w, he.code, map[string]string{"error": he.msg})
		return
	}
	st := status.Convert(err)
	msg := st.Message()
	var details []string
	for _, d := range st.Details() {
		if ed, ok := d.(*gatewaypb.ErrorDetail); ok {
			details = append(details, fmt.Sprintf("%s (%s): %s", ed.MspId, ed.Address, ed.Message))
			if reason := chaincodeReason(ed.Message); reason != "" {
				msg = reason
			}
		}
	}
	if msg == "" {
		msg = err.Error()
	}
	code := http.StatusBadRequest
	switch {
	case strings.Contains(msg, "access denied"), strings.Contains(msg, "not available to"), strings.Contains(msg, "only the owner"),
		strings.Contains(msg, "not authorized"), strings.Contains(msg, "private data matching public hash"):
		code = http.StatusForbidden
	case strings.Contains(msg, "does not exist"), strings.Contains(msg, "no batches"), strings.Contains(msg, "no terms"):
		code = http.StatusNotFound
	}
	a.Log.Warn("request failed", "error", msg)
	writeJSON(w, code, map[string]any{"error": msg, "details": details})
}

// chaincodeReason extracts the chaincode's error from a peer message such as
// "chaincode response 500, access denied: ...".
func chaincodeReason(m string) string {
	if i := strings.Index(m, "chaincode response 500, "); i >= 0 {
		return m[i+len("chaincode response 500, "):]
	}
	return m
}

func (a *API) eval(fn string, params ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var args []string
		for _, p := range params {
			args = append(args, r.PathValue(p))
		}
		a.evaluate(w, fn, args...)
	}
}

func decode(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return &httpError{400, "invalid JSON body: " + err.Error()}
	}
	return nil
}

func (a *API) submit(w http.ResponseWriter, fn string, opts ...client.ProposalOption) {
	out, err := a.Contract.Submit(fn, opts...)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func (a *API) createBatch(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID, GTIN, Lot, Product, Unit string
		Quantity                     float64
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	a.submit(w, "CreateBatch", client.WithArguments(b.ID, b.GTIN, b.Lot, b.Product, fmt.Sprint(b.Quantity), b.Unit))
}

func (a *API) queryBatches(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var fn string
	var args []string
	switch {
	case q.Get("gtin") != "" && q.Get("lot") != "":
		fn, args = "QueryByLot", []string{q.Get("gtin"), q.Get("lot")}
	case q.Get("owner") != "":
		fn, args = "QueryByOwner", []string{q.Get("owner")}
	case q.Get("status") != "":
		fn, args = "QueryByStatus", []string{q.Get("status")}
	default:
		a.fail(w, &httpError{400, "use ?gtin=&lot=, ?owner= or ?status="})
		return
	}
	a.evaluate(w, fn, args...)
}

// evaluate runs a read-only query on the gateway's peer and writes the JSON result.
func (a *API) evaluate(w http.ResponseWriter, fn string, args ...string) {
	out, err := a.Contract.EvaluateTransaction(fn, args...)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func (a *API) split(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Children []struct {
			ID       string  `json:"id"`
			Quantity float64 `json:"quantity"`
		} `json:"children"`
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	children, _ := json.Marshal(b.Children)
	a.submit(w, "SplitBatch", client.WithArguments(r.PathValue("id"), string(children)))
}

func (a *API) merge(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID      string   `json:"id"`
		Lot     string   `json:"lot"`
		Parents []string `json:"parents"`
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	parents, _ := json.Marshal(b.Parents)
	a.submit(w, "MergeBatch", client.WithArguments(b.ID, b.Lot, string(parents)))
}

type terms struct {
	Price    float64 `json:"price"`
	Currency string  `json:"currency"`
	Note     string  `json:"note,omitempty"`
}

func (a *API) proposeTransfer(w http.ResponseWriter, r *http.Request) {
	var b struct {
		To    string `json:"to"`
		Terms terms  `json:"terms"`
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	t, _ := json.Marshal(b.Terms)
	// Terms travel as transient data: never written to the public ledger.
	a.submit(w, "ProposeTransfer", client.WithArguments(r.PathValue("id"), b.To), client.WithTransient(map[string][]byte{"terms": t}))
}

type batchView struct {
	Owner   string `json:"owner"`
	Pending *struct {
		To string `json:"to"`
	} `json:"pendingTransfer"`
}

func (a *API) readBatch(id string) (*batchView, error) {
	out, err := a.Contract.EvaluateTransaction("ReadBatch", id)
	if err != nil {
		return nil, err
	}
	var b batchView
	return &b, json.Unmarshal(out, &b)
}

func (a *API) acceptTransfer(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Terms terms `json:"terms"`
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	cur, err := a.readBatch(r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	t, _ := json.Marshal(b.Terms)
	// The batch's state-based endorsement policy now requires BOTH parties' peers.
	a.submit(w, "AcceptTransfer", client.WithArguments(r.PathValue("id")), client.WithTransient(map[string][]byte{"terms": t}),
		client.WithEndorsingOrganizations(cur.Owner, a.MSPID))
}

func (a *API) cancelTransfer(w http.ResponseWriter, r *http.Request) {
	cur, err := a.readBatch(r.PathValue("id"))
	if err != nil {
		a.fail(w, err)
		return
	}
	if cur.Pending == nil {
		a.fail(w, &httpError{400, "no pending transfer"})
		return
	}
	a.submit(w, "CancelTransfer", client.WithArguments(r.PathValue("id")), client.WithEndorsingOrganizations(cur.Owner, cur.Pending.To))
}

// terms reads the private terms between this org and ?counterparty=, or between any two
// orgs with ?between=A,B (Fabric refuses the read unless the caller's org is one of them).
func (a *API) terms(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	partyA, partyB := a.MSPID, q.Get("counterparty")
	if between := q.Get("between"); between != "" {
		partyA, partyB, _ = strings.Cut(between, ",")
	}
	if partyB == "" {
		a.fail(w, &httpError{400, "use ?counterparty=<MSP> or ?between=<MSP>,<MSP>"})
		return
	}
	a.evaluate(w, "GetTerms", r.PathValue("id"), partyA, partyB)
}

func (a *API) shipmentEvent(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Type, Location, EventTime, DataHash, URI string
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	a.submit(w, "RecordShipmentEvent", client.WithArguments(r.PathValue("id"), b.Type, b.Location, b.EventTime, b.DataHash, b.URI))
}

func (a *API) inspection(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Result, CertificateHash, URI, Notes string
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	a.submit(w, "RecordInspection", client.WithArguments(r.PathValue("id"), b.Result, b.CertificateHash, b.URI, b.Notes))
}

func (a *API) document(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Kind, SHA256, URI string
	}
	if err := decode(r, &b); err != nil {
		a.fail(w, err)
		return
	}
	a.submit(w, "AttachDocumentHash", client.WithArguments(r.PathValue("id"), b.Kind, b.SHA256, b.URI))
}

func (a *API) recall(active bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			GTIN, Lot, Reason string
		}
		if err := decode(r, &b); err != nil {
			a.fail(w, err)
			return
		}
		fn := "FlagRecall"
		if !active {
			fn = "ClearRecall"
		}
		a.submit(w, fn, client.WithArguments(b.GTIN, b.Lot, b.Reason))
	}
}

func (a *API) qr(w http.ResponseWriter, r *http.Request) {
	link := fmt.Sprintf("%s/public/01/%s/10/%s", strings.TrimSuffix(a.PublicURL, "/"), r.PathValue("gtin"), r.PathValue("lot"))
	png, err := qrcode.Encode(link, qrcode.Medium, 256)
	if err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Digital-Link", link)
	_, _ = w.Write(png)
}

// ListenEvents logs every chaincode event (one per state change) until ctx ends.
func (a *API) ListenEvents(ctx context.Context, chaincode string) {
	events, err := a.Network.ChaincodeEvents(ctx, chaincode)
	if err != nil {
		a.Log.Error("event listener", "error", err)
		return
	}
	for ev := range events {
		a.Log.Info("chaincode event", "name", ev.EventName, "block", ev.BlockNumber, "tx", ev.TransactionID, "payload", string(ev.Payload))
		payload := json.RawMessage(ev.Payload)
		if !json.Valid(payload) {
			payload, _ = json.Marshal(string(ev.Payload))
		}
		a.broker().publish(Event{Name: ev.EventName, Block: ev.BlockNumber, TxID: ev.TransactionID, Payload: payload})
	}
}
