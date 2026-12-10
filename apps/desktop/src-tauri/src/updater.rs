//! Signed in-app updates (tauri-plugin-updater).
//!
//! Every update artefact must carry a minisign signature made with the release
//! key; the matching public key is embedded at build time. The plugin verifies
//! the signature over the downloaded bytes before anything is installed, and
//! with `requireSignedVersion` the signed version must equal the version the
//! update manifest announces (no replay of an older, validly signed release).
//!
//! Updates are compiled in only when both build-time variables are set:
//! * `PATRIK_UPDATER_PUBKEY`   — base64 public key from `tauri signer generate`
//! * `PATRIK_UPDATER_ENDPOINT` — HTTPS URL of the update manifest (`latest.json`)
//!
//! Without them (development and unsigned builds) the app reports updates as
//! disabled instead of trusting an unconfigured key. The webview is not granted
//! the plugin's own commands; it can only call `update_check`/`update_install`.

use serde::Serialize;
use tauri::{AppHandle, Runtime, State};
use tauri_plugin_updater::UpdaterExt;

const PUBKEY: Option<&str> = option_env!("PATRIK_UPDATER_PUBKEY");
const ENDPOINT: Option<&str> = option_env!("PATRIK_UPDATER_ENDPOINT");

/// Whether this build has a configured update key and endpoint.
pub struct UpdaterEnabled(pub bool);

/// Plugin configuration (`plugins.updater`) for a key and manifest URL.
pub fn plugin_config(pubkey: &str, endpoint: &str) -> serde_json::Value {
    serde_json::json!({
        "pubkey": pubkey,
        "endpoints": [endpoint],
        "requireSignedVersion": true
    })
}

/// Registers the updater plugin when the build embeds a key and endpoint.
pub fn install<R: Runtime>(builder: tauri::Builder<R>, context: &mut tauri::Context<R>) -> (tauri::Builder<R>, UpdaterEnabled) {
    match (PUBKEY.filter(|k| !k.trim().is_empty()), ENDPOINT.filter(|e| !e.trim().is_empty())) {
        (Some(pubkey), Some(endpoint)) => {
            context.config_mut().plugins.0.insert("updater".into(), plugin_config(pubkey, endpoint));
            (builder.plugin(tauri_plugin_updater::Builder::new().build()), UpdaterEnabled(true))
        }
        _ => (builder, UpdaterEnabled(false)),
    }
}

#[derive(Serialize)]
pub struct AvailableUpdate {
    version: String,
    notes: Option<String>,
    date: Option<String>,
}

#[derive(Serialize)]
pub struct UpdateStatus {
    enabled: bool,
    current_version: String,
    available: Option<AvailableUpdate>,
}

/// PATRIK manifests must contain an explicit `version`. The plugin also accepts
/// the legacy `name` alias. Do not offer or install an alias-only manifest.
/// The plugin parses semver and checks the newer-version policy; the signature
/// comparison happens later, over the downloaded bytes, not during this check.
async fn check_offer<R: Runtime>(app: &AppHandle<R>) -> Result<Option<tauri_plugin_updater::Update>, String> {
    let update = app.updater().map_err(|e| e.to_string())?.check().await
        .map_err(|e| format!("update check failed: {e}"))?;
    if let Some(offer) = &update {
        if offer.raw_json.get("version").and_then(|value| value.as_str()).is_none() {
            return Err("update manifest has no explicit version".into());
        }
    }
    Ok(update)
}

#[tauri::command]
pub async fn update_check<R: Runtime>(app: AppHandle<R>, enabled: State<'_, UpdaterEnabled>) -> Result<UpdateStatus, String> {
    let current_version = app.package_info().version.to_string();
    if !enabled.0 {
        return Ok(UpdateStatus { enabled: false, current_version, available: None });
    }
    let update = check_offer(&app).await?;
    Ok(UpdateStatus {
        enabled: true,
        current_version,
        available: update.map(|u| AvailableUpdate { version: u.version, notes: u.body, date: u.date.map(|d| d.to_string()) }),
    })
}

/// Downloads, verifies and installs the update, then restarts the app.
/// Returns `false` when there is nothing to install.
#[tauri::command]
pub async fn update_install<R: Runtime>(app: AppHandle<R>, enabled: State<'_, UpdaterEnabled>) -> Result<bool, String> {
    if !enabled.0 {
        return Err("updates are not enabled in this build".into());
    }
    let Some(update) = check_offer(&app).await? else {
        return Ok(false);
    };
    // `download_and_install` verifies the signature (and signed version) over
    // the downloaded bytes before running the installer.
    update.download_and_install(|_, _| {}, || {}).await.map_err(|e| format!("update rejected or failed: {e}"))?;
    app.restart();
}

