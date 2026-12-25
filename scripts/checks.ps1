# Lumen verification: formatting, vet, static analysis, tests, build.
# Optional Go tools are discovered on PATH and in $GOPATH/bin; missing tools are
# reported as skipped rather than failing the run.
param(
    [switch]$SkipLive,
    # Opt-in: the race detector needs CGO_ENABLED=1 and a C toolchain, which the
    # default windowsgui build deliberately does not use.
    [switch]$Race
)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$env:GOOS = "windows"
$env:CGO_ENABLED = "0"

function Resolve-Tool([string]$name) {
    # Prefer GOPATH/bin: the Go tool's own directory can also be on PATH, and a
    # stale copy there may have been built with an older Go than this module.
    $gopath = (go env GOPATH) 2>$null
    if ($gopath) {
        $candidate = Join-Path $gopath "bin\$name.exe"
        if (Test-Path $candidate) { return $candidate }
    }
    $cmd = Get-Command $name -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    return $null
}

$failed = @()

# Untracked Go sources are a risk, not an error: a `git clean -fd` would delete
# them and they are not recoverable from the history. The check reports them so
# the pile does not grow unnoticed.
$untracked = @(git ls-files --others --exclude-standard -- "*.go")
if ($untracked.Count -gt 0) {
    Write-Host "==> untracked Go files ($($untracked.Count)) - commit them, `git clean -fd` would delete them:"
    $untracked | Select-Object -First 20 | ForEach-Object { Write-Host "    $_" }
    if ($untracked.Count -gt 20) {
        Write-Host "    ... and $($untracked.Count - 20) more"
    }
}

Write-Host "==> gofmt"
# The local artefact directories are git-ignored scratch space (demo workspaces,
# screenshots); they must not fail the repository check.
$unformatted = gofmt -l . | Where-Object { $_ -notmatch '^\.scratch[\\/]' -and $_ -notmatch '^\.shots[\\/]' }
if ($unformatted) {
    Write-Host "unformatted files:`n$unformatted" -ForegroundColor Red
    $failed += "gofmt"
} else {
    Write-Host "ok"
}

Write-Host "==> go vet"
go vet ./...
if ($LASTEXITCODE -ne 0) { $failed += "go vet" }

Write-Host "==> go test"
go test ./... -count=1
if ($LASTEXITCODE -ne 0) { $failed += "go test" }

if ($Race) {
    Write-Host "==> go test -race"
    $env:CGO_ENABLED = "1"
    try {
        go test ./... -race -count=1
        if ($LASTEXITCODE -ne 0) { $failed += "go test -race" }
    } finally {
        $env:CGO_ENABLED = "0"
    }
}

if (-not $SkipLive) {
    Write-Host "==> live tests (ConPTY / Delve, best effort)"
    $env:LUMEN_LIVE = "1"
    go test ./internal/conpty -count=1
    if ($LASTEXITCODE -ne 0) { $failed += "conpty live" }
    $env:LUMEN_DEBUG_LIVE = "1"
    go test ./internal/app -run TestDebugControllerLiveSession -count=1
    if ($LASTEXITCODE -ne 0) { $failed += "delve live" }
    Remove-Item Env:\LUMEN_LIVE, Env:\LUMEN_DEBUG_LIVE -ErrorAction SilentlyContinue
}

$staticcheck = Resolve-Tool "staticcheck"
if ($staticcheck) {
    Write-Host "==> gvcode fork tests"
Push-Location (Join-Path $root "third_party\gvcode")
try {
    go test ./... -count=1
    if ($LASTEXITCODE -ne 0) { $failed += "gvcode tests" }
} finally {
    Pop-Location
}

Write-Host "==> staticcheck"
    & $staticcheck ./...
    if ($LASTEXITCODE -ne 0) { $failed += "staticcheck" }
} else {
    Write-Host "==> staticcheck (skipped: not installed)"
}

# A desktop editor deliberately: runs workspace tools (G204), reads workspace
# files (G304), uses Win32 unsafe calls (G103), and narrows HRESULTs/colors to
# 8/32 bits (G115). Those rules are excluded with that rationale.
$gosec = Resolve-Tool "gosec"
if ($gosec) {
    Write-Host "==> gosec (excluded by design: G103,G104,G115,G204,G301,G303,G304,G306,G703)"
    & $gosec -quiet -exclude "G103,G104,G115,G204,G301,G303,G304,G306,G703" ./...
    if ($LASTEXITCODE -ne 0) { $failed += "gosec" }
} else {
    Write-Host "==> gosec (skipped: not installed)"
}

$govulncheck = Resolve-Tool "govulncheck"
if ($govulncheck) {
    Write-Host "==> govulncheck"
    & $govulncheck ./...
    if ($LASTEXITCODE -ne 0) { $failed += "govulncheck" }
} else {
    Write-Host "==> govulncheck (skipped: not installed)"
}

Write-Host "==> build (windowsgui)"
& (Join-Path $PSScriptRoot "build.ps1")

Write-Host ""
if ($failed.Count -gt 0) {
    Write-Host ("FAILED: " + ($failed -join ", ")) -ForegroundColor Red
    exit 1
}
Write-Host "ALL CHECKS PASSED" -ForegroundColor Green
