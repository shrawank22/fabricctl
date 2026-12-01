## fabricctl test

Run the automated test suites (unit + scenario networks under fctest-* names)

### Synopsis

Runs fabricctl's automated suites from the source tree. Scenario suites create real networks
under dedicated names (fctest-*) and remove them afterwards; a full run takes about 25 minutes.

```
fabricctl test [flags]
```

### Options

```
  -h, --help            help for test
      --list            list suites
      --suite strings   run only these suites (repeatable): unit, single-operator, multiparty, operations, supply-chain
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

