## fabricctl host add

Add a machine to the inventory, create its docker context, pull images and run preflight checks

```
fabricctl host add <name> --address <addr> [flags]
```

### Options

```
      --address string    DNS name or IP reachable from every other host (required)
      --data-dir string   data directory on the host
  -h, --help              help for add
      --ssh-key string    SSH private key file
      --ssh-port int      SSH port (default 22)
      --ssh-user string   SSH user (remote hosts)
      --zone string       failure domain (rack, datacentre, region)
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

