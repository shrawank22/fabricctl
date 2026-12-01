# fabricctl

`fabricctl` stands up and operates **Hyperledger Fabric 3.1** networks with **SmartBFT** ordering across one or more Docker hosts, from a single declarative `network.yaml`.

It is project-agnostic: a Fabric project provides its network definition and its chaincode, and fabricctl does the rest. That covers identities, configuration, containers, channels and the chaincode lifecycle, as well as changes to the running network: orgs, peers, orderers and hosts added or removed, multi-party governance, monitoring and a block explorer.

```
fabricctl init myproject && cd myproject && fabricctl up
```

## Contents

- [What you get](#what-you-get)
- [Quickstart](#quickstart)
- [Using fabricctl for your own project](#using-fabricctl-for-your-own-project)
- [Commands](#commands)
- [SmartBFT safety rules](#smartbft-safety-rules)
- [Operating modes: single operator and multi-party](#operating-modes)
- [Monitoring and explorer](#monitoring-and-explorer)
- [Testing](#testing)
- [Repository layout](#repository-layout)
- More documentation: [architecture](docs/ARCHITECTURE.md), [network.yaml reference](docs/network-yaml.md), [command reference](docs/commands/fabricctl.md), [troubleshooting](docs/TROUBLESHOOTING.md), [supply chain example](examples/supply-chain/README.md)

## What you get

| Area | Details |
|---|---|
| **Fabric** | Version 3.1.5. SmartBFT ordering. No system channel: channels are created and joined through the channel participation API. All versions are pinned in [`versions.env`](versions.env), and images are pinned by digest. |
| **Hosts** | One Docker Compose project per host, reached through `docker context` over SSH. No Swarm and no overlay network. Local development uses the same code path, with "virtual hosts" on one machine. |
| **Identities** | Each org has its own Fabric CA and TLS CA. **Node keys are generated on their own host** and never move. Users carry ABAC attributes. Certificates can be re-enrolled and revoked, and revocation lists are distributed by config update. |
| **Topology changes** | One command each for orgs, peers, orderers (one consenter at a time) and hosts (with migration). Every command is idempotent, resumable after a failure, and previewable with `--dry-run`. |
| **Governance** | Every channel change is checked against the channel's real policies. When other orgs must sign, a bundle file is produced; they review the decoded changes and sign with their own keys. |
| **Chaincode** | Chaincode runs as a service (ccaas), and peers never get the Docker socket. Lifecycle covers install, approve, commit and upgrade, private data collections, and late-joining orgs. |
| **Operations** | `status`, `doctor` (drift detection), snapshots and snapshot-based peer onboarding, `restore`, logs, and optional Prometheus + Grafana and block explorer. |

## Quickstart

**Requirements:**
- Docker Engine 24 or later, with the Compose v2 plugin, on the admin machine.
- Docker on every host, reachable over SSH.
- Go 1.26 or later to build fabricctl.
- Node 22 to build the web UIs.

### On one machine (development)

```sh
make build                                   # ./bin/fabricctl (single static binary)
./bin/fabricctl -f examples/local/network.yaml up
./bin/fabricctl -f examples/local/network.yaml status
./bin/fabricctl -f examples/local/network.yaml cc invoke kv put color blue -C mychannel --as Org1
./bin/fabricctl -f examples/local/network.yaml cc query  kv get color      -C mychannel --as Org2
./bin/fabricctl -f examples/local/network.yaml clean -y
```

### On several machines

1. Write a `network.yaml` listing your hosts. [examples/multihost/network.yaml](examples/multihost/network.yaml) shows four hosts with one orderer each, which passes every safety check.
2. Check the hosts:
   ```sh
   fabricctl host check   # SSH, Docker, clock drift, disk, ports, images, DNS, reachability between hosts
   ```
3. Bring the network up:
   ```sh
   fabricctl up
   ```

### The supply chain demo

The demo covers manufacturer, distributor, retailer and regulator, each running its own orderer, with a web UI, the explorer and Grafana:

```sh
make build explorer-image
cd examples/supply-chain
../../bin/fabricctl up && scripts/start-apis.sh && scripts/simulate.sh && scripts/start-ui.sh
# UI http://127.0.0.1:5173 · explorer and Grafana URLs are printed by `up`
```

## Using fabricctl for your own project

```sh
fabricctl init myproject --orgs 3 --channel trade --chaincode assets   # or --hosts a,b,c,d --ssh-user u, --decentralized
cd myproject
$EDITOR network.yaml chaincode/contract.go
fabricctl up
fabricctl profile Org1 -O profile        # connection profile + wallet for your application
```

`init` generates:
- a commented `network.yaml`;
- a Go chaincode skeleton (contract API, served as a service, with ABAC and ownership examples);
- a Dockerfile and a README.

The chaincode can be written in any language, as long as its directory contains a Dockerfile that serves chaincode-as-a-service on `CHAINCODE_SERVER_ADDRESS` with `CHAINCODE_ID`.

Applications connect with the Fabric Gateway SDK, using the profile. See [`internal/gatewayconn`](internal/gatewayconn) or the [supply chain client](examples/supply-chain/client) for working code.

## Commands

Every command accepts `-f network.yaml`, `--dry-run`, `-v`, `--yes` and `-o json`. The full reference, generated from the CLI, is in [docs/commands](docs/commands/fabricctl.md).

| Command | Purpose |
|---|---|
| `init <dir>` | scaffold a project |
| `up` / `down` / `restart` / `clean` | converge to `network.yaml`, stop (data kept), restart, wipe everything |
| `status` / `doctor` | nodes, health, heights, BFT `n`/`f`/quorum and certificate expiry; drift detection |
| `host add\|remove [--migrate]\|list\|check` | inventory and preflight checks |
| `org add <name> [--peers N]` / `org add <name> --orderer` / `org remove` | peer or orderer organisations |
| `peer add <org> [--from-snapshot]` / `peer remove` | peers, with optional snapshot onboarding |
| `orderer add` / `orderer remove` | SmartBFT consenters, one at a time |
| `channel create\|join\|list\|info\|fetch\|update-consensus` | channels and SmartBFT options |
| `cc deploy\|upgrade\|list\|invoke\|query` | chaincode lifecycle |
| `identity enroll\|reenroll\|revoke\|list` | users with ABAC attributes; certificate lifecycle |
| `profile <org>` | connection profile and wallet |
| `org export-definition` / `org import [--channels]` | exchange public org material between operators |
| `configupdate list\|inspect\|sign\|submit\|export` | multi-party config updates |
| `snapshot` / `restore` | ledger snapshots; rebuild a peer |
| `logs <org/node>` | container logs |
| `test [--suite …]` | automated test suites |

## SmartBFT safety rules

fabricctl enforces these rules in code:

- **Minimum size.** A consenter set needs n ≥ 3f+1 orderers, so at least 4. Removals that would go below 4 are refused. After every change, n, f and the quorum are printed.
- **One consenter at a time.** Before any consenter change, every consenter must be active at the same height.
  - The change goes in its own update: the consenter set plus the recomputed `BlockValidation` policy, verified locally against Fabric's rules first.
  - A new orderer catches up before its endpoint is published. On removal, the endpoint is removed first.
- **Placement safety.** No physical host, no zone, and no organisation may run more than f orderers. The organisation rule exists because one org running all orderers can halt ordering, or change the consenter set, on its own.
  - In development layouts, an org violation is a warning.
  - In production layouts, every violation is enforced. `consensus.placement.allowUnsafe` / `--force` overrides it; on non-local hosts an explicit `--confirm-unsafe-placement=<network-name>` is also required.
- **Peers use BFT block delivery.** Blocks come directly from the orderers with their signatures validated (`deliveryclient.policy: cluster`), and block gossip is off.
- **Restarted orderers resync immediately** (`syncOnStart` on by default). SmartBFT timeouts are configurable, with `lan` and `wan` presets.

## Operating modes

**Single operator.** One `network.yaml` operates every org. This is convenient for development, but every org's admin key sits on one machine.

**Multi-party.** Each participant runs fabricctl with only its own orgs. Other orgs are `external: true`, described by public definitions (`org export-definition` / `org import`).

When a change needs other orgs' signatures, fabricctl writes a **bundle** and exits with code 3 ("pending"):
1. The other orgs run `configupdate inspect` and `sign`. They review the changes decoded from the update itself; the bundle's own description is never trusted.
2. Anyone runs `configupdate submit`.
3. Re-running the original command then continues where it stopped.

Production layouts (`environment: production`) may operate at most one peer org and one orderer org per operator. See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#multi-party-config-updates) for details.

## Monitoring and explorer

```yaml
monitoring: { enabled: true, host: h1 }            # Prometheus + Grafana (pinned images)
explorer:   { enabled: true, host: h1, org: Org1 } # block explorer; build once with `make explorer-image`
```

**Monitoring.** Prometheus scrapes the operations endpoint of every peer, orderer and CA. Its target list is regenerated after every topology change. Grafana comes with a provisioned dashboard showing:
- ledger height per node;
- the BFT committed block, leader and view changes;
- the request pool;
- endorsement latency and failures.

**Explorer.** fabricctl ships its own lightweight explorer, because the Hyperledger Explorer is archived and does not support Fabric 3.x. It is a Go service and a React app that reads through the Fabric Gateway as a dedicated read-only identity. It shows:
- channels and blocks, updated live;
- decoded transactions: creator, chaincode, function and arguments, endorsers, keys written, and private-data hashes;
- committed chaincodes;
- channel configuration, including the BFT consenter set.

## Testing

```sh
make test lint                      # unit tests + golangci-lint
fabricctl test --list
fabricctl test                      # all suites, about 25 min; each on its own fctest-* network
fabricctl test --suite single-operator --suite multiparty
```

| Suite | Covers |
|---|---|
| `unit` | Go unit tests for the core and the examples |
| `single-operator` | network creation; BFT fault tolerance (1 orderer down commits, 2 down stalls, recovery); peer, org and orderer add/remove; placement warnings |
| `multiparty` | four independent operators; definitions, bundles and co-signing; an independent orderer org in the quorum |
| `operations` | doctor, revocation, re-enrolment, snapshots, restore, host migration, monitoring |
| `supply-chain` | the example end to end: simulation, state-based endorsement, UI, explorer, live org join |

## Repository layout

```
cmd/fabricctl, cmd/fabric-explorer      binaries
internal/                               core packages (see docs/ARCHITECTURE.md)
templates/                              node env, compose, configtx, monitoring and init templates (embedded)
explorer/                               explorer web app (React) and image
examples/local, examples/multihost      generic network layouts
examples/supply-chain                   the traceability example (chaincode, REST API, UI, scripts)
tests/                                  scenario suites and fixtures
docs/                                   architecture, references, troubleshooting, plan
```

The Go module path is defined once, in the Makefile. Rename it with `make rename-module MODULE=github.com/acme/fabricctl`.
