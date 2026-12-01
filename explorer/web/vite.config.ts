import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// In development the API is proxied to a running fabric-explorer (default :8090).
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { "/api": process.env.EXPLORER_API ?? "http://127.0.0.1:8090" },
  },
});
