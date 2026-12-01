## fabricctl configupdate sign

Review and sign a bundle with this operator's org admin key(s)

```
fabricctl configupdate sign <bundle> [flags]
```

### Options

```
  -h, --help         help for sign
  -O, --out string   write the signed bundle here (default: in place)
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

* [fabricctl configupdate](fabricctl_configupdate.md)	 - Multi-party channel config updates: inspect, sign and submit bundles

