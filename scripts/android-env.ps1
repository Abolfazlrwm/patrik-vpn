# Dot-source (". .\scripts\android-env.ps1") after scripts/devenv.ps1 to use the
# repository-local Android toolchain fetched by scripts/fetch-android-toolchain.py.
# Nothing is installed system-wide; everything lives under .toolchains/ and .cache/.
$root = Split-Path -Parent $PSScriptRoot
$jdk = Get-ChildItem (Join-Path $root ".toolchains\jdk") -Directory -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $jdk) { throw "JDK not found under .toolchains/jdk; run: python scripts/fetch-android-toolchain.py" }
$env:JAVA_HOME = $jdk.FullName
$env:ANDROID_HOME = Join-Path $root ".toolchains\android-sdk"
$env:ANDROID_SDK_ROOT = $env:ANDROID_HOME
$env:ANDROID_USER_HOME = Join-Path $root ".cache\android"
# Emulator state (AVDs, snapshots) stays on the project drive as well.
$env:ANDROID_AVD_HOME = Join-Path $root ".cache\android\avd"
$env:ANDROID_EMULATOR_HOME = Join-Path $root ".cache\android"
New-Item -ItemType Directory -Force -Path $env:ANDROID_AVD_HOME | Out-Null
$env:GRADLE_USER_HOME = Join-Path $root ".cache\gradle"
New-Item -ItemType Directory -Force -Path $env:ANDROID_USER_HOME, $env:GRADLE_USER_HOME | Out-Null
$gradle = Get-ChildItem (Join-Path $root ".toolchains\gradle") -Directory -ErrorAction SilentlyContinue | Select-Object -First 1
$paths = @((Join-Path $env:JAVA_HOME "bin"))
if ($gradle) { $paths += (Join-Path $gradle.FullName "bin") }
$env:Path = ($paths -join ";") + ";" + $env:Path
