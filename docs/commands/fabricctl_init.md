## fabricctl init

Create a new project: a commented network.yaml and a chaincode skeleton

### Synopsis

Generates everything a Fabric project needs to start: you then only edit network.yaml and
write your chaincode. Default layout: 4 virtual hosts on this machine (development).

```
fabricctl init <dir> [flags]
```

### Options

```
      --chaincode string   chaincode name (default "assets")
      --channel string     channel name (default "main")
      --decentralized      each org also runs its own orderer org (needs >= 4 orgs)
  -h, --help               help for init
      --hosts strings      real host addresses (default: 4 virtual hosts on this machine)
      --name string        network name (default: directory name)
      --orgs int           number of peer organisations (default 2)
      --ssh-user string    SSH user for --hosts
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

