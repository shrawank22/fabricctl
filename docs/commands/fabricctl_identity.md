## fabricctl identity

Client/admin identities (with ABAC attributes)

### Options

```
  -h, --help   help for identity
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
* [fabricctl identity enroll](fabricctl_identity_enroll.md)	 - Declare a user in network.yaml (attributes go into its certificate) and enroll it
* [fabricctl identity list](fabricctl_identity_list.md)	 - List enrolled identities and certificate expiry
* [fabricctl identity reenroll](fabricctl_identity_reenroll.md)	 - Renew a certificate (users/admins: new key; peers/orderers: on their host with the same key, then restart)
* [fabricctl identity revoke](fabricctl_identity_revoke.md)	 - Revoke an identity at its CA and publish the CRL in the org's MSP on every channel

