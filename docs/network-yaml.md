# network.yaml reference

`network.yaml` is the source of truth for a network. Unknown fields are errors. Defaults are applied at load time, so the file stays short. Topology commands edit it in place, preserving comments and formatting.

```yaml
apiVersion: fabricctl/v1          # required
name: demo                        # prefix of compose projects, container names and volumes
environment: development          # development (default) | production
domain: fabric.local              # optional
```

## hosts

```yaml
hosts:
  - name: h1                      # unique
    address: 10.0.0.11            # DNS name or IP; must resolve from every host (it goes into TLS certificates)
    local: false                  # true: run on the admin machine without SSH
    ssh: { user: fabric, port: 22, identityFile: ~/.ssh/id_ed25519 }   # user required for remote hosts
    docker: { context: fabricctl-h1 }   # default; created automatically as ssh://user@address
    dataDir: /var/lib/fabricctl   # default for remote hosts; local hosts use <state-dir>/hosts/<name>
    zone: az-a                    # failure domain used by placement safety
    ports: { range: [7000, 9999] }      # pool for automatic port allocation
```

- **Loopback addresses** (`localhost`, `127.x`) mark a development layout. Containers then reach published ports through `host.docker.internal`.
- **No mixing:** a file may not mix loopback and remote addresses, because remote hosts could not reach the loopback ones.
- **Virtual hosts:** several hosts may share one machine. They share one port pool, and placement safety treats them as a single failure domain.

## consensus

```yaml
consensus:
  type: BFT                       # only SmartBFT is supported
  profile: wan                    # lan | wan timeout presets (default: lan for local layouts, wan otherwise)
  batch: { timeout: 2s, maxMessageCount: 500, absoluteMaxBytes: 10MB, preferredMaxBytes: 2MB }
  smartbft:                       # any field overrides the preset
    requestBatchMaxInterval: 200ms
    requestForwardTimeout: 5s
    requestComplainTimeout: 40s
    requestAutoRemoveTimeout: 3m
    viewChangeResendInterval: 10s
    viewChangeTimeout: 40s
    leaderHeartbeatTimeout: 90s
    leaderHeartbeatCount: 10
    collectTimeout: 2s
    syncOnStart: true             # default true: a restarted orderer catches up at once
    speedUpViewChange: false
  placement:
    maxOrderersPerHost: f         # "f" (default) or an integer
    maxOrderersPerZone: f
    maxOrderersPerOrg: f          # trust concentration: warning in development, enforced in production
    allowUnsafe: false            # accept violations (dev); non-local hosts also need --confirm-unsafe-placement
```

To apply changed SmartBFT options to a running channel, use `fabricctl channel update-consensus <channel>`. This runs its own config update.

## ordererOrgs / peerOrgs

```yaml
ordererOrgs:
  - name: OrdererOrg
    mspID: OrdererOrgMSP          # default <name>MSP
    ca: { host: h1 }              # the org's CA and TLS CA run here
    orderers: { count: 4 }        # shorthand; or explicit:
    # orderers: { nodes: [ { name: orderer1, host: h1, ports: { listen: 0, admin: 0, operations: 0 } } ] }
  - { name: PartnerOrderer, external: true, definition: imports/PartnerOrderer.json }   # another party's org

peerOrgs:
  - name: Org1
    ca: { host: h1 }
    stateDB: couchdb              # couchdb (default) | leveldb
    peers:
      - { name: peer0, host: auto, anchor: true }   # host: auto = least-loaded host; the first peer is anchor by default
    users:
      - { name: app, type: client, attrs: { role: writer } }   # attributes are written into the certificate
  - { name: Org9, external: true, definition: imports/Org9.json }
```

**External orgs** are defined only by their public definition, which `fabricctl org export-definition` produces on the owning operator's side.

## channels

```yaml
channels:
  - name: mychannel
    peerOrgs: [Org1, Org2]
    ordererOrgs: [OrdererOrg]     # default: all orderer orgs
    capabilities: { channel: V3_0, orderer: V2_0, application: V2_5 }
    policies:                     # optional overrides of the implicit-meta rules
      Application/Endorsement: "ANY Endorsement"     # default MAJORITY Endorsement
      Application/LifecycleEndorsement: "MAJORITY Endorsement"
      Application/Admins: "MAJORITY Admins"
      Orderer/Admins: "MAJORITY Admins"
      Channel/Admins: "MAJORITY Admins"
```

## chaincodes

```yaml
chaincodes:
  - name: kv
    path: chaincode/kv            # directory with a Dockerfile (chaincode-as-a-service)
    version: "1.0"
    channels: [mychannel]
    endorsementPolicy: "OR('Org1MSP.peer','Org2MSP.peer')"   # or channelConfigPolicy; default: the channel's Endorsement policy
    collections: collections_config.json
    initRequired: false
```

Changing the source, the version or the policy triggers a new sequence on `cc upgrade` (or `up`).

## Operations tooling

```yaml
monitoring: { enabled: true, host: h1 }                # Prometheus + Grafana
explorer:   { enabled: true, host: h1, org: Org1, image: "" }   # image default: fabricctl/explorer:<fabricctl version>
images:
  registry: registry.local:5000   # optional pull-through mirror for the pinned images
  offlineDir: ./images            # optional `docker save` tarballs for air-gapped hosts
```
