# Local API load test (k6) — numbers are local measurements on this machine,
# not a capacity statement for production.
#
#   . .\scripts\devenv.ps1
#   .\scripts\perf-api.ps1
#
# Needs the test containers patrik-test-pg / patrik-test-redis (see .env.test)
# and k6 in .toolchains\bin. Uses its own database (patrik_perf) and Redis DB 3.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
. (Join-Path $PSScriptRoot "devenv.ps1")
$stamp = (Get-Date).ToUniversalTime().ToString("yyyyMMddTHHmmssZ")
$out = Join-Path $root ".cache\perf\$stamp"
New-Item -ItemType Directory -Force -Path $out | Out-Null

go build -trimpath -o (Join-Path $root ".cache\perf\patrik-api.exe") ./backend/cmd/api
if ($LASTEXITCODE -ne 0) { throw "API build failed" }

docker exec patrik-test-pg psql -U patrik -d postgres -q -c "DROP DATABASE IF EXISTS patrik_perf WITH (FORCE)" | Out-Null
docker exec patrik-test-pg psql -U patrik -d postgres -q -c "CREATE DATABASE patrik_perf" | Out-Null
docker exec -e REDISCLI_AUTH=$env:PATRIK_TEST_REDIS_PASSWORD patrik-test-redis redis-cli -n 3 FLUSHDB | Out-Null

function New-Key { [Convert]::ToBase64String((1..32 | ForEach-Object { Get-Random -Maximum 256 }) -as [byte[]]) }
$apiEnv = @{
    PATRIK_ENV                        = "development"
    PATRIK_HTTP_ADDR                  = "127.0.0.1:18580"
    PATRIK_METRICS_ADDR               = "127.0.0.1:19581"
    PATRIK_DATABASE_URL               = "postgres://patrik:$($env:PATRIK_TEST_PG_PASSWORD)@127.0.0.1:55432/patrik_perf?sslmode=disable"
    PATRIK_REDIS_URL                  = "redis://:$($env:PATRIK_TEST_REDIS_PASSWORD)@127.0.0.1:56379/3"
    PATRIK_JWT_KEYS                   = "perf:$(New-Key)"
    PATRIK_DATA_KEYS                  = "perf:$(New-Key)"
    PATRIK_AUTO_MIGRATE               = "true"
    PATRIK_TRUSTED_PROXIES            = "127.0.0.1/32"
    PATRIK_LAB_ALLOW_PRIVATE_NODE_IPS = "true"
    PATRIK_REQUIRE_EMAIL_VERIFICATION = "false"
}
foreach ($k in $apiEnv.Keys) { Set-Item -Path "env:$k" -Value $apiEnv[$k] }
$api = Start-Process -FilePath (Join-Path $root ".cache\perf\patrik-api.exe") -PassThru -WindowStyle Hidden `
    -RedirectStandardOutput (Join-Path $out "api-stdout.log") -RedirectStandardError (Join-Path $out "api-stderr.log")
try {
    $deadline = (Get-Date).AddSeconds(60)
    do {
        Start-Sleep -Milliseconds 500
        try { $ready = (Invoke-WebRequest -UseBasicParsing http://127.0.0.1:18580/readyz).StatusCode -eq 200 } catch { $ready = $false }
    } until ($ready -or (Get-Date) -gt $deadline)
    if (-not $ready) { throw "API did not become ready" }

    $password = "perf " + [guid]::NewGuid().ToString("N")
    $ops = "perf-ops-$stamp@example.com".ToLower()
    $body = @{ email = $ops; password = $password; client = "web" } | ConvertTo-Json
    Invoke-RestMethod -Method Post -Uri http://127.0.0.1:18580/v1/auth/register -ContentType "application/json" -Body $body -Headers @{ "X-Forwarded-For" = "100.127.0.1" } | Out-Null
    docker exec patrik-test-pg psql -U patrik -d patrik_perf -q -c "INSERT INTO user_roles (user_id, role_id) SELECT id, 'infra_operator' FROM users WHERE email = '$ops'" | Out-Null

    $cpu = Get-CimInstance Win32_Processor | Select-Object -First 1
    $os = Get-CimInstance Win32_OperatingSystem
    @(
        "machine: $($cpu.Name), $($cpu.NumberOfCores) cores / $($cpu.NumberOfLogicalProcessors) threads, $([math]::Round($os.TotalVisibleMemorySize/1MB,1)) GB RAM",
        "os: $($os.Caption) $($os.Version)",
        "api: native Windows build of backend/cmd/api, PostgreSQL 17 + Redis 7 in Docker Desktop (WSL2), k6 on the same machine",
        "started: $stamp"
    ) | Out-File -FilePath (Join-Path $out "environment.txt") -Encoding utf8

    & (Join-Path $root ".toolchains\bin\k6.exe") run --quiet --summary-export (Join-Path $out "summary.json") `
        -e API=http://127.0.0.1:18580 -e OPS_EMAIL=$ops -e PASSWORD=$password tests/perf/api-load.js 2>&1 |
        ForEach-Object { "$_" } | Out-File -FilePath (Join-Path $out "k6.txt") -Encoding utf8
    "k6 exit: $LASTEXITCODE"
} finally {
    Stop-Process -Id $api.Id -Force -ErrorAction SilentlyContinue
    foreach ($k in $apiEnv.Keys) { Remove-Item -Path "env:$k" -ErrorAction SilentlyContinue }
}
"results: $out"
