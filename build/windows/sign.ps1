# Signs Windows files with Authenticode, for the release workflow (#86).
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File build\windows\sign.ps1 bin\qryvanta.exe ...
#
# The certificate comes from the environment, never from the repository:
#   QRYVANTA_SIGN_PFX       path to a .pfx file (the workflow writes it from a secret, then deletes it)
#   QRYVANTA_SIGN_PASSWORD  its password
#   QRYVANTA_SIGN_TIMESTAMP RFC 3161 timestamp server (default: http://timestamp.digicert.com)
# NSIS calls it for the uninstaller and the installer (makensis -DQRYVANTA_SIGN=...).
#
# Exit codes: 0 signed, 1 failed (the release fails rather than ship a half-signed build).
param([Parameter(Mandatory = $true, ValueFromRemainingArguments = $true)][string[]]$Files)

$ErrorActionPreference = 'Stop'
$pfx = $env:QRYVANTA_SIGN_PFX
if (-not $pfx -or -not (Test-Path $pfx)) {
    Write-Output 'sign.ps1: QRYVANTA_SIGN_PFX does not name a certificate file'
    exit 1
}
$timestamp = if ($env:QRYVANTA_SIGN_TIMESTAMP) { $env:QRYVANTA_SIGN_TIMESTAMP } else { 'http://timestamp.digicert.com' }

# signtool.exe from the newest Windows SDK.
$signtool = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin\*\x64\signtool.exe" -ErrorAction SilentlyContinue |
    Sort-Object { [version]($_.Directory.Parent.Name) } -Descending | Select-Object -First 1
if (-not $signtool) {
    Write-Output 'sign.ps1: signtool.exe not found (install the Windows SDK)'
    exit 1
}

foreach ($file in $Files) {
    & $signtool.FullName sign /fd SHA256 /td SHA256 /tr $timestamp /f $pfx /p $env:QRYVANTA_SIGN_PASSWORD $file
    if ($LASTEXITCODE -ne 0) {
        Write-Output "sign.ps1: signing $file failed"
        exit 1
    }
}
exit 0
