import { Link } from "react-router-dom";
import type { BlockSummary } from "../api/types";
import { Hash, Time } from "./common";

export function BlockTable({ channel, blocks }: { channel: string; blocks: BlockSummary[] }) {
  return (
    <table>
      <thead>
        <tr>
          <th>Block</th>
          <th>Transactions</th>
          <th>Data hash</th>
          <th>Time</th>
          <th>Size</th>
        </tr>
      </thead>
      <tbody>
        {blocks.map((b) => (
          <tr key={b.number}>
            <td>
              <Link to={`/${channel}/blocks/${b.number}`}>#{b.number}</Link> {b.isConfig && <span className="badge info">config</span>}
            </td>
            <td>{b.txCount}</td>
            <td>
              <Hash value={b.dataHash} />
            </td>
            <td>
              <Time value={b.timestamp} />
            </td>
            <td>{(b.sizeBytes / 1024).toFixed(1)} KiB</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
