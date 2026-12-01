## fabricctl org add

Create a peer org, or with --orderer an orderer org, and add it to channels via config updates

```
fabricctl org add <name> [flags]
```

### Options

```
      --channels strings   channels to join (default: all)
  -h, --help               help for add
      --host string        host for the org's CA and peers (default: auto placement)
      --orderer            create an orderer org (its orderers become consenters one at a time)
      --orderers int       number of orderers (with --orderer) (default 1)
      --peers int          number of peers (peer org) (default 1)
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

