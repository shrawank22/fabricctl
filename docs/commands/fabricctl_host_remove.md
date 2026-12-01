## fabricctl host remove

Remove a host; with --migrate, move its peers and orderers elsewhere first (one at a time)

```
fabricctl host remove <name> [flags]
```

### Options

```
  -h, --help        help for remove
      --migrate     re-create the host's peers and orderers on other hosts before removing it
      --to string   migration target host (default: least loaded)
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

* [fabricctl host](fabricctl_host.md)	 - Inspect and check inventory hosts

