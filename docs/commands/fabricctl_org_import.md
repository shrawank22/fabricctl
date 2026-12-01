## fabricctl org import

Register another party's org; with --channels, propose adding it to those channels

```
fabricctl org import <definition.json> [flags]
```

### Options

```
      --channels strings   channels to add the org to (creates config update bundles)
  -h, --help               help for import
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

* [fabricctl org](fabricctl_org.md)	 - Add or remove organizations

