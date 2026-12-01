import { Route, Routes } from "react-router-dom";
import { Layout } from "./components/Layout";
import { BatchDetailPage } from "./features/batches/BatchDetailPage";
import { CreateBatchPage } from "./features/batches/CreateBatchPage";
import { MergePage } from "./features/batches/MergePage";
import { MyBatchesPage } from "./features/batches/MyBatchesPage";
import { RecallsPage } from "./features/recalls/RecallsPage";
import { TracePage } from "./features/trace/TracePage";

export function App() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<MyBatchesPage />} />
        <Route path="batches/new" element={<CreateBatchPage />} />
        <Route path="batches/merge" element={<MergePage />} />
        <Route path="batches/:id" element={<BatchDetailPage />} />
        <Route path="recalls" element={<RecallsPage />} />
        <Route path="trace" element={<TracePage />} />
      </Route>
    </Routes>
  );
}
