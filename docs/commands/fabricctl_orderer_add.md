## fabricctl orderer add

Add an orderer and make it a consenter on its org's channels (waits for catch-up)

```
fabricctl orderer add [flags]
```

### Options

```
  -h, --help          help for add
      --host string   target host (default: placement-safe auto placement)
      --org string    orderer org (required when several are managed here)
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

* [fabricctl orderer](fabricctl_orderer.md)	 - Add or remove SmartBFT orderers (one at a time)

