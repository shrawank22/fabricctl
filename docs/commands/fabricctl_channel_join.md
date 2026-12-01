## fabricctl channel join

Join this operator's orderers and peers to a channel created by another party

```
fabricctl channel join <channel> [flags]
```

### Options

```
      --block string   genesis block from the channel creator (default: fetch block 0; your org must already be a member)
  -h, --help           help for join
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

* [fabricctl channel](fabricctl_channel.md)	 - Channel operations

