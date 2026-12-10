# Container test for patrik-wg.sh (Docker Desktop, Linux containers).
# Server: ubuntu:24.04 runs the script exactly as on a VPS (apt install, keys, NAT,
# clients). Client: a second container brings the generated .conf up with
# wg-quick, proves the handshake, in-tunnel ping and internet egress through the
# server's NAT, then checks that a removed client can no longer pass traffic.
# Everything runs in container network namespaces; resources are named patrik-wgtest-*
# and removed at the end. Keys stay inside the containers except the client file
# copied to .cache/tmp for the parser check (deleted afterwards).
# Native tools write progress to stderr; Windows PowerShell would turn that into
# terminating errors under "Stop". Every step checks its own result instead.
$ErrorActionPreference = "Continue"
# docker exec output is UTF-8 (the QR code uses block characters).
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$script = Join-Path $PSScriptRoot "patrik-wg.sh"
$net = "patrik-wgtest-net"
$server = "patrik-wgtest-server"
$client = "patrik-wgtest-client"
$tmp = Join-Path $root ".cache\tmp\wgtest"
$results = [System.Collections.Generic.List[string]]::new()

function Step($name, [scriptblock]$check) {
    try {
        $ok = & $check
        if ($ok) { $results.Add("PASS  $name") } else { $results.Add("FAIL  $name") }
    } catch {
        $results.Add("FAIL  $name ($($_.Exception.Message))")
    }
    $results[-1]
}

function Dx([string]$container, [string]$cmd) {
    $out = docker exec $container bash -lc $cmd 2>&1
    $script:lastExit = $LASTEXITCODE
    return ($out | Out-String)
}

function Cleanup {
    docker rm -f $server $client 2>$null | Out-Null
    docker network rm $net 2>$null | Out-Null
    if (Test-Path $tmp) { Remove-Item -Recurse -Force $tmp }
}

