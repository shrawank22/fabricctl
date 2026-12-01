# Architecture

## Overview

```
                      admin machine                                   hosts (any number)
 ┌──────────────────────────────────────────────┐        ┌───────────────────────────────────┐
 │ network.yaml ──► fabricctl ──► .fabricctl/    │  SSH   │ docker compose project <net>-<host>│
 │  (source of     engine        state.json      │ ─────► │  CAs, orderers, peers, CouchDB,    │
 │   truth)          │           org admin MSPs  │ docker │  chaincode-as-a-service, monitoring│
 │                   │           bundles, logs   │context │  explorer                          │
 │   pinned peer/configtxgen ── channel particip.│ ─────► │ dataDir/<net>/nodes/<org>/<node>/  │
 │   (SHA256-verified)          API (mTLS)       │  TLS   │  msp/ tls/ (keys generated HERE)   │
 └──────────────────────────────────────────────┘        └───────────────────────────────────┘
```

**The admin machine runs fabricctl and holds:**
- `network.yaml`;
- the state directory: org admin identities and CA bootstrap secrets (all mode 0600);
- the pinned Fabric binaries.

It never holds node private keys.

**Hosts** run containers only. Each host is one Docker Compose project, and services are started and removed individually.

## Packages

| Package | Responsibility |
|---|---|
| `spec` | the `network.yaml` model, defaults (incl. SmartBFT lan/wan presets), validation, comment- and format-preserving editor |
| `state` | `state.json`: placement, ports, consenter IDs, chaincode sequences, step journal; file lock and atomic writes |
| `bft` | quorum math; placement rules per host, zone and org; the override policy |
| `placement` | auto placement; port allocation per physical host, with collision detection |
| `host` | local and SSH execution, file transfer (atomic, mode-preserving) |
| `docker` | Compose per host (with a foreign-project guard), images, image transfer, health waits |
| `pki` | key and CSR generation; native Fabric CA REST client (enroll, register, re-enroll, revoke); on-host enrollment |
| `nodespec`, `render`, `render/compose` | renderer-independent container specs, rendered to Compose; a Kubernetes renderer would plug in here |
| `fabric/tools` | pinned release tarball: download, SHA256 verification, path-safe extraction |
| `fabric/osn` | channel participation API client (list, join, remove, fetch block, config update) |
| `fabric/peer` | `peer` CLI wrappers: channel join, lifecycle, snapshots, invoke and query |
| `fabric/bftconfig` | SmartBFT consenter mapping, `BlockValidation` policy and options, on raw protos (fabric-config has no BFT support) |
| `fabric/channelcfg` | config extraction, update computation, signing, envelopes, org definitions, policy evaluation, change descriptions |
| `configupdate` | multi-party bundle format: integrity checks, signature verification |
| `engine` | orchestration: up/down, CAs, identities, nodes, channels, chaincode, topology changes, orderers, multi-party, doctor, snapshots, hosts, monitoring, explorer |
| `explorer`, `gatewayconn` | block explorer service; profile → Fabric Gateway connection |
| `scaffold` | `fabricctl init` |
| `cli` | cobra commands (thin: parse, call the engine, print) |

## Execution model

Every operation is a sequence of **steps**:
- **Journalled steps** (`Engine.Step`) run once. Their completion is recorded in `state.json`, so re-running an interrupted command resumes where it stopped.
- **Reconciliation steps** (`Engine.Always`) run every time and are idempotent, for example `compose up` or config updates computed against the live config.
- **`--dry-run`** prints the steps without running any of them.

`network.yaml` is the source of truth. Topology commands edit it through a YAML-node editor that preserves comments, blank lines and flow style. A no-op save reproduces the file byte for byte, and tests enforce this.

## Identities and keys

