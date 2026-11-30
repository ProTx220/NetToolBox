# Configure + build TeltoBox (Qt) with MSVC + Ninja.
# Usage:
#   ./build.ps1                      Release build in build/Release
#   ./build.ps1 -Config Debug        Debug build in build/Debug
#   ./build.ps1 -NoDeploy            skip windeployqt next to the exes in the build folder (done by default)
#   ./build.ps1 -Package             Release + portable folder dist/TeltoBox-<ver> + zip
#   ./build.ps1 -Static              one self-contained dist/TeltoBox-<ver>-win64.exe (no DLLs), like winbox.exe;
#                                    needs the static Qt from tools/build-static-qt.ps1
param(
    [string]$Config = "Release",
    [switch]$Deploy,   # kept for old scripts: deploying is the default now
    [switch]$NoDeploy,
    [switch]$Package,
    [switch]$Static,
    [string]$StaticQtDir = "D:/Qt/6.10.3-static",
    [string]$QtDir = "D:/Qt/6.10.3/msvc2022_64",
    [string]$VsDir = "D:/Microsoft Visual Studio/18/Community"
)
$ErrorActionPreference = "Stop"
if ($Package -or $Static) { $Config = "Release" }
$src    = $PSScriptRoot
$build  = Join-Path $src "build/$Config"
$target = ""
if ($Static) {
    if (-not (Test-Path "$StaticQtDir/lib/cmake/Qt6")) { throw "No static Qt in ${StaticQtDir}: run tools/build-static-qt.ps1 first" }
    $QtDir = $StaticQtDir
    $build = Join-Path $src "build/Static"
    $target = "--target teltobox" # the tests and the mock stay with the normal build
}
$vcvars = Join-Path $VsDir "VC/Auxiliary/Build/vcvars64.bat"
$ninja  = "D:/Qt/Tools/Ninja/ninja.exe"
$deployqt = "$QtDir/bin/windeployqt.exe"

$cmd = "call `"$vcvars`" >nul && " +
       "cmake -S `"$src`" -B `"$build`" -G Ninja -DCMAKE_MAKE_PROGRAM=`"$ninja`" " +
       "-DCMAKE_BUILD_TYPE=$Config -DCMAKE_PREFIX_PATH=`"$QtDir`" && " +
       "cmake --build `"$build`" $target"
cmd /c $cmd
if ($LASTEXITCODE -ne 0) { throw "Build failed ($LASTEXITCODE)" }

if ($Static) {
    $ver = (Select-String -Path "$src/CMakeLists.txt" -Pattern 'project\(TeltoBox VERSION ([0-9.]+)').Matches[0].Groups[1].Value
    $dist = Join-Path $src "dist"
    New-Item -ItemType Directory -Force $dist | Out-Null
    $exe = Join-Path $dist "TeltoBox-$ver-win64.exe"
    Copy-Item "$build/teltobox.exe" $exe -Force
    $size = "{0:N1} MB" -f ((Get-Item $exe).Length / 1MB)
    Write-Host "Single exe: $exe ($size)"
    return
}

# Qt DLLs next to the exes, so they start from the build folder whatever PATH holds
# (another app's Qt6Core.dll earlier on PATH gives "entry point not found").
if (-not $NoDeploy) {
    # + offscreen: the tests in this folder run headless (QT_QPA_PLATFORM=offscreen).
    & $deployqt --no-translations --include-plugins qoffscreen "$build/teltobox.exe" | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "windeployqt failed ($LASTEXITCODE)" }
    if (Test-Path "$build/rutos-mock.exe") { & $deployqt --no-translations "$build/rutos-mock.exe" | Out-Null }
}

if ($Package) {
    # Version from CMakeLists.txt: project(TeltoBox VERSION x.y.z ...)
    $ver = (Select-String -Path "$src/CMakeLists.txt" -Pattern 'project\(TeltoBox VERSION ([0-9.]+)').Matches[0].Groups[1].Value
    $dist = Join-Path $src "dist"
    $name = "TeltoBox-$ver-win64"
    $out  = Join-Path $dist $name
    if (Test-Path $out) { Remove-Item -Recurse -Force $out }
    New-Item -ItemType Directory -Force $out | Out-Null

    # Copy only the executables, then let windeployqt pull in exactly what they need.
    Copy-Item "$build/teltobox.exe" $out
    if (Test-Path "$build/rutos-mock.exe") { Copy-Item "$build/rutos-mock.exe" $out }
    & $deployqt --release --no-translations --no-system-d3d-compiler --no-opengl-sw --no-compiler-runtime "$out/teltobox.exe" | Out-Null
    if (Test-Path "$out/rutos-mock.exe") {
        & $deployqt --release --no-translations --no-system-d3d-compiler --no-opengl-sw --no-compiler-runtime "$out/rutos-mock.exe" | Out-Null
    }
    if ($LASTEXITCODE -ne 0) { throw "windeployqt failed ($LASTEXITCODE)" }

    # MSVC runtime DLLs next to the exe, so it starts on PCs without the VC++ redistributable.
    # Newest <version>/x64/Microsoft.VC*.CRT (skips helper folders like "v145" that have no x64 inside).
    $crt = Get-ChildItem "$VsDir/VC/Redist/MSVC/*/x64/Microsoft.VC*.CRT" -Directory -ErrorAction SilentlyContinue |
           Sort-Object { [version]($_.FullName -replace '.*\\MSVC\\([0-9.]+)\\.*', '$1') } -Descending |
           Select-Object -First 1
    if ($crt) { Copy-Item "$($crt.FullName)/*.dll" $out }
    else { Write-Warning "MSVC runtime not found: the package needs the VC++ redistributable installed" }
    Copy-Item (Join-Path $src "README.md") $out

    $zip = Join-Path $dist "$name.zip"
    if (Test-Path $zip) { Remove-Item -Force $zip }
    Compress-Archive -Path "$out/*" -DestinationPath $zip
    $size = "{0:N1} MB" -f ((Get-Item $zip).Length / 1MB)
    Write-Host "Package: $zip ($size)"
}
Write-Host "Built: $build/teltobox.exe"
