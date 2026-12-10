# Dot-source this file (". .\scripts\devenv.ps1") to keep every build cache and
# temporary file inside the repository's .cache directory (gitignored) instead
# of the user profile drive.
$root = Split-Path -Parent $PSScriptRoot
$cache = Join-Path $root ".cache"
foreach ($d in "go-build", "gomod", "tmp", "pnpm-store", "pnpm-cache", "cargo", "gradle", "pip") {
    New-Item -ItemType Directory -Force -Path (Join-Path $cache $d) | Out-Null
}
$env:GOCACHE = Join-Path $cache "go-build"
$env:GOMODCACHE = Join-Path $cache "gomod"
$env:PIP_CACHE_DIR = Join-Path $cache "pip"
$env:GOTMPDIR = Join-Path $cache "tmp"
$env:TMP = Join-Path $cache "tmp"
$env:TEMP = Join-Path $cache "tmp"
$env:npm_config_store_dir = Join-Path $cache "pnpm-store"
$env:npm_config_cache = Join-Path $cache "pnpm-cache"
$env:CARGO_HOME_PATRIK = Join-Path $cache "cargo"
# Crate registry and git checkouts on D: (rustup toolchains stay where rustup put them).
$env:CARGO_HOME = $env:CARGO_HOME_PATRIK
$env:GRADLE_USER_HOME = Join-Path $cache "gradle"

# Test settings (database/redis URLs, xray path) live in .env.test.
$envFile = Join-Path $root ".env.test"
if (Test-Path $envFile) {
    Get-Content $envFile | ForEach-Object {
        if ($_ -match '^\s*([A-Z0-9_]+)=(.*)$') { Set-Item -Path "env:$($Matches[1])" -Value $Matches[2] }
    }
}
