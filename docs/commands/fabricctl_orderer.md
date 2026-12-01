## fabricctl orderer

Add or remove SmartBFT orderers (one at a time)

### Options

```
  -h, --help   help for orderer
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
* [fabricctl orderer add](fabricctl_orderer_add.md)	 - Add an orderer and make it a consenter on its org's channels (waits for catch-up)
* [fabricctl orderer remove](fabricctl_orderer_remove.md)	 - Remove a consenter (endpoint first, then consenter); refused below 4 orderers

