## fabricctl cc query

Evaluate a chaincode function on a peer of an org

```
fabricctl cc query <name> <fn> [args...] [flags]
```

### Options

```
      --as string        org whose identity is used (required)
  -C, --channel string   channel (required)
  -h, --help             help for query
      --user string      enrolled user of that org (default: the org admin)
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

* [fabricctl cc](fabricctl_cc.md)	 - Chaincode lifecycle (chaincode-as-a-service)