#[cfg(test)]
mod tests {
    //! Exercises the real plugin verification path against a local HTTP
    //! server with throwaway minisign keys generated per test run.
    use super::{check_offer, plugin_config};
    use base64::{engine::general_purpose::STANDARD, Engine};
    use minisign::KeyPair;
    use std::io::{Cursor, Read, Write};
    use std::net::TcpListener;
    use tauri::test::{mock_builder, mock_context, noop_assets, MockRuntime};

    const ANNOUNCED: &str = "99.0.0";

    fn pubkey(kp: &KeyPair) -> String {
        STANDARD.encode(kp.pk.to_box().expect("public key box").to_string())
    }

    /// Test signatures in the Tauri wire format. `None` models a legacy signature.
    fn sign(kp: &KeyPair, data: &[u8], version: Option<&str>) -> String {
        let trusted = match version {
            Some(v) => format!("timestamp:1765324800\tfile:patrik-vpn-update.bin\tversion:{v}"),
            None => "timestamp:1765324800\tfile:patrik-vpn-update.bin".to_string(),
        };
        let sig = minisign::sign(Some(&kp.pk), &kp.sk, Cursor::new(data), Some(&trusted), Some("signature from tauri secret key"))
            .expect("sign");
        STANDARD.encode(sig.to_string())
    }

    /// Serves the manifest at /latest.json and the artefact at /artifact.
    fn serve(signature: String, artifact: Vec<u8>, fields: serde_json::Value) -> String {
        let listener = TcpListener::bind("127.0.0.1:0").expect("bind");
        let base = format!("http://{}", listener.local_addr().expect("addr"));
        let platform = serde_json::json!({ "signature": signature, "url": format!("{base}/artifact") });
        let mut manifest = fields;
        let request_limit = if manifest.get("version").is_some() { 2 } else { 1 };
        manifest["platforms"] = serde_json::json!({
            "windows-x86_64": platform, "windows-aarch64": platform,
            "linux-x86_64": platform, "linux-aarch64": platform,
            "darwin-x86_64": platform, "darwin-aarch64": platform
        });
        let manifest = manifest.to_string();
        std::thread::spawn(move || {
            for stream in listener.incoming().take(request_limit) {
                let Ok(mut s) = stream else { continue };
                let mut buf = [0u8; 8192];
                let n = s.read(&mut buf).unwrap_or(0);
                let request = String::from_utf8_lossy(&buf[..n]).to_string();
                let body: Vec<u8> = if request.starts_with("GET /latest.json") {
                    manifest.clone().into_bytes()
                } else if request.starts_with("GET /artifact") {
                    artifact.clone()
                } else {
                    Vec::new()
                };
                let _ = write!(s, "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n", body.len());
                let _ = s.write_all(&body);
            }
        });
        format!("{base}/latest.json")
    }

    fn app(trusted: &KeyPair, endpoint: &str) -> tauri::App<MockRuntime> {
        let mut context = mock_context(noop_assets());
        context.config_mut().plugins.0.insert("updater".into(), plugin_config(&pubkey(trusted), endpoint));
        mock_builder().plugin(tauri_plugin_updater::Builder::new().build()).build(context).expect("mock app")
    }

    /// Checks for the update and downloads it; Err means the plugin rejected it.
    fn fetch(trusted: &KeyPair, signature: String, served: Vec<u8>) -> Result<Vec<u8>, String> {
        let endpoint = serve(signature, served, serde_json::json!({"version": ANNOUNCED}));
        let app = app(trusted, &endpoint);
        tauri::async_runtime::block_on(async {
            let update = check_offer(app.handle()).await?;
            let update = update.ok_or("no update offered")?;
            assert_eq!(update.version, ANNOUNCED);
            update.download(|_, _| {}, || {}).await.map_err(|e| e.to_string())
        })
    }

    fn release() -> Vec<u8> {
        b"PATRIK VPN 99.0.0 installer bytes (test artefact)".repeat(64)
    }

    #[test]
    fn genuine_update_is_accepted() {
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let artefact = release();
        let got = fetch(&key, sign(&key, &artefact, Some(ANNOUNCED)), artefact.clone()).expect("genuine update must verify");
        assert_eq!(got, artefact);
    }

    #[test]
    fn tampered_artefact_is_rejected() {
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let artefact = release();
        let signature = sign(&key, &artefact, Some(ANNOUNCED));
        let mut tampered = artefact.clone();
        tampered[100] ^= 0x01;
        let err = fetch(&key, signature, tampered).expect_err("a modified artefact must be rejected");
        assert!(err.to_lowercase().contains("signature") || err.to_lowercase().contains("verif"), "unexpected error: {err}");
    }

