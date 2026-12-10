import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// Tauri expects a fixed dev server port and no clearing of the screen.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  clearScreen: false,
  server: { port: 1420, strictPort: true, host: "127.0.0.1" },
  // The GitHub Pages demo is served from /<repo>/ (VITE_BASE); Tauri loads from "/".
  base: process.env.VITE_BASE ?? "/",
  build: { target: "es2022", sourcemap: false, outDir: process.env.VITE_DEMO === "1" ? "dist-demo" : "dist" },
  envPrefix: ["VITE_", "TAURI_ENV_"],
});
