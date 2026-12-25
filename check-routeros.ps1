# Reads every settings page of a real MikroTik router over its API (port 8728) and changes nothing.
#
#   ./check-routeros.ps1 -Router 192.168.88.1 [-User admin]
param(
    [Parameter(Mandatory)][string]$Router,
    [string]$User = 'admin'
)
$secret = Read-Host "Password of $User on $Router" -AsSecureString
Push-Location $PSScriptRoot
try {
    $env:NTB_ROUTEROS = $Router
    $env:NTB_ROUTEROS_USER = $User
    $env:NTB_ROUTEROS_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
    go test -count=1 -v -run TestRealSettings ./internal/drivers/routeros
} finally {
    Remove-Item Env:NTB_ROUTEROS, Env:NTB_ROUTEROS_USER, Env:NTB_ROUTEROS_PASSWORD -ErrorAction SilentlyContinue
    Pop-Location
}
