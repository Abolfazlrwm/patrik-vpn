// Public build overlay for both CI and local Tauri bundling. No signing key is read.
import { mkdirSync, writeFileSync } from "node:fs";

const pubkey = process.env.PATRIK_UPDATER_PUBKEY;
const endpoint = process.env.PATRIK_UPDATER_ENDPOINT;
if (!pubkey?.trim() || !endpoint || new URL(endpoint).protocol !== "https:") {
  throw new Error("Signed bundles require PATRIK_UPDATER_PUBKEY and an HTTPS PATRIK_UPDATER_ENDPOINT");
}
const dir = new URL("../apps/desktop/src-tauri/target/", import.meta.url);
mkdirSync(dir, { recursive: true });
writeFileSync(new URL("patrik-updater.conf.json", dir), JSON.stringify({
  bundle: { createUpdaterArtifacts: true },
  plugins: { updater: { pubkey, endpoints: [endpoint], requireSignedVersion: true } },
}));
