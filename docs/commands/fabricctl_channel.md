## fabricctl channel

Channel operations

### Options

```
  -h, --help   help for channel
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
* [fabricctl channel create](fabricctl_channel_create.md)	 - Create a channel defined in network.yaml and join its orderers and peers
* [fabricctl channel fetch](fabricctl_channel_fetch.md)	 - Fetch a block (e.g. the genesis block to give to other parties)
* [fabricctl channel info](fabricctl_channel_info.md)	 - Show orderer heights and status for a channel
* [fabricctl channel join](fabricctl_channel_join.md)	 - Join this operator's orderers and peers to a channel created by another party
* [fabricctl channel list](fabricctl_channel_list.md)	 - List channels and their members
* [fabricctl channel update-consensus](fabricctl_channel_update-consensus.md)	 - Apply SmartBFT options from network.yaml (timeouts, syncOnStart) to an existing channel

