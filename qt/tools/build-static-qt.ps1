# Builds a static Qt (qtbase + qtsvg) with the static MSVC runtime, for a single teltobox.exe
# (./build.ps1 -Static). Only needed once per Qt version; takes about an hour.
#   ./tools/build-static-qt.ps1                  sources in D:/Qt/static-src, result in D:/Qt/6.10.3-static
# Sources: https://download.qt.io/official_releases/qt/6.10/6.10.3/submodules/
#          qtbase-everywhere-src-6.10.3.tar.xz, qtsvg-everywhere-src-6.10.3.tar.xz (check md5sums.txt)
param(
    [string]$Version = "6.10.3",
    [string]$SrcDir = "D:/Qt/static-src",
    [string]$Prefix = "D:/Qt/6.10.3-static",
    [string]$VsDir = "D:/Microsoft Visual Studio/18/Community"
)
$ErrorActionPreference = "Stop"
$vcvars = Join-Path $VsDir "VC/Auxiliary/Build/vcvars64.bat"
$ninjaDir = "D:/Qt/Tools/Ninja"
$base = "$SrcDir/qtbase-everywhere-src-$Version"
$svg = "$SrcDir/qtsvg-everywhere-src-$Version"
foreach ($d in $base, $svg) { if (-not (Test-Path $d)) { throw "missing $d (download and unpack the sources first)" } }

# What TeltoBox doesn't use stays out: SQL, ICU (Windows has its own), D-Bus, tests, examples.
# TLS: Windows' own Schannel (no OpenSSL to ship or to pick up by accident).
$configure = @(
    "-prefix", $Prefix, "-static", "-static-runtime", "-release", "-opensource", "-confirm-license",
    "-nomake", "examples", "-nomake", "tests", "-no-icu", "-no-dbus", "-no-feature-sql",
    "-no-openssl", "-schannel",
    "-qt-zlib", "-qt-libpng", "-qt-libjpeg", "-qt-pcre", "-qt-harfbuzz",
    # Also as CMake cache values: -no-openssl alone doesn't switch it off in an existing build folder.
    "--", "-DFEATURE_openssl=OFF", "-DFEATURE_openssl_runtime=OFF", "-DFEATURE_openssl_linked=OFF"
) -join " "

# Ninja (and vswhere, which vcvars64 calls) on PATH *before* cmd starts: a %PATH% inside the cmd line
# would be expanded before vcvars64 runs and throw away the compiler paths it adds.
$env:PATH = "$ninjaDir;${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer;$env:PATH"

function Invoke-Step([string]$title, [string]$dir, [string]$cmd) {
    Write-Host "== $title"
    New-Item -ItemType Directory -Force $dir | Out-Null
    cmd /c "call `"$vcvars`" >nul && cd /d `"$dir`" && $cmd"
    if ($LASTEXITCODE -ne 0) { throw "$title failed ($LASTEXITCODE)" }
}

$b1 = "$SrcDir/build-qtbase"
Invoke-Step "configure qtbase" $b1 "`"$base/configure.bat`" $configure"
Invoke-Step "build qtbase" $b1 "cmake --build . --parallel"
Invoke-Step "install qtbase" $b1 "cmake --install ."

$b2 = "$SrcDir/build-qtsvg"
Invoke-Step "configure qtsvg" $b2 "`"$Prefix/bin/qt-configure-module.bat`" `"$svg`""
Invoke-Step "build qtsvg" $b2 "cmake --build . --parallel"
Invoke-Step "install qtsvg" $b2 "cmake --install ."
Write-Host "Static Qt in $Prefix"
