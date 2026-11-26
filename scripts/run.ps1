param(
    [string]$Root = ""
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$exe = Join-Path $root "lumen.exe"
& (Join-Path $PSScriptRoot "build.ps1")
$args = @()
if (-not [string]::IsNullOrWhiteSpace($Root)) {
    $args += @("-root", $Root)
}
Start-Process -FilePath $exe -ArgumentList ($args -join " ")
