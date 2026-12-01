# Supply chain traceability on fabricctl

This example traces products batch by batch, from production through distribution and retail to a regulator-driven recall. It runs on a SmartBFT network managed by `fabricctl`; everything specific to the supply chain lives in this directory, and the core tool knows nothing about it.

| Participant | Peer org | Orderer org | Example identities (`role` attribute) |
|---|---|---|---|
| Manufacturer | `Manufacturer` | `ManufacturerOrderer` | `plant-operator` (production) |
| Distributor | `Distributor` | `DistributorOrderer` | `dispatcher` (carrier) |
| Retailer | `Retailer` | `RetailerOrderer` | `store-manager` (receiving), `public-trace` |
| Regulator | `Regulator` | `RegulatorOrderer` | `inspector` (inspector), `recall-officer` (recall-officer) |
| Logistics *(joins later)* | `Logistics` | — | `driver` (carrier) |

**Ordering is decentralised.** Each participant runs one of the four SmartBFT orderers through its own orderer org. With n = 4, BFT tolerates f = 1 faulty orderer, and no single organisation controls more than one. No participant can halt or rewrite the ordering on its own, and changing the consenter set needs a majority of the orderer orgs.

## Run it

You need the same prerequisites as fabricctl, plus Node 22 for the web UI, and `jq` and `curl` for the simulation script.

```sh
make -C ../.. build explorer-image          # once: the CLI and the explorer image
cd examples/supply-chain
../../bin/fabricctl up                      # ~4 min: 4 sites, 4 independent orderer orgs, monitoring, explorer
scripts/start-apis.sh                       # profiles + wallets, one REST API per identity
scripts/simulate.sh                         # full flow with assertions (re-runnable)
scripts/start-ui.sh                         # web UI on http://127.0.0.1:5173
(cd client && go run ./cmd/sbe-check ../.profiles)   # state-based endorsement check
scripts/stop-apis.sh                        # stops the APIs and the UI
../../bin/fabricctl clean -y                # remove everything
```

`up` prints the explorer and Grafana URLs. The Grafana admin password is in `.fabricctl/secrets/monitoring/grafana-admin`.

`start-apis.sh` serves these APIs (set `API_BASE` to move the ports):

| Port | Identity |
|---|---|
| 8081 | Manufacturer / plant-operator |
| 8082 | Distributor / dispatcher |
| 8083 | Retailer / store-manager, also serving the public trace endpoints |
| 8084 | Regulator / inspector |
| 8085 | Regulator / recall-officer |

### Web UI

[`ui/`](ui) is a React + TypeScript + Vite app.

- **Acting as a participant.** Pick an identity with **Acting as** at the top. Each identity is one REST API, proxied under `/api/<persona>`. [`ui/personas.json`](ui/personas.json) defines the personas and drives both the switcher and the proxy.
- **What you can do in it:**
  - produce, split and merge batches;
  - propose a transfer with a private price, and accept or cancel one;
  - record shipment events and inspections;
  - anchor documents: the file is hashed in the browser and never uploaded;
  - read private terms;
  - flag and clear recalls, with the full impact list;
  - open the consumer trace page with its QR code;
  - watch a live feed of chaincode events.
- **Enforcement is in the chaincode, not the UI.** The UI shows every action. When an identity isn't allowed to do something, the chaincode refuses it and the UI displays its reason, so you can see the access rules at work.

Code layout:
- `src/api`: typed client and types;
- `src/context`: the acting identity;
- `src/hooks`: data loading, actions, live events, SHA-256;
- `src/components`: shared UI;
- `src/features/*`: batches, recalls, trace, events.

### Explorer and monitoring

These come from the core tool and know nothing about supply chains.

**The explorer** reads as the Regulator's dedicated read-only identity. It shows:
- the blocks of the `supplychain` channel, live;
- every decoded transaction: `CreateBatch`, `AcceptTransfer` with its two endorsing orgs, and private-data writes shown as hashes only;
- the 4 independent consenters.

**Grafana** shows ledger heights, SmartBFT leader and view changes, and endorsement latency.

### What the simulation checks

The simulation walks through the whole flow and asserts each rule along the way:

1. **Production.** The Manufacturer creates two lots and anchors a certificate of origin by its hash. A Distributor user is refused when it tries to create a batch.
2. **Inspection.** The Regulator's inspector records a PASS inspection.
3. **Split.** The Manufacturer splits lot 1 into two child batches. Both keep a lineage link to the parent.
4. **Transfer to the Distributor, with a private price.**
   - The Manufacturer proposes the transfer.
   - The Distributor records pickup and temperature-excursion events. The raw readings stay off-chain; only their hash and a URI are stored.
   - An acceptance with a different price is rejected. The acceptance with the agreed price succeeds.
5. **Price privacy.** Both trading partners read the price. The Regulator and the Retailer are refused by Fabric itself (`memberOnlyRead`), and the price never appears in public provenance.
6. **Transfer to the Retailer.** The Distributor sells on to the Retailer. The Manufacturer cannot read the Distributor–Retailer price.
7. **Merge.** The Manufacturer merges the rest of lot 1 with lot 2 into a new lot and sells it to the Retailer. Its provenance walks back to every origin.
8. **Recall.**
   - The Retailer and the inspector are refused when they try to recall, because both the right MSP and the right role are required.
   - The recall officer recalls lot 1.
   - The recall impact covers the lot, its children and the merged batch now at the Retailer, but not the unrelated lot.
   - Batches derived from the recalled lot can no longer be transferred.
