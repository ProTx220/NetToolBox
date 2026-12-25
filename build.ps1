# Builds NetToolBox on Windows.
#
#   ./build.ps1                 web UI + Windows exe (dist/nettoolbox-<ver>-win64.exe)
#   ./build.ps1 -Linux          + for Linux (amd64, arm64), cross-compiled: static binaries for servers,
#                               and the desktop app with its own window as .deb, .rpm and .tar.gz
#   ./build.ps1 -Docker         + Docker image nettoolbox:<ver> (needs Docker running)
#   ./build.ps1 -SkipUi         reuse the last web UI build
param(
    [switch]$Linux,
    [switch]$Docker,
    [switch]$SkipUi
)
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$version = (Get-Content "$root/VERSION" -Raw).Trim()
$dist = "$root/dist"
New-Item -ItemType Directory -Force $dist | Out-Null

function Invoke-Step([string]$what, [scriptblock]$cmd) {
    Write-Host "==> $what"
    & $cmd
    if ($LASTEXITCODE -ne 0) { throw "$what failed (exit $LASTEXITCODE)" }
}

if (-not $SkipUi) {
    Push-Location "$root/ui"
    try {
        if (-not (Test-Path node_modules)) { Invoke-Step 'npm ci' { npm ci } }
        Invoke-Step 'web UI' { npm run build }
    } finally { Pop-Location }
}
# vite empties the embed folder; the placeholder keeps `go build` working on a fresh checkout
New-Item -ItemType File -Force "$root/internal/webui/dist/.gitkeep" | Out-Null

Push-Location $root
try {
    $ld = "-s -w -X main.version=$version"

    # Icon, version info and DPI-aware manifest for the exe
    $parts = ($version -split '[.-]')[0..2] + '0'
    $winver = ($parts[0..3] -join '.')
    Invoke-Step 'Windows resources' {
        go run github.com/tc-hib/go-winres@v0.3.3 make --in cmd/nettoolbox/winres/winres.json `
            --out cmd/nettoolbox/rsrc --arch amd64,arm64 --file-version $winver --product-version $winver
    }

    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    Invoke-Step 'Windows exe' {
        go build -trimpath -ldflags "$ld -H windowsgui" -o "$dist/nettoolbox-$version-win64.exe" ./cmd/nettoolbox
    }

    if ($Linux) {
        foreach ($arch in 'amd64', 'arm64') {
            $env:GOOS = 'linux'; $env:GOARCH = $arch
            Invoke-Step "Linux $arch" {
                go build -trimpath -ldflags $ld -o "$dist/nettoolbox-$version-linux-$arch" ./cmd/nettoolbox
            }
            $app = "$dist/.desktop-$arch"
            Invoke-Step "Linux $arch, desktop" {
                go build -tags desktop -trimpath -ldflags $ld -o $app ./cmd/nettoolbox
            }
            Remove-Item Env:GOOS, Env:GOARCH # the packer runs here
            Invoke-Step "Linux $arch, packages" {
                go run ./packaging/linux -version $version -arch $arch -bin $app -out $dist
            }
            Remove-Item -Force $app
        }
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}

if ($Docker) {
    Invoke-Step 'Docker image' { docker build --build-arg VERSION=$version -t "nettoolbox:$version" -t nettoolbox:latest $root }
}

# next to the exe and the plain binaries, which have no folder for them (`nettoolbox licenses` prints them, too)
[IO.File]::WriteAllText("$dist/nettoolbox-$version-licenses.txt",
    [IO.File]::ReadAllText("$root/LICENSE") + "`n" + [IO.File]::ReadAllText("$root/THIRD_PARTY_LICENSES.txt"))

Get-ChildItem $dist -File | Where-Object Name -match "^nettoolbox[-_]$([regex]::Escape($version))" |
    ForEach-Object { '{0,-46} {1,8:N1} MB' -f $_.Name, ($_.Length / 1MB) }
