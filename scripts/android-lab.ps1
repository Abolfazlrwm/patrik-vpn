# Android emulator lab: builds the debug APK for the emulator's host alias,
# boots the AVD (WHPX), runs TestAndroidEmulator against the Linux lab
# control plane and a kernel-WireGuard node, then shuts the emulator down.
#
#   . .\scripts\devenv.ps1; . .\scripts\android-env.ps1
#   .\scripts\android-lab.ps1 [-SkipBuild]
param([switch]$SkipBuild)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
. (Join-Path $PSScriptRoot "devenv.ps1")
. (Join-Path $PSScriptRoot "android-env.ps1")
$env:Path = (Join-Path $env:ANDROID_HOME "platform-tools") + ";" + (Join-Path $env:ANDROID_HOME "emulator") + ";" + $env:Path
$logs = Join-Path $root ".cache\logs"
New-Item -ItemType Directory -Force -Path $logs | Out-Null

if (-not $SkipBuild) {
    Push-Location (Join-Path $root "apps\android")
    .\gradlew.bat assembleDebug "-Ppatrik.apiBaseUrl=http://10.0.2.2:18480" "-Ppatrik.webBaseUrl=http://10.0.2.2:3000" "-Dorg.gradle.jvmargs=-Xmx1536m" --no-daemon -q
    if ($LASTEXITCODE -ne 0) { Pop-Location; throw "Gradle build failed" }
    Pop-Location
}
$apk = Get-ChildItem (Join-Path $root "apps\android\app\build\outputs\apk\debug") -Filter *.apk | Select-Object -First 1
if (-not $apk) { throw "debug APK not found" }

$emu = Start-Process -FilePath (Join-Path $env:ANDROID_HOME "emulator\emulator.exe") -PassThru -WindowStyle Hidden `
    -ArgumentList "-avd", "patrik35", "-no-window", "-no-audio", "-no-boot-anim", "-no-snapshot", "-gpu", "swiftshader_indirect", "-memory", "2048" `
    -RedirectStandardOutput (Join-Path $logs "emulator-stdout.txt") -RedirectStandardError (Join-Path $logs "emulator-stderr.txt")
try {
    adb wait-for-device
    $deadline = (Get-Date).AddMinutes(6)
    do { Start-Sleep 3; $booted = (adb shell getprop sys.boot_completed 2>$null).Trim() } until ($booted -eq "1" -or (Get-Date) -gt $deadline)
    if ($booted -ne "1") { throw "emulator did not finish booting" }
    adb shell settings put global window_animation_scale 0
    adb shell settings put global transition_animation_scale 0
    adb shell settings put global animator_duration_scale 0
    $env:PATRIK_ANDROID_APK = $apk.FullName
    go test -tags "linuxlab androidlab" -count=1 -timeout 30m -run TestAndroidEmulator -v ./tests/linuxlab 2>&1 |
        ForEach-Object { "$_" } | Tee-Object -FilePath (Join-Path $logs "android-lab.txt")
    "exit: $LASTEXITCODE"
} finally {
    adb emu kill 2>$null | Out-Null
    Start-Sleep 3
    Stop-Process -Id $emu.Id -Force -ErrorAction SilentlyContinue
}
