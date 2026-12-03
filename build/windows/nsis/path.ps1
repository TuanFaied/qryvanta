# Adds or removes one folder in the user's or the machine's PATH, for the Qryvanta installer
# ("Add the CLI to PATH") and uninstaller.
#
# NSIS strings are limited to 1024 characters, which a PATH can exceed, and
# [Environment]::SetEnvironmentVariable would expand %VARIABLES% in PATH for good. So this reads
# and writes the registry value as it is (REG_EXPAND_SZ, unexpanded). The installer broadcasts
# WM_SETTINGCHANGE afterwards.
#
#   powershell -NoProfile -ExecutionPolicy Bypass -File path.ps1 -Action add -Scope user -Dir C:\...\Qryvanta
#
# Exit codes: 0 done (or nothing to do), 1 failed.
param(
    [Parameter(Mandatory = $true)][ValidateSet('add', 'remove')][string]$Action,
    [Parameter(Mandatory = $true)][ValidateSet('user', 'machine')][string]$Scope,
    [Parameter(Mandatory = $true)][string]$Dir,
    # Tests point this at another key instead of the real environment.
    [string]$Key = ''
)

$ErrorActionPreference = 'Stop'
try {
    if ($Key -ne '') {
        $root = [Microsoft.Win32.Registry]::CurrentUser
        $subKey = $Key
    } elseif ($Scope -eq 'user') {
        $root = [Microsoft.Win32.Registry]::CurrentUser
        $subKey = 'Environment'
    } else {
        $root = [Microsoft.Win32.Registry]::LocalMachine
        $subKey = 'SYSTEM\CurrentControlSet\Control\Session Manager\Environment'
    }
    $env = $root.CreateSubKey($subKey, $true)
    $current = [string]$env.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)

    $dirNorm = $Dir.TrimEnd('\')
    $entries = @($current -split ';' | Where-Object { $_ -ne '' })
    $others = @($entries | Where-Object { $_.TrimEnd('\') -ine $dirNorm })

    if ($Action -eq 'add') {
        if ($others.Count -ne $entries.Count) { exit 0 } # already there
        $new = ($entries + $dirNorm) -join ';'
    } else {
        if ($others.Count -eq $entries.Count) { exit 0 } # not there
        $new = $others -join ';'
    }
    $env.SetValue('Path', $new, [Microsoft.Win32.RegistryValueKind]::ExpandString)
    $env.Close()
    exit 0
} catch {
    Write-Output "Could not update PATH: $($_.Exception.Message)"
    exit 1
}
