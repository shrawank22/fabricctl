import { Link } from "react-router-dom";
import type { Batch } from "../api/types";
import { StatusBadge } from "./ui";

export function BatchTable({ batches, empty = "No batches." }: { batches: Batch[]; empty?: string }) {
  if (batches.length === 0) return <p className="muted">{empty}</p>;
  return (
    <table>
      <thead>
        <tr>
          <th>Batch</th>
          <th>Product</th>
          <th>GTIN / lot</th>
          <th>Quantity</th>
          <th>Owner</th>
          <th>Status</th>
        </tr>
      </thead>
      <tbody>
        {batches.map((b) => (
          <tr key={b.id}>
            <td>
              <Link to={`/batches/${encodeURIComponent(b.id)}`}>{b.id}</Link>
            </td>
            <td>{b.product}</td>
            <td>
              {b.gtin} / {b.lot}
            </td>
            <td>
              {b.quantity} {b.unit}
            </td>
            <td>{b.owner}</td>
            <td>
              <StatusBadge status={b.status} />
              {b.pendingTransfer && <span className="muted"> → {b.pendingTransfer.to}</span>}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
