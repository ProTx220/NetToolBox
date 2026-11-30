<#
.SYNOPSIS
  Runs ./rsdk inside a WSL distribution, so the RUT260 SDK can be driven from Windows.

.DESCRIPTION
  OpenWrt cannot be built on NTFS. This wrapper runs the bash CLI in WSL; the build
  tree itself lives in the distro's Linux filesystem (WORK_DIR in sdk.conf,
  default ~/rut260-work), while sources and out/ stay in this Windows folder.

.EXAMPLE
  .\rsdk.ps1 doctor
  .\rsdk.ps1 build rut260-hello
  .\rsdk.ps1 -Distro Ubuntu-22.04 toolchain
  $env:RSDK_DISTRO = 'fedora-44'; .\rsdk.ps1 list
#>
[CmdletBinding()]
param(
    # WSL distribution to use. Default: $env:RSDK_DISTRO, else WSL's default distro.
    [string]$Distro = $env:RSDK_DISTRO,
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$Rest
)

$ErrorActionPreference = 'Stop'

if (-not (Get-Command wsl.exe -ErrorAction SilentlyContinue)) {
    throw 'WSL is not installed. Install it with: wsl --install -d Ubuntu-22.04'
}

$root = $PSScriptRoot
# D:\projects\x -> /mnt/d/projects/x
$drive = $root.Substring(0, 1).ToLower()
$wslRoot = '/mnt/' + $drive + ($root.Substring(2) -replace '\\', '/')

# Quote every argument for bash (single quotes, escaping embedded ones).
$quoted = @($Rest | ForEach-Object { "'" + ($_ -replace "'", "'\''") + "'" }) -join ' '
$cmd = "cd '$wslRoot' && ./rsdk $quoted"

$wslArgs = @()
if ($Distro) { $wslArgs += @('-d', $Distro) }
# bash -lc gives a login shell (PATH from ~/.profile, e.g. node from 'n').
$wslArgs += @('-e', 'bash', '-lc', $cmd)

& wsl.exe @wslArgs
exit $LASTEXITCODE
