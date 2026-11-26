$ErrorActionPreference = "Stop"

$RootDir = if ($env:SIDECENTER_ROOT_DIR) { $env:SIDECENTER_ROOT_DIR } else { Split-Path -Parent $MyInvocation.MyCommand.Path }
$DistDir = if ($env:SIDECENTER_DIST_DIR) { $env:SIDECENTER_DIST_DIR } else { Join-Path $RootDir "dist" }
$WebDistDir = Join-Path $RootDir "web\dist"

# Load .env when post-build.ps1 is invoked directly
$EnvFile = Join-Path $RootDir ".env"
if (Test-Path $EnvFile) {
    Get-Content $EnvFile | ForEach-Object {
        $line = $_.Trim()
        if ($line -and -not $line.StartsWith("#") -and $line.Contains("=")) {
            $parts = $line.Split("=", 2)
            $k = $parts[0].Trim()
            $v = $parts[1].Trim().Trim('"').Trim("'")
            if (-not [string]::IsNullOrEmpty($k) -and -not [System.Environment]::GetEnvironmentVariable($k, "Process")) {
                [System.Environment]::SetEnvironmentVariable($k, $v, "Process")
            }
        }
    }
}

$LocalServer = Join-Path $DistDir "sidecenter-server-linux-amd64"
if (-not (Test-Path $LocalServer)) {
    throw "sidecenter-server-linux-amd64 not found at $LocalServer. Run .\build.ps1 first."
}
if (-not (Test-Path (Join-Path $WebDistDir "index.html"))) {
    throw "web/dist/index.html not found at $WebDistDir. Run .\build.ps1 first."
}

$RemoteHost = $env:SIDECENTER_REMOTE_HOST
if (-not $RemoteHost) {
    throw "SIDECENTER_REMOTE_HOST is not set. Copy .env.example to .env and configure your deploy host."
}
$RemoteDir = if ($env:SIDECENTER_REMOTE_DIR) { $env:SIDECENTER_REMOTE_DIR.TrimEnd('/') } else { "/root/sidecenter" }
$StagingDir = "$RemoteDir/.staging"

Write-Host "==> Uploading sidecenter-server-linux-amd64 and web/dist to ${RemoteHost}:${RemoteDir}..." -ForegroundColor Yellow

ssh $RemoteHost "rm -rf '$StagingDir' && mkdir -p '$StagingDir/web/dist' '$RemoteDir/web'"
if ($LASTEXITCODE -ne 0) {
    throw "ssh prepare staging failed with exit code $LASTEXITCODE"
}

scp $LocalServer "${RemoteHost}:${StagingDir}/sidecenter-server-linux-amd64"
if ($LASTEXITCODE -ne 0) {
    throw "scp sidecenter-server-linux-amd64 failed with exit code $LASTEXITCODE"
}

# Pack web/dist into a temporary tarball so upload is a single fast scp call
$TempTar = Join-Path $env:TEMP ("sidecenter-web-dist-" + [guid]::NewGuid().ToString("N") + ".tar.gz")
try {
    tar.exe -czf $TempTar -C $WebDistDir .
    if ($LASTEXITCODE -ne 0) {
        throw "tar web/dist failed with exit code $LASTEXITCODE"
    }
    scp $TempTar "${RemoteHost}:${StagingDir}/web-dist.tar.gz"
    if ($LASTEXITCODE -ne 0) {
        throw "scp web-dist.tar.gz failed with exit code $LASTEXITCODE"
    }
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue $TempTar
}

$AtomicInstallCmd = @"
set -e
tar -xzf '$StagingDir/web-dist.tar.gz' -C '$StagingDir/web/dist'
chmod +x '$StagingDir/sidecenter-server-linux-amd64'
mv -f '$StagingDir/sidecenter-server-linux-amd64' '$RemoteDir/sidecenter-server-linux-amd64'
rm -rf '$RemoteDir/web/dist.old'
if [ -d '$RemoteDir/web/dist' ]; then mv '$RemoteDir/web/dist' '$RemoteDir/web/dist.old'; fi
mv '$StagingDir/web/dist' '$RemoteDir/web/dist'
rm -rf '$RemoteDir/web/dist.old' '$StagingDir'
"@ -replace "`r`n", "`n"

ssh $RemoteHost $AtomicInstallCmd
if ($LASTEXITCODE -ne 0) {
    throw "ssh atomic install failed with exit code $LASTEXITCODE"
}

Write-Host "==> Updated ${RemoteHost}:${RemoteDir} (sidecenter-server-linux-amd64 + web/dist) successfully." -ForegroundColor Green

# Restart service: Option A (MCSManager API) or Option B (systemd)
$McsmUrl = if ($env:MCSM_URL) { $env:MCSM_URL.TrimEnd('/') } else { "" }
$McsmDaemonId = $env:MCSM_DAEMON_ID
$McsmInstanceId = $env:MCSM_INSTANCE_ID
$McsmApiKey = $env:MCSM_API_KEY
$SystemdService = $env:SIDECENTER_SYSTEMD_SERVICE

if ($McsmUrl -and $McsmApiKey -and $McsmDaemonId -and $McsmInstanceId) {
    Write-Host "==> Restarting MCSManager instance $McsmInstanceId (daemon $McsmDaemonId)..." -ForegroundColor Yellow
    $RestartUri = "${McsmUrl}/api/protected_instance/restart?uuid=$([uri]::EscapeDataString($McsmInstanceId))&daemonId=$([uri]::EscapeDataString($McsmDaemonId))&apikey=$([uri]::EscapeDataString($McsmApiKey))"
    $Headers = @{
        "X-Requested-With" = "XMLHttpRequest"
        "Content-Type"     = "application/json; charset=utf-8"
    }
    $Resp = Invoke-RestMethod -Uri $RestartUri -Method Get -Headers $Headers -TimeoutSec 30
    if ($Resp.status -ne 200) {
        $ErrMsg = if ($Resp.data) { $Resp.data } else { ($Resp | ConvertTo-Json -Compress) }
        throw "MCSManager restart failed (status=$($Resp.status)): $ErrMsg"
    }
    Write-Host "==> MCSManager instance $McsmInstanceId restart triggered successfully." -ForegroundColor Green
} elseif ($SystemdService) {
    Write-Host "==> Restarting systemd service $SystemdService on $RemoteHost..." -ForegroundColor Yellow
    ssh $RemoteHost "systemctl restart '$SystemdService'"
    if ($LASTEXITCODE -ne 0) {
        throw "systemctl restart $SystemdService failed with exit code $LASTEXITCODE"
    }
    Write-Host "==> systemd service $SystemdService restarted successfully." -ForegroundColor Green
} else {
    Write-Host "==> Tip: Set MCSM_INSTANCE_ID (+ MCSM_DAEMON_ID, MCSM_API_KEY) or SIDECENTER_SYSTEMD_SERVICE in .env to auto-restart after upload." -ForegroundColor DarkYellow
}
