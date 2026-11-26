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
Write-Host "==> go build (windowsgui) -> $Out"
go build -trimpath -ldflags "-H windowsgui" -o $Out .
if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
}
Write-Host "==> ok: $Out"
