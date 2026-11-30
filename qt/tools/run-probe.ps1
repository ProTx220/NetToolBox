# Runs the read-only router check (teltobox-probe) from the Debug build.
#   ./tools/run-probe.ps1 192.168.1.1 admin [-Https] [-Out <dir>]
# The probe asks for the password itself (nothing is echoed).
param(
    [Parameter(Mandatory = $true)][string]$Address,
    [string]$User = "admin",
    [switch]$Https,
    [string]$Out = "$PSScriptRoot/../probe-result",
    [string]$QtDir = "D:/Qt/6.10.3/msvc2022_64"
)
$env:PATH = "$QtDir/bin;$env:PATH"
$probe = Join-Path $PSScriptRoot "../build/Debug/teltobox-probe.exe"
$probeArgs = @($Address, $User, "--out", $Out)
if ($Https) { $probeArgs += "--https" }
& $probe @probeArgs
Write-Host "probe exit code: $LASTEXITCODE"
