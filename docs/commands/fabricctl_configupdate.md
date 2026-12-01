## fabricctl configupdate

Multi-party channel config updates: inspect, sign and submit bundles

### Synopsis

Config updates that need signatures from orgs operated by other parties are written as
bundle files (.fabricctl/updates/). Send a bundle to the other orgs; each reviews and signs it
with its own admin key on its own machine; anyone submits it once the channel's policies are
satisfied. The changes shown are always decoded from the update itself.

### Options

```
  -h, --help   help for configupdate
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
* [fabricctl configupdate export](fabricctl_configupdate_export.md)	 - Copy a pending bundle to a file to send to other orgs
* [fabricctl configupdate inspect](fabricctl_configupdate_inspect.md)	 - Show the decoded changes, required policies and collected signatures
* [fabricctl configupdate list](fabricctl_configupdate_list.md)	 - List pending bundles created by this operator
* [fabricctl configupdate sign](fabricctl_configupdate_sign.md)	 - Review and sign a bundle with this operator's org admin key(s)
* [fabricctl configupdate submit](fabricctl_configupdate_submit.md)	 - Submit a fully signed bundle and wait for it to be committed

