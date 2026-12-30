# Reads every settings page of a real MikroTik router over its API (port 8728) and changes nothing.
#
#   ./check-routeros.ps1 -Router 192.168.88.1 [-User admin]
#
# With -Undo it tries the automatic undo instead: it renames the router, waits until the router takes that
# back, and so RESTARTS it. Only for a test router (a CHR).
param(
    [Parameter(Mandatory)][string]$Router,
    [string]$User = 'admin',
    [switch]$Undo
)
$secret = Read-Host "Password of $User on $Router" -AsSecureString
Push-Location $PSScriptRoot
try {
    $env:NTB_ROUTEROS = $Router
    $env:NTB_ROUTEROS_USER = $User
    $env:NTB_ROUTEROS_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
    if ($Undo) {
        $env:NTB_ROUTEROS_UNDO = '1'
        go test -count=1 -v -timeout 12m -run TestRealUndo ./internal/drivers/routeros
    } else {
        go test -count=1 -v -run TestRealSettings ./internal/drivers/routeros
    }
} finally {
    Remove-Item Env:NTB_ROUTEROS, Env:NTB_ROUTEROS_USER, Env:NTB_ROUTEROS_PASSWORD, Env:NTB_ROUTEROS_UNDO -ErrorAction SilentlyContinue
    Pop-Location
}
