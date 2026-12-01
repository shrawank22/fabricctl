import { defineConfig, type ProxyOptions } from "vite";
import react from "@vitejs/plugin-react";
import personas from "./personas.json" with { type: "json" };

// Each persona is one REST API instance (scripts/start-apis.sh): /api/<persona>/... is proxied
// to 127.0.0.1:<API_BASE + offset>. The same table drives the identity switcher in the UI.
const base = Number(process.env.API_BASE ?? 8081);
const proxy: Record<string, ProxyOptions> = {};
for (const p of personas) {
  proxy[`/api/${p.id}`] = {
    target: `http://127.0.0.1:${base + p.offset}`,
    rewrite: (path) => path.replace(`/api/${p.id}`, ""),
  };
}

export default defineConfig({
  plugins: [react()],
  server: { proxy },
  preview: { proxy },
});
