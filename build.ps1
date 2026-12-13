param(
    [string]$DefaultHub = "",
    [string]$DefaultToken = "",
    [Alias("Standalone", "Combined")]
    [switch]$AllInOne,
    [switch]$SkipHook,
    [switch]$SkipWeb
)

$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$DistDir = Join-Path $RootDir "dist"
$WebDir = Join-Path $RootDir "web"

# Load .env file if present
$EnvFile = Join-Path $RootDir ".env"
if (Test-Path $EnvFile) {
    Write-Host "==> Loading configuration from .env..." -ForegroundColor Gray
    Get-Content $EnvFile | ForEach-Object {
        $line = $_.Trim()
        if ($line -and -not $line.StartsWith("#") -and $line.Contains("=")) {
            $parts = $line.Split("=", 2)
            $k = $parts[0].Trim()
            $v = $parts[1].Trim().Trim('"').Trim("'")
            if (-not [string]::IsNullOrEmpty($k)) {
                [System.Environment]::SetEnvironmentVariable($k, $v, "Process")
            }
        }
    }
}

Write-Host "==> 1. Generating 3-tier plugin registries..." -ForegroundColor Cyan
go run ./cmd/plugingen
if ($LASTEXITCODE -ne 0) { throw "plugingen failed" }

if (-not $SkipWeb) {
    Write-Host "==> 2. Building Web Display (web/dist)..." -ForegroundColor Cyan
    Push-Location $WebDir
    try {
        if (-not (Test-Path "node_modules")) {
            bun install
            if ($LASTEXITCODE -ne 0) { throw "bun install failed" }
        }
        bun run lint:ts
        if ($LASTEXITCODE -ne 0) { throw "TypeScript check failed" }
        bun run lint:design
        if ($LASTEXITCODE -ne 0) { throw "design lint failed" }
        bun run build
        if ($LASTEXITCODE -ne 0) { throw "web build failed" }
    } finally {
        Pop-Location
    }
}

New-Item -ItemType Directory -Force -Path $DistDir | Out-Null

$LdFlags = "-s -w"
$PcLdFlags = $LdFlags
$ServerLdFlags = $LdFlags

if ([string]::IsNullOrEmpty($DefaultHub)) {
    if ($env:DEFAULT_HUB) {
        $DefaultHub = $env:DEFAULT_HUB
    } elseif ($env:SIDECENTER_DEFAULT_HUB) {
        $DefaultHub = $env:SIDECENTER_DEFAULT_HUB
    } else {
        $DefaultHub = "ws://127.0.0.1:8090/ws/pc"
    }
}
if ([string]::IsNullOrEmpty($DefaultToken)) {
    if ($env:DEFAULT_TOKEN) {
        $DefaultToken = $env:DEFAULT_TOKEN
    } elseif ($env:SIDECENTER_DEFAULT_TOKEN) {
        $DefaultToken = $env:SIDECENTER_DEFAULT_TOKEN
    }
}

$PcLdFlags = "$PcLdFlags -X main.DefaultHubURL=$DefaultHub"
Write-Host "==> Embedding PC DefaultHubURL: $DefaultHub" -ForegroundColor Yellow
if ($DefaultToken -ne "") {
    $PcLdFlags = "$PcLdFlags -X main.DefaultToken=$DefaultToken"
    $ServerLdFlags = "$ServerLdFlags -X main.DefaultToken=$DefaultToken"
    Write-Host "==> Embedding PC & Server DefaultToken: (configured)" -ForegroundColor Yellow
}

Write-Host "==> 3. Building Windows binaries..." -ForegroundColor Cyan
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go generate ./plugins/...
if ($LASTEXITCODE -ne 0) { throw "plugin go generate failed" }

if ($AllInOne) {
    $WebDistIndex = Join-Path (Join-Path $WebDir "dist") "index.html"
    if (-not (Test-Path $WebDistIndex)) {
        throw "web/dist/index.html not found; remove -SkipWeb or build web/ first for -AllInOne"
    }
    Write-Host "==> Building all-in-one Windows binary (sidecenter.exe: Hub Server + embedded Web UI + PC Agent)..." -ForegroundColor Cyan
    go build -tags allinone -trimpath -ldflags="$PcLdFlags -H=windowsgui" -o (Join-Path $DistDir "sidecenter.exe") ./cmd/pc
    if ($LASTEXITCODE -ne 0) { throw "build sidecenter.exe (allinone) failed" }
} else {
    go build -trimpath -ldflags="$PcLdFlags -H=windowsgui" -o (Join-Path $DistDir "sidecenter-pc.exe") ./cmd/pc
    if ($LASTEXITCODE -ne 0) { throw "build sidecenter-pc.exe failed" }
    go build -trimpath -ldflags="$ServerLdFlags" -o (Join-Path $DistDir "sidecenter-server.exe") ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "build sidecenter-server.exe failed" }

    Write-Host "==> 4. Cross-compiling Linux Hub Server (sidecenter-server-linux-amd64)..." -ForegroundColor Cyan
    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    go build -trimpath -ldflags="$ServerLdFlags" -o (Join-Path $DistDir "sidecenter-server-linux-amd64") ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "build sidecenter-server-linux-amd64 failed" }
}

# Restore host env
Remove-Item Env:\GOOS -ErrorAction SilentlyContinue
Remove-Item Env:\GOARCH -ErrorAction SilentlyContinue
Remove-Item Env:\CGO_ENABLED -ErrorAction SilentlyContinue

Write-Host "==> Build complete! Artifacts in ./dist:" -ForegroundColor Green
Get-ChildItem $DistDir | Select-Object Name, Length

if (-not $AllInOne -and -not $SkipHook -and $env:SKIP_POST_BUILD_HOOK -ne "1") {
    $HookScript = if ($env:POST_BUILD_HOOK) { $env:POST_BUILD_HOOK } else { Join-Path $RootDir "post-build.ps1" }
    if (Test-Path $HookScript) {
        Write-Host "==> Running post-build hook: $HookScript" -ForegroundColor Cyan
        $env:SIDECENTER_ROOT_DIR = $RootDir
        $env:SIDECENTER_DIST_DIR = $DistDir
        $global:LASTEXITCODE = 0
        & $HookScript
        if ($LASTEXITCODE -ne 0) {
            throw "Post-build hook failed with exit code $LASTEXITCODE"
        }
    }
}
