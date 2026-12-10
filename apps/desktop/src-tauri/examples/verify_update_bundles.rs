//! Post-bundle release gate. Read-only: no fetch, install, private key or signing.
//! Check the actual artefacts which CI will retain, using the pinned client verifier.
use serde_json::json;
use std::{env, error::Error, fs, path::{Path, PathBuf}};
use tauri::test::{mock_builder, mock_context, noop_assets};
use tauri_plugin_updater::UpdaterExt;

type Result<T> = std::result::Result<T, Box<dyn Error>>;

fn one_bundle(root: &Path, dir: &str, suffix: &str) -> Result<PathBuf> {
    let mut files = Vec::new();
    for entry in fs::read_dir(root.join(dir))? {
        let entry = entry?;
        if entry.file_type()?.is_file() && entry.file_name().to_string_lossy().ends_with(suffix) {
            files.push(entry.path());
        }
    }
    if files.len() != 1 {
        return Err(format!("expected one {suffix} in {dir} (use a clean output directory); found {}", files.len()).into());
    }
    Ok(files.remove(0))
}

fn main() -> Result<()> {
    let root = PathBuf::from(env::args_os().nth(1).ok_or("expected a release bundle directory")?);
    let targets: &[(&str, &str)] = match env::consts::OS {
        "windows" => &[("nsis", ".exe"), ("msi", ".msi")],
        "macos" => &[("macos", ".app.tar.gz")],
        "linux" => &[("appimage", ".AppImage"), ("deb", ".deb")],
        _ => return Err("unsupported desktop bundle target".into()),
    };
    let config: serde_json::Value = serde_json::from_str(include_str!("../tauri.conf.json"))?;
    let version = config["version"].as_str().ok_or("missing Tauri app version")?;
    if version != env!("CARGO_PKG_VERSION") {
        return Err("Cargo and Tauri package versions differ".into());
    }
    // The simulated current version is older than any PATRIK release. The
    // expected version comes from the package, NOT a label in an unverified .sig.
    let mut ctx = mock_context(noop_assets());
    ctx.package_info_mut().version = "0.0.0-0".parse()?;
    ctx.config_mut().plugins.0.insert("updater".into(), json!({
        "pubkey": env::var("PATRIK_UPDATER_PUBKEY")?,
        "endpoints": ["https://unused.invalid/"],
        "requireSignedVersion": true
    }));
    let app = mock_builder().plugin(tauri_plugin_updater::Builder::new().build()).build(ctx)?;
    let verifier = app.handle().updater()?;
    for &(dir, suffix) in targets {
        let path = one_bundle(&root, dir, suffix)?;
        let mut sidecar = path.as_os_str().to_os_string();
        sidecar.push(".sig");
        let signature = fs::read_to_string(PathBuf::from(sidecar))
            .map_err(|e| format!("{}: cannot read .sig: {e}", path.display()))?;
        let offer = verifier.restore_update(json!({
            "version": version, "signature": signature.trim(), "url": "https://unused.invalid/bundle"
        }))?.ok_or("not an update relative to test baseline")?;
        offer.verify(&fs::read(&path)?).map_err(|e| format!("{}: {e}", path.display()))?;
        println!("verified {version}  {}", path.display());
    }
    Ok(())
}
