## fabricctl cc

Chaincode lifecycle (chaincode-as-a-service)

### Options

```
  -h, --help   help for cc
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
* [fabricctl cc deploy](fabricctl_cc_deploy.md)	 - Build, install, run, approve and commit chaincodes
* [fabricctl cc invoke](fabricctl_cc_invoke.md)	 - Submit a transaction as an org admin (endorsed by one peer per channel org)
* [fabricctl cc list](fabricctl_cc_list.md)	 - List deployed chaincodes
* [fabricctl cc query](fabricctl_cc_query.md)	 - Evaluate a chaincode function on a peer of an org
* [fabricctl cc upgrade](fabricctl_cc_upgrade.md)	 - Redeploy chaincodes whose source or version changed (new sequence)

