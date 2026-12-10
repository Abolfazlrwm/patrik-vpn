# Runs the Linux platform lab (tests/linuxlab): privileged containers on a
# dedicated Docker network exercise the real Linux platform layer, node agent
# (kernel WireGuard) and API. Evidence goes to .cache/linuxlab/<run>/.
# Only Docker resources named patrik-lab-* are created and removed.
param([switch]$Keep)
$ErrorActionPreference = "Stop"
. "$PSScriptRoot\devenv.ps1"
$c = (Get-PSDrive C).Free / 1GB
if ($c -lt 6) { throw ("C: has only {0:N1} GB free; refusing to start Docker work (see .agent/mission-state.md)" -f $c) }
if ($Keep) { $env:PATRIK_LAB_KEEP = "1" }
Push-Location (Join-Path $PSScriptRoot "..")
try {
    go test -tags linuxlab -count=1 -timeout 30m -v ./tests/linuxlab
} finally {
    Pop-Location
}