9. **Consumer view.** A consumer scans the QR code: a GS1 Digital Link leads to the public trace, which shows the recall.
10. **Clear the recall.** The Regulator clears it.

### Live demo: a logistics provider joins the running network

```sh
../../bin/fabricctl org add Logistics --peers 1 --host site-dist
../../bin/fabricctl identity enroll Logistics driver --attr role=carrier
../../bin/fabricctl profile Logistics -O .profiles/Logistics
./.run/scapi -profile .profiles/Logistics -user driver -listen 127.0.0.1:8086 &
curl -X POST 127.0.0.1:8086/batches/<id>/shipment-events \
  -d '{"type":"DELIVERED_TO_STORE","location":"Store #42","eventTime":"2026-11-09T18:30:00Z"}'
```

Logistics is added to the channel through a signed config update and approves the chaincode definition that is already committed. No chaincode or policy change is needed: the channel's endorsement policy is `ANY Endorsement`, and access in the chaincode is role-based.

The driver can record shipment events. It is refused when it tries to transfer batches (403), create batches (403), or read any price (403, enforced by Fabric).

## How it works

### Data model

All data is stored as JSON in CouchDB, with indexes shipped in `chaincode/META-INF`.

| Document | Key | Notes |
|---|---|---|
| Batch | `BATCH_<id>` | GS1 GTIN + lot, quantity, owner MSP, status, `parents`/`children` (lineage), pending transfer |
| Custody record | `CUSTODY_<batch>_<tx>` | from, to, hash of the agreed terms, time |
| Shipment event | `SHIP_<batch>_<tx>` | type, location, device time; IoT data only as hash + URI |
| Inspection | `INSP_<batch>_<tx>` | PASS/FAIL, certificate hash + URI, inspector |
| Document | `DOC_<batch>_<tx>` | kind, SHA-256, URI (the file stays off-chain) |
| Recall | `RECALL_<gtin>\|<lot>` | active flag, reason, regulator |
| Terms *(private)* | `TERMS_<batch>` in `terms<A><B>` | price and currency, visible only to the two trading partners |

### Custody transfer

- **Propose** (`ProposeTransfer`): the owner writes the terms to the pair's private collection. They arrive as transient data and never reach the public ledger. The public batch records only the terms' hash and the receiver. The batch key's **state-based endorsement** becomes AND(owner, receiver).
- **Accept** (`AcceptTransfer`): the receiver must present identical terms. Their hash is compared with the hash on-chain (`GetPrivateDataHash`). The transaction must be endorsed by both orgs' peers. Afterwards the policy becomes the new owner alone.
- **Enforcement at validation:** `cmd/sbe-check` submits an acceptance endorsed only by the receiver. Every peer invalidates it (`ENDORSEMENT_POLICY_FAILURE`) and ownership does not change.

### Access control

Rules combine the caller's MSP with the `role` attribute in its certificate:

| Action | Who |
|---|---|
| Create batch | `ManufacturerMSP` and `role=production` |
| Split / merge / propose transfer / attach document | current owner |
| Accept transfer | pending receiver (endorsed by owner and receiver) |
| Shipment event | owner, pending receiver, or any `role=carrier` |
| Inspection | `role=inspector` |
| Flag / clear recall | `RegulatorMSP` and `role=recall-officer` |
| Read private terms | members of the pair's collection (enforced by Fabric) |

**Why rules check the MSP as well as the role.** An attribute only means something within the organisation whose CA issued it: any org could give its own users `role=recall-officer`. Authority-bearing actions therefore check the MSP too.

**Why recalls live in their own keys.** Recall flags are stored outside the batch keys, so the regulator can act without the custodian's endorsement.

### Recalls and lineage

- **Recall impact.** `GetRecallImpact` finds the lot's batches and follows `children` links through every split and merge, wherever the batches are now.
- **Transfer block.** `isRecalled` checks a batch's own lot and every ancestor's lot. A transfer of anything derived from a recalled lot is refused.
- **Provenance.** `GetProvenance` combines ledger history, custody records, events, inspections and documents, plus a walk up through all ancestors.

### Public trace

`GET /public/01/{gtin}/10/{lot}` follows the GS1 Digital Link path syntax. It returns the custody chain, shipment milestones, inspection results and recall status, with no private terms. `/public/qr/...` serves the matching QR code.

## Running on real machines

1. Give each site its real address and an SSH user in `network.yaml`, then remove `allowUnsafe`. With one orderer per site and per org, every placement check passes.
2. Run `fabricctl host check` first.
3. For production, each participant should run fabricctl with only its own two orgs and mark the others `external: true` (see the main README's multi-party section).

## Limitations

These are deliberate for an example:

- **The REST API does not authenticate its callers.** Each instance acts as one configured identity. Put an authenticating reverse proxy in front of the non-public routes.
- **User keys are generated on the admin machine** by `fabricctl identity enroll`. Real deployments would have users generate their own keys.
- **The peer–chaincode link is plain gRPC** on the host's private Docker network. This is the chaincode-as-a-service default in fabricctl.
- **Dependency pinning.** `fabric-contract-api-go` v2.2.4 depends on an untagged commit of `fabric-chaincode-go` (upstream has not tagged chaincode-go since v2.3.0). The commit is pinned exactly by `go.sum`.
