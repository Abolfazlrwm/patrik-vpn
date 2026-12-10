# Reads the service-related tables of an MSI without installing it (read-only
# Windows Installer database access; no elevation needed).
#
#   .\scripts\inspect-msi.ps1 -Msi "apps\desktop\src-tauri\target\release\bundle\msi\PATRIK VPN_0.1.0_x64_en-US.msi" [-Require]
#
# With -Require the script fails unless the MSI installs patrik-daemon.exe once
# and registers, starts, stops and removes the "PatrikVPN" service natively.
param(
    [Parameter(Mandatory = $true)][string]$Msi,
    [switch]$Require
)
$ErrorActionPreference = "Stop"
$path = (Resolve-Path $Msi).Path
$installer = New-Object -ComObject WindowsInstaller.Installer
$db = $installer.GetType().InvokeMember("OpenDatabase", "InvokeMethod", $null, $installer, @($path, 0)) # 0 = read-only

function Invoke-MsiQuery([string]$Sql, [string[]]$Columns) {
    try {
        $view = $db.GetType().InvokeMember("OpenView", "InvokeMethod", $null, $db, @($Sql))
    } catch {
        return $null # table not present
    }
    $view.GetType().InvokeMember("Execute", "InvokeMethod", $null, $view, $null) | Out-Null
    $rows = @()
    while ($true) {
        $record = $view.GetType().InvokeMember("Fetch", "InvokeMethod", $null, $view, $null)
        if ($null -eq $record) { break }
        $row = [ordered]@{}
        for ($i = 1; $i -le $Columns.Count; $i++) {
            $row[$Columns[$i - 1]] = $record.GetType().InvokeMember("StringData", "GetProperty", $null, $record, @($i))
        }
        $rows += [pscustomobject]$row
    }
    $view.GetType().InvokeMember("Close", "InvokeMethod", $null, $view, $null) | Out-Null
    return , $rows
}

$queries = [ordered]@{
    "ServiceInstall"                 = @("SELECT ServiceInstall, Name, DisplayName, ServiceType, StartType, ErrorControl, StartName, Component_, Description FROM ServiceInstall",
        @("ServiceInstall", "Name", "DisplayName", "ServiceType", "StartType", "ErrorControl", "StartName", "Component_", "Description"))
    "ServiceControl"                 = @("SELECT ServiceControl, Name, Event, Wait, Component_ FROM ServiceControl",
        @("ServiceControl", "Name", "Event", "Wait", "Component_"))
    "MsiServiceConfig"               = @("SELECT MsiServiceConfig, Name, Event, ConfigType, Argument, Component_ FROM MsiServiceConfig",
        @("MsiServiceConfig", "Name", "Event", "ConfigType", "Argument", "Component_"))
    "MsiServiceConfigFailureActions" = @("SELECT MsiServiceConfigFailureActions, Name, Event, ResetPeriod, Actions, DelayActions, Component_ FROM MsiServiceConfigFailureActions",
        @("MsiServiceConfigFailureActions", "Name", "Event", "ResetPeriod", "Actions", "DelayActions", "Component_"))
    "File (daemon, wintun)"          = @("SELECT File, Component_, FileName, FileSize FROM File",
        @("File", "Component_", "FileName", "FileSize"))
    "Component (service)"            = @("SELECT Component, Directory_, Attributes, KeyPath FROM Component WHERE Component = 'PatrikDaemonService'",
        @("Component", "Directory_", "Attributes", "KeyPath"))
}

$result = [ordered]@{}
foreach ($name in $queries.Keys) {
    $rows = Invoke-MsiQuery $queries[$name][0] $queries[$name][1]
    if ($name -like "File*" -and $rows) {
        $rows = @($rows | Where-Object { $_.FileName -match "patrik-daemon\.exe|wintun\.dll" })
    }
    $result[$name] = $rows
    "== $name"
    if ($null -eq $rows) { "   (table not present)" }
    elseif ($rows.Count -eq 0) { "   (no rows)" }
    else { $rows | Format-List | Out-String -Width 200 }
}

if ($Require) {
    $failures = @()
    $svc = @($result["ServiceInstall"] | Where-Object { $_.Name -eq "PatrikVPN" })
    if ($svc.Count -ne 1) { $failures += "ServiceInstall row for PatrikVPN missing" }
    else {
        if ($svc[0].ServiceType -ne "16") { $failures += "ServiceType $($svc[0].ServiceType) != 16 (own process)" }
        if ($svc[0].StartType -ne "2") { $failures += "StartType $($svc[0].StartType) != 2 (automatic)" }
        if ($svc[0].StartName -and $svc[0].StartName -ne "LocalSystem") { $failures += "account $($svc[0].StartName) != LocalSystem" }
    }
    # Event bits: 0x1 start on install, 0x2 stop on install, 0x20 stop on uninstall, 0x80 delete on uninstall.
    $ctl = @($result["ServiceControl"] | Where-Object { $_.Name -eq "PatrikVPN" })
    if ($ctl.Count -ne 1) { $failures += "ServiceControl row for PatrikVPN missing" }
    else {
        $ev = [int]$ctl[0].Event
        foreach ($bit in @(@(0x1, "start on install"), @(0x2, "stop on install/upgrade"), @(0x20, "stop on uninstall"), @(0x80, "delete on uninstall"))) {
            if (($ev -band $bit[0]) -eq 0) { $failures += "ServiceControl does not $($bit[1]) (Event=$ev)" }
        }
        if ($ctl[0].Wait -ne "1") { $failures += "ServiceControl does not wait for the service" }
    }
    $sid = @($result["MsiServiceConfig"] | Where-Object { $_.Name -eq "PatrikVPN" -and $_.ConfigType -eq "5" })
    if ($sid.Count -lt 1 -or $sid[0].Argument -ne "1") { $failures += "service SID type is not 'unrestricted' (MsiServiceConfig ConfigType 5, Argument 1)" }
    # Restart-on-failure is applied by the service itself at start (WiX 3's
    # MsiServiceConfigFailureActions rows fail ICE102), so it is not required here.
    $daemonFiles = @($result["File (daemon, wintun)"] | Where-Object { $_.FileName -match "patrik-daemon\.exe" })
    if ($daemonFiles.Count -ne 1) { $failures += "patrik-daemon.exe is installed $($daemonFiles.Count) times (want 1)" }
    elseif ($svc.Count -eq 1 -and $daemonFiles[0].Component_ -ne $svc[0].Component_) { $failures += "the service is not in the daemon's component" }
    $comp = @($result["Component (service)"])
    if ($comp.Count -ne 1 -or $comp[0].KeyPath -ne $daemonFiles[0].File) { $failures += "service component key path is not patrik-daemon.exe" }
    if (-not ($result["File (daemon, wintun)"] | Where-Object { $_.FileName -match "wintun\.dll" })) { $failures += "wintun.dll missing" }
    if ($failures.Count -gt 0) {
        $failures | ForEach-Object { Write-Host "FAIL: $_" }
        exit 1
    }
    Write-Host "PASS: MSI installs patrik-daemon.exe once and registers/starts/stops/removes the PatrikVPN service (auto start, LocalSystem, unrestricted SID)"
}