    #[test]
    fn artefact_signed_with_another_key_is_rejected() {
        let trusted = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let attacker = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let artefact = release();
        fetch(&trusted, sign(&attacker, &artefact, Some(ANNOUNCED)), artefact).expect_err("a foreign signature must be rejected");
    }

    #[test]
    fn replayed_older_release_is_rejected() {
        // A genuine, validly signed 1.0.0 artefact announced as 99.0.0.
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let artefact = release();
        let err = fetch(&key, sign(&key, &artefact, Some("1.0.0")), artefact).expect_err("version mismatch must be rejected");
        assert!(err.contains("1.0.0"), "unexpected error: {err}");
    }

    #[test]
    fn signature_without_version_is_rejected() {
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let artefact = release();
        fetch(&key, sign(&key, &artefact, None), artefact).expect_err("requireSignedVersion must reject unversioned signatures");
    }

    #[test]
    fn manifest_requires_an_explicit_version() {
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        for fields in [serde_json::json!({}), serde_json::json!({"name": ANNOUNCED})] {
            let bytes = release();
            let endpoint = serve(sign(&key, &bytes, Some(ANNOUNCED)), bytes, fields);
            let app = app(&key, &endpoint);
            match tauri::async_runtime::block_on(check_offer(app.handle())) {
                Err(e) => assert!(e.contains("version"), "unexpected rejection: {e}"),
                Ok(_) => panic!("manifest missing version was not rejected"),
            }
        }
    }

    #[test]
    fn cli_versioned_signature_is_accepted_by_client() {
        // Exercise the pinned packaging CLI, not just the Rust signature fixture.
        // Only artefact bytes and the detached signature reach disk. Do not let
        // any configured release key or key path enter the signer invocation.
        use std::{fs, path::Path, process::{Command, Stdio}};
        let crate_dir = Path::new(env!("CARGO_MANIFEST_DIR"));
        let tmp = crate_dir.join("../../../.cache/tmp");
        fs::create_dir_all(&tmp).expect("project temp directory");
        let dir = tempfile::tempdir_in(tmp).expect("isolated fixture directory");
        let artifact = dir.path().join("fixture.bin");
        let bytes = release();
        fs::write(&artifact, &bytes).expect("write fixture");
        // The CLI treats an empty password as "none given" and prompts on
        // stdin, so the ephemeral test key uses a throwaway password.
        const TEST_PASSWORD: &str = "patrik-ephemeral-test-key";
        let key = KeyPair::generate_encrypted_keypair(Some(TEST_PASSWORD.to_owned())).expect("ephemeral key");
        let key_box = key.sk.to_box(None).expect("key box");
        let status = Command::new("node")
            .arg(crate_dir.join("../node_modules/@tauri-apps/cli/tauri.js"))
            .args(["signer", "sign", "--app-version", ANNOUNCED])
            .arg(&artifact)
            .env_remove("TAURI_SIGNING_PRIVATE_KEY_PATH")
            .env("TAURI_SIGNING_PRIVATE_KEY", STANDARD.encode(key_box.to_bytes()))
            .env("TAURI_SIGNING_PRIVATE_KEY_PASSWORD", TEST_PASSWORD)
            .stdin(Stdio::null()).stdout(Stdio::null()).stderr(Stdio::null())
            .status().expect("start locked Tauri CLI");
        assert!(status.success(), "test-key signing failed: {status}");
        let sig = fs::read_to_string(dir.path().join("fixture.bin.sig")).expect("CLI signature");
        let got = fetch(&key, sig.trim().to_owned(), bytes.clone()).expect("verify CLI signature");
        assert_eq!(got, bytes);
    }

    #[test]
    fn edited_trusted_version_is_not_a_valid_signature() {
        let key = KeyPair::generate_unencrypted_keypair().expect("keypair");
        let bytes = release();
        let old = sign(&key, &bytes, Some("1.0.0"));
        let decoded = String::from_utf8(STANDARD.decode(old).expect("base64")).expect("signature box");
        let edited = decoded.replace("\tversion:1.0.0", &format!("\tversion:{ANNOUNCED}"));
        assert_ne!(edited, decoded);
        let err = fetch(&key, STANDARD.encode(edited), bytes)
            .expect_err("editing the trusted comment must invalidate its global signature");
        assert!(err.contains("signature verification failed"), "unexpected rejection: {err}");
    }
}
