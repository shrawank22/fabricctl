## fabricctl

Stand up and operate multi-host Hyperledger Fabric 3.x SmartBFT networks

### Synopsis

fabricctl manages Hyperledger Fabric networks with SmartBFT ordering across one or more
Docker hosts reached over SSH. network.yaml is the source of truth; every command is
idempotent and resumable, and --dry-run prints the plan without changing anything.

### Options

```
      --confirm-unsafe-placement string   network name; required with --force when hosts are not local
      --dry-run                           print the plan without changing anything
      --export-updates                    write every channel config update to a bundle for review/multi-party signing instead of submitting it
  -f, --file string                       network definition (default "network.yaml")
      --force                             accept a non fault-tolerant orderer placement (same as consensus.placement.allowUnsafe)
  -h, --help                              help for fabricctl
  -o, --output string                     output format: text|json (default "text")
      --state-dir string                  state directory (default: .fabricctl next to network.yaml)
  -v, --verbose                           debug output
  -y, --yes                               do not ask for confirmation of destructive operations
```

### SEE ALSO

* [fabricctl cc](fabricctl_cc.md)	 - Chaincode lifecycle (chaincode-as-a-service)
* [fabricctl channel](fabricctl_channel.md)	 - Channel operations
* [fabricctl clean](fabricctl_clean.md)	 - Remove the network: containers, volumes, on-host data, keys and local state
* [fabricctl completion](fabricctl_completion.md)	 - Generate the autocompletion script for the specified shell
* [fabricctl configupdate](fabricctl_configupdate.md)	 - Multi-party channel config updates: inspect, sign and submit bundles
* [fabricctl doctor](fabricctl_doctor.md)	 - Detect drift between network.yaml, state and running containers; channel, certificate and bundle problems
* [fabricctl down](fabricctl_down.md)	 - Stop all nodes on all hosts; ledgers, keys and state are kept
* [fabricctl host](fabricctl_host.md)	 - Inspect and check inventory hosts
* [fabricctl identity](fabricctl_identity.md)	 - Client/admin identities (with ABAC attributes)
* [fabricctl init](fabricctl_init.md)	 - Create a new project: a commented network.yaml and a chaincode skeleton
* [fabricctl logs](fabricctl_logs.md)	 - Show a node's container logs (e.g. Org1/peer0)
* [fabricctl orderer](fabricctl_orderer.md)	 - Add or remove SmartBFT orderers (one at a time)
* [fabricctl org](fabricctl_org.md)	 - Add or remove organizations
* [fabricctl peer](fabricctl_peer.md)	 - Add or remove peers
* [fabricctl profile](fabricctl_profile.md)	 - Write a connection profile and wallet (identities incl. PRIVATE KEYS) for client applications
* [fabricctl restart](fabricctl_restart.md)	 - Restart all nodes
* [fabricctl restore](fabricctl_restore.md)	 - Rebuild a peer's ledger from snapshots of a healthy peer of the same org
* [fabricctl snapshot](fabricctl_snapshot.md)	 - Take a ledger snapshot of a channel on a peer (at its last committed block)
* [fabricctl status](fabricctl_status.md)	 - Show nodes, health, channel heights, BFT fault tolerance and certificate expiry
* [fabricctl test](fabricctl_test.md)	 - Run the automated test suites (unit + scenario networks under fctest-* names)
* [fabricctl up](fabricctl_up.md)	 - Create or converge the network to network.yaml (idempotent, resumable)
* [fabricctl version](fabricctl_version.md)	 - Print fabricctl and pinned component versions

