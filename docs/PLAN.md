# fabricctl — Implementation Plan (for approval)

Status: APPROVED 2026-11-09. Decisions D1–D5 are accepted as described in §6.

---

## 0. Step 0 findings (verified 2026-11-09)

### Pinned versions (`versions.env`)

| Component | Version | Notes |
|---|---|---|
| Fabric (peer, orderer, binaries) | **3.1.5** (released 2026-06-18) | Newer than the 3.1.4 you had. It includes a BFT deliverer data-race fix (#5464) and the SmartBFT `Errored()` fix (#5451). |
| Fabric CA | 1.5.22 | Still on the 1.5 line; no 2.x exists. |
| CouchDB | 3.4.2 | This is the version tested with 3.1.5. |
| fabric-config (Go) | v0.3.1 | Has a BFT gap (see below). |
| fabric-protos-go-apiv2 | v0.3.7 | Has `common.Orderers.ConsenterMapping` and `smartbft.Options`. |
| fabric-gateway (Go client) | v1.13.0 | |
| fabric-chaincode-go | v2.3.0 | Required for the 3.1 read/write batching APIs. |
| fabric-samples | (no releases, `main` used as reference only) | `test-network/bft-config/configtx.yaml` |

Images are pinned by tag **and digest**, and the digests are recorded in `versions.env`. The `latest` tag is never used.

### Differences from the task's assumptions

1. **No `fabric-tools` image exists for 3.x.** It was last published at 2.5.16, on both docker.io and ghcr.io. Fabric 3.1.5 ships binary tarballs (linux/darwin, amd64/arm64) instead. Plan: download the pinned tarball, verify its SHA256 (pinned in `versions.env`) and cache it in `~/.cache/fabricctl/3.1.5/`. For air-gapped setups you can pre-seed that cache.
2. **fabric-config v0.3.1 does NOT support BFT.** The high-level API recognises only solo, kafka and etcdraft. `OrdererGroup.Configuration()` returns `unknown consensus type 'BFT'`, and `AddConsenter`/`RemoveConsenter` work for etcdraft only. Only its protolator knows `smartbft.Options`.
   Plan: a small native package, `internal/fabric/bftconfig`, operates on the raw protos for the BFT-specific parts: the `Orderers` value (ConsenterMapping), the `ConsensusType` metadata (`smartbft.Options`) and the `BlockValidation` policy. fabric-config is still used for everything else (application orgs, MSPs, anchor peers, policies, ACLs, and `ComputeMarshaledUpdate`). Nothing calls `configtxlator`. **← decision D1**
3. **A consenter change MUST also rewrite `/Channel/Orderer/BlockValidation` in the same update.** The orderer's config verifier (`orderer/consensus/smartbft/configverifier.go`) requires this policy to be *exactly* a `SignaturePolicy` of `ceil((n+f+1)/2)`-of-n over the consenter identities, in consenter order. So "never change consenters and policy config in the same update" becomes:
   - one update per consenter change, containing only the consenter mapping plus the recomputed BlockValidation;
   - org endpoints, MSPs and other policies always go in separate updates.
4. **SmartBFT leader rotation must be OFF** because the verifier rejects `ROTATION_ON`. This is enforced in schema validation.
5. **Peer settings for BFT**, from the 3.1.x release notes and the sampleconfig:
   - `deliveryclient.policy: cluster`: block signatures are validated against BlockValidation, with censorship detection.
   - `deliveryclient.blockCensorshipTimeoutKey`: exposed, default 30s.
   - Gossip-free block dissemination, as the deprecation notice recommends: `gossip.orgLeader=true`, `useLeaderElection=false`, `state.enabled=false`, `deliveryclient.blockGossipEnabled=false`. Every peer pulls blocks directly from the orderers.
   - Gossip stays on for private-data dissemination and discovery membership, so anchor peers, bootstrap and `externalEndpoint` are still configured.
6. **Channel participation API in 3.1.2+** can submit config updates (multipart PUT) and fetch blocks. `fabricctl` uses a native Go mTLS client for this API (list/join/remove/fetch/update), which is what `osnadmin` does internally. `osnadmin` from the tarball is still available through `fabricctl exec osnadmin …` for debugging.
7. **Chaincode:** the 3.1.5 peer image ships the ccaas builder at `/opt/hyperledger/ccaas_builder`. Plan: always use **chaincode-as-a-service** with no Docker socket mounted into peers. Chaincode images are built on each target host through its docker context, or pulled from the optional registry.
8. **BFT orderer config:** `General.BootstrapMethod: none` and `ReplicationPolicy: consensus` (the default). 3.1.2+ lets enrollment certs be rotated without a config update when the public key is unchanged, so `identity reenroll` reuses the key by default (`--rotate-key` opts out).

---

## 1. `network.yaml` schema (v1)

```yaml
apiVersion: fabricctl/v1
name: demo                       # compose project prefix / namespace
domain: fabric.local             # default suffix for node FQDNs (optional)

hosts:
  - name: h1
    address: 10.0.0.11           # DNS name or IP; goes into SANs; must resolve from all hosts
    local: false                 # true => no SSH, docker context "default"
    ssh: { user: ubuntu, port: 22, identityFile: ~/.ssh/id_ed25519 }
    docker: { context: fabricctl-h1 }   # auto-created as ssh://ubuntu@10.0.0.11 if missing
    dataDir: /var/lib/fabricctl
    zone: az-a
    labels: { tier: core }
    ports: { range: [7000, 7999] }      # auto-allocation pool

consensus:
  type: BFT                      # only BFT supported
  profile: wan                   # lan | wan presets; explicit fields override
  batch: { timeout: 2s, maxMessageCount: 500, absoluteMaxBytes: 10MB, preferredMaxBytes: 2MB }
  smartbft:
    requestBatchMaxInterval: 200ms
    requestForwardTimeout: 5s
    requestComplainTimeout: 30s
    requestAutoRemoveTimeout: 3m
    viewChangeResendInterval: 5s
    viewChangeTimeout: 30s
    leaderHeartbeatTimeout: 1m
    leaderHeartbeatCount: 10
    collectTimeout: 1s
  placement:
    maxOrderersPerHost: f        # "f" (default, safe) or integer
    maxOrderersPerZone: f
    allowUnsafe: false           # explicit acknowledgement for dev/local layouts

ordererOrgs:
  - name: OrdererOrg
    mspID: OrdererMSP
    ca: { host: h1 }             # CA + TLS CA for this org
    orderers:
      count: 4                   # shorthand, or explicit list:
      nodes:
        - { name: orderer1, host: auto, ports: { listen: auto, admin: auto, operations: auto } }

peerOrgs:
  - name: Org1
    mspID: Org1MSP
    ca: { host: h1 }
    stateDB: couchdb             # couchdb | leveldb
    peers:
      - { name: peer0, host: auto, anchor: true }
      - { name: peer1, host: auto }
    users:
      - { name: appuser, attrs: { role: operator } }  # registered with attrs (ABAC)
  - name: Org3
    external: true               # multi-party: imported public material only
    definition: ./imports/Org3.org.json

channels:
  - name: mychannel
    peerOrgs: [Org1, Org2]
    ordererOrgs: [OrdererOrg]
    capabilities: { channel: V3_0, application: V2_5 }
    policies: {}                 # optional overrides (Admins rule, LifecycleEndorsement, …)

chaincodes:
  - name: basic
    path: ./chaincode/basic      # Dockerfile-based ccaas image
    channels: [mychannel]
    version: "1.0"               # sequence managed in state
    endorsementPolicy: "OutOf(1, 'Org1MSP.peer','Org2MSP.peer')"   # or channelConfigPolicy
    collections: ./collections.json
    initRequired: false

images:
  registry: ""                   # optional private mirror prefix
  offlineDir: ""                 # optional dir of image tarballs for air-gapped hosts

monitoring: { enabled: false, host: h1 }   # Prometheus + Grafana compose profile
```

All other inputs are generated from this file: crypto material, `configtx.yaml`, `core.yaml`, `orderer.yaml`, compose files and connection profiles.

**`.fabricctl/state.json`** (gitignored, 0600, protected by a file lock and written atomically) records:
- concrete placement and ports;
- consenter IDs, which are monotonic and never reused;
- chaincode sequences and package IDs;
- channel membership;
- cert serials and expiry dates;
- a pending-operation journal, so an interrupted command resumes on re-run.

---

## 2. CLI design

Global flags: `-f network.yaml`, `--state-dir`, `--dry-run`, `-v/--verbose`, `--yes`, `-o text|json`, `--as <Org>` (the org this operator acts as; in single-operator mode, all locally held orgs).

```
fabricctl up | down | restart | clean [--purge] | status | doctor
fabricctl host add|remove [--migrate]|list|check [host]
fabricctl org add <name> [--peers N] [--host H] [--channels c1,c2]
fabricctl org remove <name> [--purge]
fabricctl org export-definition <name> -o org.json      # public material only
fabricctl org import <org.json> [--channels …]           # produces config update(s)
fabricctl peer add <org> [--host H] [--from-snapshot]
fabricctl peer remove <org> <peer>
fabricctl orderer add [--org O] [--host H] [--force]
fabricctl orderer remove <id> [--force-migrate]
fabricctl channel create|join|list|info <ch>
fabricctl cc deploy|upgrade|list [name]
fabricctl identity enroll|reenroll|revoke|list
fabricctl profile <org> [-o dir]          # connection profile + wallet
fabricctl configupdate export|sign|submit|inspect <file>
fabricctl snapshot <peer> <ch> | restore
fabricctl logs <node> [-f]
fabricctl test [--suite …]
fabricctl exec peer|osnadmin|configtxgen …   # pinned binaries, debugging
```

Execution model: the `topology` planner compares desired state against current state and produces an ordered list of idempotent **actions**.
- `--dry-run` prints that list and stops.
- A normal run executes the actions one at a time, journalling each one in state.
- If a run fails part-way, re-running the same command resumes from the last completed action.

---

## 3. Go package layout

```
cmd/fabricctl/                 main
internal/cli/                  cobra commands (thin; flags → planner → executor)
internal/spec/                 network.yaml types, defaults, validation, profiles
internal/state/                state.json, lock, journal, schema migrations
internal/versions/             embedded versions.env
internal/topology/             pure planner: diff → []Action  (unit-tested, no I/O)
internal/bft/                  quorum math (n, f, quorum), placement safety/scoring
internal/placement/            auto placement + per-physical-host port allocator
internal/host/                 Host interface: Exec/Put/Get; local + ssh impls
internal/docker/               docker CLI over contexts: compose up/rm, pull/load, inspect, health
internal/nodespec/             renderer-independent NodeSpec (image, env, files, ports, volumes, health)
internal/render/               Renderer interface
internal/render/compose/       Docker Compose renderer (k8s renderer can be added later)
internal/pki/                  register (admin side), enroll-on-host, MSP layout, expiry, CRL
internal/fabric/tools/         pinned tarball download + sha256 + exec
internal/fabric/osn/           channel participation REST client (mTLS)
internal/fabric/peer/          peer CLI wrappers: join, lifecycle, snapshot, height
internal/fabric/bftconfig/     consenters, BlockValidation policy, smartbft options (raw protos)
internal/fabric/channelcfg/    fetch → modify (fabric-config + bftconfig) → delta → envelope
internal/configupdate/         multi-party bundle format, sign, merge, verify, submit
internal/orgexchange/          export-definition / import
internal/health/               wait-for-ready: /healthz, block-height convergence, timeouts
internal/preflight/            docker/compose versions, ports, disk, clock, DNS matrix, images
internal/doctor/               drift: spec vs state vs actual containers
internal/profile/              connection profiles + wallets
internal/logx/                 slog: human console + JSONL per command in .fabricctl/logs/
templates/                     core.yaml, orderer.yaml, configtx.yaml, compose, ccaas, monitoring (go:embed)
examples/supply-chain/         network.yaml, chaincode/, client/, scripts/, README.md
tests/                         integration (go test -tags integration), scenario suites
docs/
```

---

## 4. Multi-host design

**Admin machine** (`fabricctl` runs here):
- holds `network.yaml`, the state file, org admin MSPs and the CA bootstrap credentials;
- stores secrets in `.fabricctl/secrets/` (mode 0600, gitignored);
- runs `peer` and `configtxgen` from the pinned tarball;
- talks to orderer admin endpoints directly.
Preflight checks that the admin machine can reach every published peer, orderer-admin and CA port.

**Hosts.** Each host gets:
- one compose project `<name>-<host>`;
- one service per node, started and removed individually with `compose up -d <svc>` and `compose rm -sf <svc>`, never `--remove-orphans`;
- files under `dataDir/<name>/<node>/{msp,tls,config}` (bind mounts, 0700);
- ledger data in named volumes.
`down` stops the containers and keeps the data. `clean` wipes it.

**Keys stay on their host.** Identities are created in two steps:
1. The admin machine *registers* the identity at the org's CA using the registrar identity.
2. The *enrollment* runs on the target host: `docker --context <h> run fabric-ca:1.5.22 fabric-ca-client enroll` with `--csr.hosts` set to the node's SANs (inventory address, FQDN, container name, localhost). The private key is written straight into the node's directory and never leaves that host.
Only public certificates are copied back over SSH. They are needed for the MSP config, the consenter mapping and connection profiles.

**Networking.**
- Nodes publish their ports on the host and advertise `<host.address>:<port>`.
- Every name and IP is in the node's TLS SANs.
- No Swarm and no overlay network.
- **Local mode** uses the same code path. Several "virtual hosts" can point at localhost with separate `dataDir`s. The port allocator keys on the *physical* host, so their ports never collide.

**Preflight** (`host check`, also run by `up` and `host add`):
- SSH access;
- Docker and Compose versions;
- ports free on the target;
- disk space;
- pinned image digests identical on all hosts;
- clock drift (SSH round-trip compensated; warn at 500ms, fail at 5s);
- a DNS resolution matrix: each host resolves every other host's address, checked from inside a container;
- cross-host TCP reachability, tested with a pinned `busybox` listener/probe before nodes exist.

**BFT safety.**
- Quorum math is enforced in `internal/bft` (n, f and quorum as defined in §0).
- The tool refuses a consenter set with n < 4.
- Auto placement spreads orderers across hosts, then zones.
- It warns, and refuses unless `--force` is given, when any host or zone would hold more than f orderers.
- n, f and fault tolerance are printed after every change.
- It also warns that while a 4→5 transition is in progress, quorum is 4 of 4 until the new node has caught up.

**Orderer add**, one at a time:
1. Preflight, and check that all consenters are at the same height.
2. Register the new orderer, and enroll it on its host.
3. Per channel, update #1: consenter (new monotonic ID) plus the recomputed BlockValidation. It is signed by the required orderer-org admins, submitted, and the tool waits until it is committed on the existing nodes.
4. Start the node, `channel join` with the latest config block, and wait for its height to converge.
5. Per channel, update #2: add the org endpoint.

**Orderer remove** runs the reverse:
1. Remove the endpoint.
2. Remove the consenter and recompute BlockValidation.
3. Remove the channel from the node.
4. Stop the node, and optionally revoke its cert.

**Org add:** register and enroll, start peers, add the org to each channel with one update per channel, set anchor peers, join the peers, approve the chaincode for the new org, install it on the new peers, and optionally update the endorsement policy (new sequence).

**Org remove:** update the endorsement policy first, then remove the org from each channel, stop its containers, and run `--purge` if requested.

**Multi-party mode:**
- `configupdate export` writes a bundle: the protobuf `ConfigUpdateEnvelope` plus `meta.json` (channel, base config hash, human-readable diff, required signers, signatures collected so far).
- `sign` prints the decoded diff for review, then appends the signature of the org identity given by `--as`.
- `submit` checks that the policy is satisfiable against the current config, rejects bundles whose base config is stale, and submits through the channel participation API.
- `org export-definition` / `org import` exchange only public material: MSP root/intermediate certs, TLS CA certs, admin OUs and endpoints.

**Monitoring:** optional Prometheus and Grafana (pinned) on one host. They scrape every node's operations endpoint, with target lists generated from state.

---

## 5. Milestones (each verified before moving on)

1. **Static multi-host BFT network + channel + chaincode.** Covers spec/state, host/docker, PKI, templates, compose renderer, `up/down/clean/status/host check`, `channel create/join`, `cc deploy` (ccaas). Verified on local mode with 3 virtual hosts.
2. **Dynamic peer/org add/remove** (single-operator).
3. **Dynamic orderer add/remove** with placement safety, plus the BFT fault-tolerance test.
4. **Multi-party mode:** configupdate bundles, export/import org.
5. **Supply chain example:** chaincode, Go REST client on fabric-gateway, simulation script.
6. **Test suite, docs, CI, release builds:** linux/amd64 and darwin/arm64 static binaries, golangci-lint.

Testing note: the fault-tolerance and placement tests run on localhost with `allowUnsafe: true`. Real multi-host runs are optional, against 2+ VMs (a Multipass script is provided).

---

## 6. Approved decisions

- **D1.** The SmartBFT-specific parts use the Fabric protobuf types directly, in `internal/fabric/bftconfig`. Everything else uses fabric-config. `configtxlator` is not used.
- **D2.** `fabric-ca-client` runs in a pinned container on the target host, so the private key is created there and never moves. Admin-side register and revoke go through a native CA REST client.
- **D3.** `peer` and `configtxgen` come from the pinned 3.1.5 tarball. A SHA256 mismatch is a hard failure. `fabric-admin-sdk` is not used.
- **D4.** The module path is `github.com/your-org/fabricctl`. It is defined once in the Makefile (`MODULE`), and `make rename-module MODULE=…` rewrites `go.mod` and every import. The project is git-initialised locally only.
- **D5.** The example client is written in Go and lives in its own module under `examples/supply-chain/client/`, separate from the CLI, so it can be replaced with a Node client later.

## 7. Placement-safety override rules (approved)

- `consensus.placement.allowUnsafe: true` in `network.yaml` and `--force` on the CLI are equivalent.
- Using the override always prints a loud, multi-line warning: "THIS LAYOUT IS NOT BYZANTINE FAULT TOLERANT", followed by the host that breaks quorum and the orderers on it.
- If **all** hosts are local (`local: true`, `localhost`, or a loopback address), the override is enough on its own.
- If **any** host is non-local, the override is not enough. A second, explicit confirmation is also required:
  - interactively, the operator must type the network name;
  - non-interactively, `--confirm-unsafe-placement=<network-name>` must be given.
  `--yes` does NOT satisfy this confirmation.
- The headline multi-host example uses 4 hosts with one orderer each, so it passes the check with no override.
- The fault-tolerance tests run on localhost with the override.

## 8. Decisions after Milestone 2 (approved)

- Endorsement policies are never rewritten automatically: `org add` warns, and `org remove` refuses until the policy has been updated and upgraded.
- Topology commands edit `network.yaml` in place. Comments must survive every edit type; a dedicated test enforces this.
- Single-operator mode signs config updates with every locally held org admin key. This is documented, and it is refused for `environment: production` layouts (except read-only commands) until multi-party mode exists.

## 9. Milestone 3 scope additions (approved)

1. **Trust concentration.** `maxOrderersPerOrg` (default `f`) is checked alongside host and zone: a warning in development layouts, enforced in production layouts.
2. **Several orderer orgs.** Each has its own CAs. `org add --orderer` adds the org to the channel's Orderer group, then adds its orderers as consenters one at a time.
3. **Supply-chain example (M5).** Each business participant runs one orderer, through its own orderer org.

### Findings during Milestone 3

- Fabric 3.1 rejects orderer orgs with empty endpoints. A new orderer org therefore enters a channel with its endpoints, and the last orderer of an org is removed only through `org remove`.
- SmartBFT followers on an idle channel can take minutes to notice they are behind after a restart. `syncOnStart` now defaults to `true`, and `channel update-consensus` applies options to existing channels.

## 10. Milestone 4: multi-party mode (as built)

- **Policy-aware updates.** Required policies come from the update's write and read sets, using Fabric's mod_policy rules. Admin signatures are evaluated against the implicit-meta and signature policies. If they suffice the update is submitted; otherwise a bundle is written and the command exits with code 3.
- **Production rule.** A production operator may run at most one peer org and one orderer org.
- **Peer-only operators** read config and submit through the orderers' public endpoints, using the pinned `peer` CLI.
- **Channel creation.** A channel whose orderer orgs are not all local is created explicitly by one party; the others `channel join`.
- **Consenter IDs** are taken from the live channel config, so independent operators never collide.

## 11. Milestone 5: supply chain example (as built)

- **Network.** Four participants. Each runs a peer and its own orderer org (one consenter each), so ordering is decentralised. Logistics joins live with `org add`.
- **Chaincode.**
  - Custody transfers use state-based endorsement, with terms agreed by hash in pairwise private collections.
  - ABAC checks the MSP as well as the role attribute.
  - Recalls live in separate keys, so the regulator can act without the owner.
  - Lineage through split and merge drives both provenance and recall impact.
- **Client.** A Fabric Gateway REST API per identity, plus a GS1 Digital Link public trace with a QR code.
- **Verified live.**
  - The full simulation with assertions passes.
  - A receiver-only acceptance is invalidated at validation (`ENDORSEMENT_POLICY_FAILURE`).
  - Private data reads by non-members are refused by Fabric (`memberOnlyRead`).
  - The CouchDB indexes are deployed and chaincode events are received.
- **Core additions** (project-agnostic): users with attributes, `identity enroll|list`, and `profile <org>`.

## 12. Milestone 6 and additional requests (as built)

- **Operations commands:**
  - `doctor`;
  - `identity reenroll|revoke` (nodes keep their key; CRLs are published by config update);
  - `snapshot`, `peer add --from-snapshot` and `restore`;
  - `host add|remove --migrate`.
- **Monitoring.** Prometheus and Grafana, with targets generated from state, a provisioned dashboard, and config mounted as a directory so reloads are seen.
- **Explorer.** The archived Hyperledger Explorer does not support Fabric 3.x, so fabricctl has its own: a Go service on the Fabric Gateway plus a React app, deployed with a read-only identity. *(Decision approved by the user.)*
- **Supply-chain UI.** React + TypeScript + Vite, modular, organised as an API layer, context, hooks, components and features. *(Decision approved by the user.)*
- **Reuse by other projects.** `fabricctl init` scaffolds a project, so it only maintains `network.yaml` and its chaincode.
- **Testing.** `fabricctl test` runs the suites unit, single-operator, multiparty, operations and supply-chain.
- **Safety.** A foreign-project guard: Compose operations refuse projects managed from another state directory.