Cleanup
New-Item -ItemType Directory -Force $tmp | Out-Null
try {
    docker network create --label patrik.test=wg $net | Out-Null
    $common = @("--label", "patrik.test=wg", "--network", $net, "--cap-add", "NET_ADMIN")
    docker run -d --name $server @common --sysctl net.ipv4.ip_forward=1 ubuntu:24.04 sleep infinity | Out-Null
    docker run -d --name $client @common --sysctl net.ipv4.conf.all.src_valid_mark=1 ubuntu:24.04 sleep infinity | Out-Null
    # The script is copied with LF endings, as it would be downloaded.
    docker cp $script "${server}:/root/patrik-wg.sh" | Out-Null
    $serverIp = (docker inspect -f "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}" $server).Trim()

    $install = Dx $server "cd /root && NO_SYSTEMD=1 WG_ENDPOINT=$serverIp bash patrik-wg.sh install"
    Step "install on ubuntu:24.04 (apt, keys, NAT rules, interface up)" { $lastExit -eq 0 -and $install -match "WireGuard server ready" }
    Step "second install is refused (no overwrite)" { Dx $server "cd /root && NO_SYSTEMD=1 bash patrik-wg.sh install" | Out-Null; $lastExit -ne 0 }
    $add = Dx $server "cd /root && NO_SYSTEMD=1 bash patrik-wg.sh add laptop"
    Step "add client prints QR and writes laptop.conf" { $lastExit -eq 0 -and $add -match "/etc/wireguard/clients/laptop.conf" -and $add -match "█" }
    Dx $server "cd /root && NO_SYSTEMD=1 bash patrik-wg.sh add phone" | Out-Null
    Step "second client gets the next address" { (Dx $server "grep -c 'AllowedIPs = 10.66.66.3/32' /etc/wireguard/wg0.conf").Trim() -eq "1" }
    Step "invalid client name is rejected" { Dx $server "cd /root && NO_SYSTEMD=1 bash patrik-wg.sh add 'x;rm'" | Out-Null; $lastExit -ne 0 }
    Step "files are root-only (umask 077)" { (Dx $server "stat -c %a /etc/wireguard/wg0.conf /etc/wireguard/clients/laptop.conf") -match "^600\s+600" }

    docker cp "${server}:/etc/wireguard/clients/laptop.conf" (Join-Path $tmp "laptop.conf") | Out-Null
    Push-Location $root
    . (Join-Path $root "scripts\devenv.ps1")
    $env:PATRIK_WGQUICK_SAMPLE = Join-Path $tmp "laptop.conf"
    $parse = go test ./networking/wgquick/ -run TestParseSampleFile -count=1 -v 2>&1 | Out-String
    Remove-Item Env:PATRIK_WGQUICK_SAMPLE
    Pop-Location
    Step "generated file is accepted by the PATRIK desktop importer (wgquick.Parse)" { $parse -match "--- PASS: TestParseSampleFile" }

    # Client: wg-quick without resolvconf/IPv6 inside a container (DNS and ::/0
    # are exercised by the desktop app, not by this server test).
    $clientConf = (Get-Content (Join-Path $tmp "laptop.conf")) -notmatch "^DNS" -replace "AllowedIPs = 0.0.0.0/0, ::/0", "AllowedIPs = 0.0.0.0/0"
    Set-Content -Path (Join-Path $tmp "wg0.conf") -Value ($clientConf -join "`n") -NoNewline
    Dx $client "export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq --no-install-recommends wireguard-tools iproute2 iptables iputils-ping curl ca-certificates >/dev/null" | Out-Null
    docker exec $client mkdir -p /etc/wireguard | Out-Null
    docker cp (Join-Path $tmp "wg0.conf") "${client}:/etc/wireguard/wg0.conf" | Out-Null
    $up = Dx $client "chmod 600 /etc/wireguard/wg0.conf && wg-quick up wg0"
    Step "client wg-quick up with the generated config" { $lastExit -eq 0 }
    Step "handshake + in-tunnel ping to 10.66.66.1" { (Dx $client "ping -c 3 -W 2 10.66.66.1") -match " 0% packet loss" }
    Step "client's internet route goes through wg0" { (Dx $client "ip route get 1.1.1.1") -match "dev wg0" }
    $before = (Dx $server "iptables -t nat -L POSTROUTING -v -n -x | awk '/MASQUERADE/ {print `$1; exit}'").Trim()
    $egress = Dx $client "curl -4 -fsS --max-time 15 -o /dev/null -w '%{http_code}' http://example.com"
    $after = (Dx $server "iptables -t nat -L POSTROUTING -v -n -x | awk '/MASQUERADE/ {print `$1; exit}'").Trim()
    Step "internet egress through the server NAT (HTTP $($egress.Trim()), NAT packets $before -> $after)" { $egress.Trim() -match "^(200|30\d)$" -and [int64]$after -gt [int64]$before }
    $wgShow = Dx $server "wg show wg0 latest-handshakes"
    Step "server records a handshake for the client" { $wgShow -match "\s[1-9][0-9]{8,}" }

    $rm = Dx $server "cd /root && NO_SYSTEMD=1 bash patrik-wg.sh remove laptop"
    Step "remove client" { $lastExit -eq 0 -and (Dx $server "grep -c '# client: laptop' /etc/wireguard/wg0.conf; true").Trim() -eq "0" }
    Step "removed client can no longer reach the server through the tunnel" { (Dx $client "ping -c 3 -W 2 10.66.66.1; true") -match "100% packet loss" }
    Step "remaining client intact and server config still valid" { (Dx $server "grep -c '# client: phone' /etc/wireguard/wg0.conf").Trim() -eq "1" -and ((Dx $server "wg-quick strip wg0 >/dev/null && echo ok") -match "ok") }
} finally {
    Cleanup
}
""
$results | Where-Object { $_ -like "FAIL*" } | Measure-Object | ForEach-Object { "failures: $($_.Count) of $($results.Count)" }
