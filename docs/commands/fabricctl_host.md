## fabricctl host

Inspect and check inventory hosts

### Options

```
  -h, --help   help for host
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
* [fabricctl host add](fabricctl_host_add.md)	 - Add a machine to the inventory, create its docker context, pull images and run preflight checks
* [fabricctl host check](fabricctl_host_check.md)	 - Preflight: SSH, Docker, clock drift, disk, ports, images, DNS and cross-host reachability
* [fabricctl host list](fabricctl_host_list.md)	 - List hosts and the nodes placed on them
* [fabricctl host remove](fabricctl_host_remove.md)	 - Remove a host; with --migrate, move its peers and orderers elsewhere first (one at a time)

