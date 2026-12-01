## fabricctl org

Add or remove organizations

### Options

```
  -h, --help   help for org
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
* [fabricctl org add](fabricctl_org_add.md)	 - Create a peer org, or with --orderer an orderer org, and add it to channels via config updates
* [fabricctl org export-definition](fabricctl_org_export-definition.md)	 - Write an org's public definition (MSP roots, TLS roots, endpoints, consenter certs)
* [fabricctl org import](fabricctl_org_import.md)	 - Register another party's org; with --channels, propose adding it to those channels
* [fabricctl org remove](fabricctl_org_remove.md)	 - Remove a peer org from every channel (config update), then stop its nodes

