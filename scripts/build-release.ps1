$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$OutDir = Join-Path $Root "backend\bin"
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

Write-Host "==> 1. Building unified React frontend into embedded webui..."
Push-Location (Join-Path $Root "web")
npm run build:embed
Pop-Location

Write-Host "==> 2. Building Go binaries (Windows amd64 + Linux amd64/arm64 + macOS arm64)..."
Push-Location (Join-Path $Root "backend")

$targets = @(
    @{ OS="windows"; ARCH="amd64"; Bin="baton-hub";    Ext=".exe" },
    @{ OS="windows"; ARCH="amd64"; Bin="baton-runner"; Ext=".exe" },
    @{ OS="windows"; ARCH="amd64"; Bin="baton-relay";  Ext=".exe" },
    @{ OS="darwin";  ARCH="arm64"; Bin="baton-hub";    Ext="" },
    @{ OS="darwin";  ARCH="arm64"; Bin="baton-runner"; Ext="" },
    @{ OS="linux";   ARCH="amd64"; Bin="baton-hub";    Ext="" },
    @{ OS="linux";   ARCH="amd64"; Bin="baton-runner"; Ext="" },
    @{ OS="linux";   ARCH="amd64"; Bin="baton-relay";  Ext="" },
    @{ OS="linux";   ARCH="arm64"; Bin="baton-hub";    Ext="" },
    @{ OS="linux";   ARCH="arm64"; Bin="baton-runner"; Ext="" }
)

foreach ($t in $targets) {
    $env:CGO_ENABLED = "0"
    $env:GOOS = $t.OS
    $env:GOARCH = $t.ARCH
    $name = if ($t.OS -eq "windows" -and $t.ARCH -eq "amd64") {
        "$($t.Bin)$($t.Ext)"
    } else {
        "$($t.Bin)-$($t.OS)-$($t.ARCH)$($t.Ext)"
    }
    $out = Join-Path $OutDir $name
    Write-Host "    Building $name ..."
    go build -trimpath -ldflags="-s -w" -o $out "./cmd/$($t.Bin)"
}

Pop-Location
Write-Host "==> Done! Binaries written to $OutDir"
