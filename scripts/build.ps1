param(
    [string]$Out = ""
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# The editor is a Windows GUI application: build it with the GUI subsystem so
# double-clicking lumen.exe does not open an extra console window.
$env:GOOS = "windows"
$env:CGO_ENABLED = "0"
if ([string]::IsNullOrWhiteSpace($Out)) {
    $Out = Join-Path $root "lumen.exe"
}

# The Gopher icon lives in rsrc_windows_*.syso and is linked into the exe.
# If the icon was edited after the resources were generated, regenerate them
# with go-winres when it is available; otherwise insist on the committed files
# so a build can never silently ship the default Go/blank icon.
$sysoAmd64 = Join-Path $root "rsrc_windows_amd64.syso"
$sysoArm64 = Join-Path $root "rsrc_windows_arm64.syso"
$icon = Join-Path $root "internal\app\assets\icon.ico"
$winres = $null
$cmd = Get-Command go-winres -ErrorAction SilentlyContinue
if ($cmd) {
    $winres = $cmd.Source
} else {
    $gobin = (& go env GOBIN 2>$null)
    if ([string]::IsNullOrWhiteSpace($gobin)) {
        $gopath = (& go env GOPATH 2>$null)
        if (-not [string]::IsNullOrWhiteSpace($gopath)) {
            $gobin = Join-Path (($gopath -split ';')[0]) "bin"
        }
    }
    if (-not [string]::IsNullOrWhiteSpace($gobin)) {
        $candidate = Join-Path $gobin "go-winres.exe"
        if (Test-Path $candidate) { $winres = $candidate }
    }
}
$needResources = (-not (Test-Path $sysoAmd64)) -or (-not (Test-Path $sysoArm64))
if (-not $needResources -and (Test-Path $icon)) {
    $iconTime = (Get-Item $icon).LastWriteTimeUtc
    $needResources = ($iconTime -gt (Get-Item $sysoAmd64).LastWriteTimeUtc) -or
        ($iconTime -gt (Get-Item $sysoArm64).LastWriteTimeUtc)
}
if ($needResources) {
    if (-not $winres) {
        throw "Icon resources are missing/stale and go-winres is not installed. Run: go install github.com/tc-hib/go-winres@latest"
    }
    Write-Host "==> regenerating icon resources with go-winres"
    & $winres simply --arch amd64,arm64 --manifest none --icon internal/app/assets/icon.ico `
        --product-name Lumen --product-version 1.1.0 --file-version 1.1.0 `
        --file-description "Lumen - Go IDE" --copyright "Copyright 2026 Lumen"
    if ($LASTEXITCODE -ne 0) {
        throw "go-winres failed with exit code $LASTEXITCODE"
    }
}
if (-not (Test-Path $sysoAmd64)) {
    throw "Missing $sysoAmd64; the executable would not contain the Gopher icon."
}

# Delete the previous output first: Explorer keys its icon cache by path, and a
# fresh file is more likely to show the current icon immediately.
if (Test-Path $Out) {
    Remove-Item $Out -Force
}
Write-Host "==> go build (windowsgui) -> $Out"
go build -trimpath -ldflags "-H windowsgui" -o $Out .
if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
}

# Ask Explorer to rebuild its icon cache (Windows 10/11). Pinned shortcuts may
# still keep their own cached copy; unpin and re-pin those.
$ie4uinit = Join-Path $env:WINDIR "System32\ie4uinit.exe"
if (Test-Path $ie4uinit) {
    try { & $ie4uinit -show | Out-Null } catch { }
}
Write-Host "==> ok: $Out"
Write-Host "    icon: internal/app/assets/icon.ico embedded via rsrc_windows_*.syso"
Write-Host "    if Explorer still shows the old icon, restart Explorer or unpin/re-pin the taskbar shortcut."
