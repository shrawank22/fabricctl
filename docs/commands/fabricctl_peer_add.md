## fabricctl peer add

Add a peer: identity (key generated on its host), containers, channel joins, chaincodes

```
fabricctl peer add <org> [flags]
```

### Options

```
      --from-snapshot string   onboard from ledger snapshots of this peer of the same org (org/name) instead of replaying all blocks
  -h, --help                   help for add
      --host string            target host (default: auto placement)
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

* [fabricctl peer](fabricctl_peer.md)	 - Add or remove peers

