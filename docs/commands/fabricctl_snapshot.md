## fabricctl snapshot

Take a ledger snapshot of a channel on a peer (at its last committed block)

```
fabricctl snapshot <org/peer> <channel> [flags]
```

### Options

```
  -h, --help   help for snapshot
```

### Options inherited from parent commands

```
      --confirm-unsafe-placement string   network name; required with --force when hosts are not local
      --dry-run                           print the plan without changing anything
      --export-updates                    write every channel config update to a bundle for review/multi-party signing instead of submitting it
  -f, --file string                       network definition (default "network.yaml")
      --force                             accept a non fault-tolerant orderer placement (same as consensus.placement.allowUnsafe)
  -o, --output string                     output format: text|json (default "text")
      --state-dir string                  state directory (default: .fabricctl next to network.yaml)
  -v, --verbose                           debug output
  -y, --yes                               do not ask for confirmation of destructive operations
```

### SEE ALSO

* [fabricctl](fabricctl.md)	 - Stand up and operate multi-host Hyperledger Fabric 3.x SmartBFT networks

