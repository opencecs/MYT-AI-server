# Downloads the official Microsoft WebView2 Runtime x64 Evergreen Standalone Installer.
# Output: MYT/build/windows/nsis/MicrosoftEdgeWebView2RuntimeInstallerX64.exe
#
# Usage:
#   powershell -NoProfile -ExecutionPolicy Bypass -File MYT/scripts/download-webview2.ps1
#   powershell -NoProfile -ExecutionPolicy Bypass -File MYT/scripts/download-webview2.ps1 -Force
param(
    [switch]$Force
)

$ErrorActionPreference = 'Stop'

$ScriptDir  = Split-Path -Parent $MyInvocation.MyCommand.Path
$ProjectDir = Split-Path -Parent $ScriptDir
$OutDir     = Join-Path $ProjectDir 'build\windows\nsis'
$OutFile    = Join-Path $OutDir 'MicrosoftEdgeWebView2RuntimeInstallerX64.exe'
$TmpFile    = "$OutFile.downloading"

# Official Microsoft Evergreen Standalone x64 permanent link (LinkId=2124701; 2124703 is the 1.8MB online bootstrapper)
$DownloadUrl  = 'https://go.microsoft.com/fwlink/?linkid=2124701'
$MinSizeBytes = 100MB

function Test-ValidInstaller {
    param([string]$Path)
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        return $false
    }
    $item = Get-Item -LiteralPath $Path
    if ($item.Length -lt $MinSizeBytes) {
        return $false
    }
    $fs = [System.IO.File]::OpenRead($Path)
    try {
        $buf = New-Object byte[] 2
        $read = $fs.Read($buf, 0, 2)
        if ($read -lt 2) { return $false }
        # Check PE magic bytes "MZ" (0x4D 0x5A)
        return ($buf[0] -eq 0x4D -and $buf[1] -eq 0x5A)
    } finally {
        $fs.Dispose()
    }
}

if (-not (Test-Path -LiteralPath $OutDir)) {
    New-Item -ItemType Directory -Path $OutDir -Force | Out-Null
}

if (-not $Force -and (Test-ValidInstaller -Path $OutFile)) {
    $mb = [math]::Floor((Get-Item -LiteralPath $OutFile).Length / 1MB)
    Write-Host "[webview2] Reusing cached offline installer: $OutFile ($mb MB)"
    exit 0
}

# Optional CI cache path to avoid downloading ~280MB on every build
$CachePath = $env:WEBVIEW2_OFFLINE_INSTALLER_PATH
if (-not $Force -and $CachePath -and (Test-ValidInstaller -Path $CachePath)) {
    Copy-Item -LiteralPath $CachePath -Destination $OutFile -Force
    $mb = [math]::Floor((Get-Item -LiteralPath $OutFile).Length / 1MB)
    Write-Host "[webview2] Copied cached offline installer: $CachePath -> $OutFile ($mb MB)"
    exit 0
}

Write-Host '[webview2] Downloading Microsoft WebView2 Runtime x64 offline installer...'
Write-Host "[webview2] URL: $DownloadUrl"
if (Test-Path -LiteralPath $TmpFile) {
    Remove-Item -LiteralPath $TmpFile -Force
}

$curlCmd = Get-Command 'curl.exe' -ErrorAction SilentlyContinue
if ($curlCmd) {
    & $curlCmd.Source -fL --retry 3 --retry-delay 2 --silent --show-error -o $TmpFile $DownloadUrl
    if ($LASTEXITCODE -ne 0) {
        if (Test-Path -LiteralPath $TmpFile) { Remove-Item -LiteralPath $TmpFile -Force }
        throw "[webview2] curl download failed with exit code: $LASTEXITCODE"
    }
} else {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    Invoke-WebRequest -Uri $DownloadUrl -OutFile $TmpFile -UseBasicParsing
}

if (-not (Test-ValidInstaller -Path $TmpFile)) {
    $sz = if (Test-Path -LiteralPath $TmpFile) { (Get-Item -LiteralPath $TmpFile).Length } else { 0 }
    if (Test-Path -LiteralPath $TmpFile) { Remove-Item -LiteralPath $TmpFile -Force }
    throw "[webview2] Downloaded file validation failed (size=$sz bytes, expected >100MB PE executable)"
}

Move-Item -LiteralPath $TmpFile -Destination $OutFile -Force
$mb = [math]::Floor((Get-Item -LiteralPath $OutFile).Length / 1MB)
Write-Host "[webview2] Download complete: $OutFile ($mb MB)"
