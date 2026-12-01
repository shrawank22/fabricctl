# Troubleshooting

Start with:

```sh
fabricctl doctor          # drift between network.yaml, state and containers; channel, cert and bundle problems
fabricctl status          # health, heights, BFT n/f/quorum, cert expiry
fabricctl host check      # SSH, Docker, clock, disk, ports, images, DNS, reachability between hosts
fabricctl logs Org1/peer0 --tail 200
```

Every command also writes a JSON-lines log to `.fabricctl/logs/`, including the exact commands it ran.

## Commands and state

| Symptom | Cause and fix |
|---|---|
| A command failed half-way | Fix the cause and **run the same command again**. Completed steps are journalled and skipped. `org add` and `peer add` resume the addition already in progress. |
| `another fabricctl process holds the lock` | Two commands against the same state directory. Wait for the other one to finish. |
| `compose project … is managed from …` | Two networks with the same `name:` on one Docker daemon. fabricctl refuses to touch the other one's containers and volumes. Give your network a different name. |
| `doctor`: "deployed but no longer in network.yaml" | The file was edited or reverted by hand. Re-add the node to the file, or remove it with `peer remove` / `orderer remove`. |
| Exit code **3**, "Pending: … needs more signatures" | This is not a failure. Send the bundle to the listed orgs (`configupdate sign`), submit it, then re-run the command. |
| `bundle is stale` | The channel config changed after the bundle was created. Re-run the original command to produce a fresh bundle. |

## Ordering (SmartBFT)

| Symptom | Cause and fix |
|---|---|
| A transaction takes 30–60 s after an orderer stopped | The stopped orderer was the leader, and a view change takes about `requestComplainTimeout` + `viewChangeTimeout`. This is expected. Lower the timeouts (`profile: lan`) for development. |
| With 2 of 4 orderers down, nothing commits | That is correct BFT behaviour: the quorum is 3 of 4. Bring an orderer back. |
| A restarted orderer stays one block behind | On an idle channel, a follower without `syncOnStart` notices it is behind only on new traffic. `syncOnStart` is on by default; apply it to older channels with `channel update-consensus`. |
| `consensus not settled (heights differ …)` | A consenter change was refused because a node is still catching up. Wait, check `channel info`, then retry. |
| `refusing to remove orderer: consenter set would drop to 3` | The SmartBFT minimum is 4. Add an orderer first. |
| `… is the last orderer of …` | Fabric rejects orderer orgs with no endpoints. Remove the whole org with `org remove`. |
| Placement errors on `up` | More than f orderers on one host, zone or org. Spread them out, or set `consensus.placement.allowUnsafe: true` (development only). Non-local hosts also need `--confirm-unsafe-placement=<name>`. |

## Peers, chaincode, identities

| Symptom | Cause and fix |
|---|---|
| A peer's health check fails on "docker" | The peer is probing the Docker daemon, which fabricctl's peers don't use (`CORE_VM_ENDPOINT` is empty). Use fabricctl's generated config; don't mount the Docker socket. |
| `chaincode definition … exists, but chaincode is not installed` | The peer's volume was wiped. Run `fabricctl restore <peer> --from <healthy peer>`, or `cc deploy` after clearing its install step. |
| `attempted to redefine uncommitted sequence … unchanged content` | The org already approved this definition, typically on an attempt that timed out waiting. fabricctl treats this as success; just re-run. |
| `endorsement policy … still references …` on `org remove` | Update the chaincode's endorsement policy in `network.yaml`, run `cc upgrade`, then retry the removal. |
| A user is rejected with "access denied: channel … creator" | The certificate was revoked (`identity revoke`), or it has expired (`identity list`). Re-enroll, or enroll a new user. |
| `tx creator does not have read access permission on privatedata` | Working as intended: the org is not a member of that private data collection. |

## Hosts and networking

| Symptom | Cause and fix |
|---|---|
| `port … already in use` | Something else is listening. Automatic ports skip ports that are busy at allocation time; fix explicit ports in `network.yaml`. |
| DNS check fails | Every host address must resolve **inside containers** on every host, because the names are in TLS certificates. Fix DNS or `/etc/hosts`. |
| `cannot reach … (firewall?)` | Open the listed peer, orderer and admin ports between hosts. |
| Clock drift warning | Run NTP on all hosts. Certificates and BFT timeouts depend on synchronised clocks. |
| Remote images missing | `up` pulls the pinned images. For air-gapped hosts, set `images.offlineDir` (docker save tarballs) or `images.registry`. |

## Explorer and monitoring

| Symptom | Cause and fix |
|---|---|
| `explorer image … not found` | Run `make explorer-image` (tag = fabricctl version), or set `explorer.image`. Remote hosts receive the image automatically over the Docker context. |
| Grafana shows no dashboard | The provisioning files were unreadable. fabricctl makes the monitoring directory world-readable; re-run `up`. |
| Prometheus targets out of date | Targets are regenerated after every topology command. Run `up` to force a refresh. |
| Supply-chain UI stuck on "Loading…" | The REST APIs aren't running, or are on other ports. Check `scripts/start-apis.sh`; `API_BASE` must match for the UI. |
