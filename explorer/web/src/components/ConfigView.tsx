import type { ConfigSummary } from "../api/types";

/** Channel members and the SmartBFT consenter set with its fault tolerance. */
export function ConfigView({ config }: { config: ConfigSummary }) {
  const n = config.consenters?.length ?? 0;
  const f = Math.floor((n - 1) / 3);
  const quorum = Math.ceil((n + f + 1) / 2);
  return (
    <div className="grid2">
      <div>
        <h3>Members</h3>
        <p>
          <b>Application orgs:</b> {config.applicationOrgs.join(", ")}
        </p>
        <p>
          <b>Orderer orgs:</b> {config.ordererOrgs.join(", ")}
        </p>
        <p className="muted">Config sequence {config.sequence}</p>
      </div>
      <div>
        <h3>
          {config.consensusType} consenters: n={n}, f={f}, quorum={quorum}
        </h3>
        <table>
          <thead>
            <tr>
              <th>ID</th>
              <th>Endpoint</th>
              <th>Org</th>
            </tr>
          </thead>
          <tbody>
            {(config.consenters ?? []).map((c) => (
              <tr key={c.id}>
                <td>{c.id}</td>
                <td>
                  {c.host}:{c.port}
                </td>
                <td>{c.msp}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