- **CAs.** Each org runs two Fabric CA servers: one issuing enrollment certificates and one issuing TLS certificates. MSPs use NodeOUs.
- **Node identities.** The admin machine *registers* the identity at the CA. The **enrollment** then runs on the node's own host, in a pinned `fabric-ca-client` container, so the private key is created there and never leaves. Only the public certificates are copied back.
- **Admins and users.** These are enrolled on the admin machine. Users carry attributes in their certificate (`--attr role=…`), which chaincode reads for ABAC.
- **Re-enrolment.** Users get a new key. Peers and orderers are re-enrolled on their host and **keep their key**: since Fabric 3.1.2, a BFT consenter's certificate can rotate without a config update as long as its public key is unchanged.
- **Revocation.** The CA revokes the certificate and returns a new CRL. That CRL is placed in the org's MSP on every channel through a config update, which the org signs itself.

## Channel config updates

All config changes go through one routine (`engine.UpdateChannel`):

1. Fetch the latest config, through a local orderer's admin API, or through the deliver service with the peer CLI for operators without orderer rights.
2. Apply the change: fabric-config for orgs, policies and anchor peers; `bftconfig` for consenters and SmartBFT options.
3. Compute the update. If nothing changed, it is a no-op, which is what makes commands re-runnable.
4. Sign with the admin identities **this operator holds**.
5. **Evaluate the channel's actual policies** (`channelcfg.RequiredPolicies` and `Missing`), following Fabric's rules:
   - an element whose version changes must satisfy its current `mod_policy`;
   - a group's relative policy resolves against the group itself, a value's against its containing group;
   - implicit-meta (`MAJORITY Admins`) and signature policies are both evaluated.
6. If the signatures suffice, submit (channel participation API or broadcast) and wait until the config sequence moves. Otherwise, write a **bundle** and return a pending result (exit code 3).

### Multi-party config updates

A bundle (`configupdate`) contains:
- the channel name;
- the base config sequence (stale bundles are rejected and pruned);
- the update bytes;
- the signatures collected so far.

An ID derived from the update detects tampering. Every signature is verified against the certificate in its header, including the claimed MSP.

`inspect` and `sign` show changes **decoded from the update bytes**, against the signer's own copy of the channel config: orgs added or removed, consenters ±, anchor peers, endpoints, policies. A signer therefore never relies on a description written by the proposer.

Org definitions (`org export-definition`) carry only public material:
- CA and TLS roots;
- anchor peers and orderer endpoints;
- consenter certificates, for orderer orgs.

The rules for who does what:
- **Creating a channel:** a channel whose orderer orgs are all local is created by `up`. Otherwise one party runs `channel create`, and the others `channel join --block`.
- **Joining later:** orgs join from block 0; orderers added later join from the latest config block.
- **Consenter IDs** are allocated from the live config, so independent operators never collide.

## SmartBFT specifics

- **`BlockValidation`.** The orderer requires this policy to equal `ceil((n+f+1)/2)`-of-n over the consenter identities, in mapping order. `bftconfig` rebuilds it byte-identically to `configtxgen` (tested against a real 3.1.5 genesis block) and verifies the result before submitting.
- **Adding an orderer:** settle → consenter update → join from the latest config block and catch up → endpoint update.
- **Removing an orderer:** endpoint update first, then the consenter update. An org's last orderer goes only through `org remove`, because Fabric rejects orderer orgs without endpoints; for the same reason, new orderer orgs enter a channel with their endpoints.
- **Leader rotation** is always off; the 3.1 verifier rejects it.
- **`syncOnStart`** is on by default. Without it, a restarted follower on an idle channel only notices it is behind after minutes.

## Networking

Nodes publish their ports on the host and advertise `<host address>:<port>`. TLS certificates cover every name in use:
- the inventory address;
- the container name;
- `localhost` and `127.0.0.1`;
- for loopback layouts, `host.docker.internal`, which containers use to reach the host.

Containers on the same host talk directly only for CouchDB and chaincode-as-a-service; both are unpublished and stay on the host's private Docker network.

## Security model (summary)

| Asset | Where | Protection |
|---|---|---|
| Node private keys | their host only | generated there; files 0600; never transferred |
| Org admin keys | admin machine of the operator owning the org | 0600, gitignored; production: one participant per operator |
| CA bootstrap secrets | admin machine; CA host's config file | 0600; passed via env-file over the Docker context |
| Config updates | bundles (public) | per-signature verification, decoded review, stale detection |
| Private data | collections on member peers | `memberOnlyRead/Write`; only hashes on the ledger |
