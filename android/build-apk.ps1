param(
    [ValidateSet("gecko", "webview")]
    [string]$Engine = "gecko",
    [switch]$Install
)

$ErrorActionPreference = "Stop"
$AndroidDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$Task = if ($Engine -eq "webview") { "assembleWebviewDebug" } else { "assembleGeckoDebug" }
$ApkPath = Join-Path $AndroidDir "app\build\outputs\apk\$Engine\debug\app-$Engine-debug.apk"

Push-Location $AndroidDir
try {
    Write-Host "==> Building SideCenter Android APK ($Engine)..." -ForegroundColor Cyan
    .\gradlew.bat $Task --no-daemon
    if ($LASTEXITCODE -ne 0) { throw "Gradle build failed ($Task)" }
} finally {
    Pop-Location
}

$Item = Get-Item $ApkPath
Write-Host ("==> Built: {0} ({1:N2} MB)" -f $Item.FullName, ($Item.Length / 1MB)) -ForegroundColor Green

if ($Install) {
    Write-Host "==> Installing via adb..." -ForegroundColor Yellow
    adb install -r $ApkPath
    if ($LASTEXITCODE -ne 0) { throw "adb install failed" }
}
