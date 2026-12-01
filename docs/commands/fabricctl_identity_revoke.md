## fabricctl identity revoke

Revoke an identity at its CA and publish the CRL in the org's MSP on every channel

```
fabricctl identity revoke <org> <name> [flags]
```

### Options

```
  -h, --help            help for revoke
      --reason string   revocation reason (RFC 5280 name) (default "keycompromise")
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

* [fabricctl identity](fabricctl_identity.md)	 - Client/admin identities (with ABAC attributes)

