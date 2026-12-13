<#
.SYNOPSIS
    Installs wincappy (cappy.exe and wincappy.exe) from GitHub Releases.

.DESCRIPTION
    Downloads the release zip for this PC's CPU (x64 or Arm64), checks it against
    checksums.txt, copies it to the install folder, adds the folder to the user PATH
    and creates a Start menu shortcut for the tray app. No administrator rights needed.

    Run it again to update. Run it with -Uninstall to remove wincappy (the config in
    %APPDATA%\wincappy and the recordings are kept).

    One-liner (PowerShell):
        irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1 | iex

    With options:
        & ([scriptblock]::Create((irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1))) -Version v0.0.1

    The environment variables WINCAPPY_VERSION and WINCAPPY_INSTALL_DIR are used
    when -Version or -InstallDir is not given (handy with `irm | iex`).

.PARAMETER Version
    The release tag to install, for example v0.0.1. Default: the latest release.

.PARAMETER InstallDir
    Where to put the files. Default: %LOCALAPPDATA%\Programs\wincappy

.PARAMETER NoPath
    Do not add the install folder to the user PATH.

.PARAMETER NoShortcut
    Do not create the Start menu shortcut for wincappy.exe.

.PARAMETER Start
    Start the tray app (wincappy.exe) after installing.

.PARAMETER Uninstall
    Remove wincappy: stop the tray app, delete the install folder, the Start menu
    shortcut, the "Start with Windows" entry and the PATH entry.
#>
[CmdletBinding()]
param(
    [string]$Version = $env:WINCAPPY_VERSION,
    [string]$InstallDir = $env:WINCAPPY_INSTALL_DIR,
    [switch]$NoPath,
    [switch]$NoShortcut,
    [switch]$Start,
    [switch]$Uninstall
)

# Do not use `exit` in this script: with `irm | iex` it would close the user's window.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest is much faster without the progress bar

$Repo = 'yteraoka/wincappy'
$AppName = 'wincappy'
$RunKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'

if (-not $InstallDir) {
    $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\$AppName"
}
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
$Shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) "$AppName.lnk"

function Write-Step([string]$Message) {
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Get-Arch {
    # PROCESSOR_ARCHITEW6432 is set when an x86 PowerShell runs on 64-bit Windows.
    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (-not $cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    switch ($cpu) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "Unsupported CPU architecture: $cpu (wincappy supports x64 and Arm64)" }
    }
}

function Test-WindowsBuild {
    $build = [Environment]::OSVersion.Version.Build
    if ($build -lt 20348) {
        Write-Warning "This Windows (build $build) does not support process loopback capture: wincappy needs Windows 11 or Windows 10 build 20348 or later."
    }
}

function Invoke-Download([string]$Url, [string]$OutFile) {
    $params = @{ Uri = $Url; UseBasicParsing = $true; Headers = @{ 'User-Agent' = "$AppName-installer" } }
    if ($OutFile) { $params.OutFile = $OutFile }
    Invoke-WebRequest @params
}

function Get-LatestTag {
    $release = Invoke-RestMethod -UseBasicParsing -Headers @{ 'User-Agent' = "$AppName-installer" } `
        -Uri "https://api.github.com/repos/$Repo/releases/latest"
    return $release.tag_name
}

function Get-UserPath {
    # Read the raw value so that entries like %USERPROFILE%\bin stay unexpanded.
    $key = (Get-Item 'HKCU:\').OpenSubKey('Environment')
    if (-not $key) { return '' }
    try {
        return [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    } finally {
        $key.Close()
    }
}

function Set-UserPath([string]$Value) {
    $key = (Get-Item 'HKCU:\').OpenSubKey('Environment', $true)
    try {
        $key.SetValue('Path', $Value, [Microsoft.Win32.RegistryValueKind]::ExpandString)
    } finally {
        $key.Close()
    }
    # Setting a user variable through .NET broadcasts WM_SETTINGCHANGE, so that
    # Explorer (and windows started from it) see the new PATH.
    [Environment]::SetEnvironmentVariable('WINCAPPY_INSTALLER_TMP', '1', 'User')
    [Environment]::SetEnvironmentVariable('WINCAPPY_INSTALLER_TMP', $null, 'User')
}

function Split-PathList([string]$Value) {
    return @($Value -split ';' | Where-Object { $_ -ne '' })
}

function Test-SameDir([string]$Left, [string]$Right) {
    $l = [Environment]::ExpandEnvironmentVariables($Left).TrimEnd('\')
    $r = [Environment]::ExpandEnvironmentVariables($Right).TrimEnd('\')
    return [string]::Equals($l, $r, [StringComparison]::OrdinalIgnoreCase)
}

function Add-ToUserPath([string]$Dir) {
    $entries = Split-PathList (Get-UserPath)
    if (-not ($entries | Where-Object { Test-SameDir $_ $Dir })) {
        Set-UserPath (($entries + $Dir) -join ';')
        Write-Step "Added $Dir to the user PATH"
    }
    # This session too
    if (-not (Split-PathList $env:Path | Where-Object { Test-SameDir $_ $Dir })) {
        $env:Path = "$env:Path;$Dir"
    }
}

function Remove-FromUserPath([string]$Dir) {
    $entries = Split-PathList (Get-UserPath)
    $kept = @($entries | Where-Object { -not (Test-SameDir $_ $Dir) })
    if ($kept.Count -ne $entries.Count) {
        Set-UserPath ($kept -join ';')
        Write-Step "Removed $Dir from the user PATH"
    }
}

function Get-InstalledProcess([string]$Name) {
    # Only the copies in the install folder: their files are locked while they run.
    return @(Get-Process -Name $Name -ErrorAction SilentlyContinue | Where-Object {
            $_.Path -and (Test-SameDir (Split-Path $_.Path -Parent) $InstallDir)
        })
}

function Stop-TrayApp {
    # cappy.exe may be recording a meeting: do not kill it, ask the user to stop it.
    if ((Get-InstalledProcess 'cappy').Count -gt 0) {
        throw "cappy.exe in $InstallDir is running. Stop it (Ctrl-C in its window) and run the installer again."
    }
    $procs = Get-InstalledProcess $AppName
    if ($procs.Count -gt 0) {
        Write-Step "Stopping the running $AppName.exe"
        $procs | Stop-Process -Force
        $procs | Wait-Process -Timeout 10 -ErrorAction SilentlyContinue
        return $true
    }
    return $false
}

function New-Shortcut([string]$Path, [string]$Target) {
    $shell = New-Object -ComObject WScript.Shell
    $lnk = $shell.CreateShortcut($Path)
    $lnk.TargetPath = $Target
    $lnk.WorkingDirectory = Split-Path $Target -Parent
    $lnk.Description = 'wincappy: record, transcribe and summarize meetings'
    $lnk.Save()
}

function Install-Wincappy([string]$Tag, [bool]$AddPath, [bool]$AddShortcut, [bool]$StartApp) {
    Test-WindowsBuild
    $arch = Get-Arch

    if (-not $Tag) {
        Write-Step 'Looking up the latest release'
        $Tag = Get-LatestTag
    }
    if (-not $Tag.StartsWith('v')) { $Tag = "v$Tag" }
    $ver = $Tag.Substring(1)
    $zipName = "${AppName}_${ver}_windows_${arch}.zip"
    $base = "https://github.com/$Repo/releases/download/$Tag"

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("$AppName-install-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Write-Step "Downloading $zipName ($Tag)"
        $zip = Join-Path $tmp $zipName
        Invoke-Download "$base/$zipName" $zip

        Write-Step 'Verifying the checksum'
        $sums = (Invoke-Download "$base/checksums.txt").Content
        if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
        $line = $sums -split "`r?`n" | Where-Object { ($_ -split '\s+')[1] -eq $zipName } | Select-Object -First 1
        if (-not $line) { throw "$zipName is not listed in checksums.txt" }
        $want = ($line -split '\s+')[0]
        $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash
        if ($got -ne $want) { throw "Checksum mismatch for ${zipName}: expected $want, got $got" }

        $extract = Join-Path $tmp 'files'
        Expand-Archive -Path $zip -DestinationPath $extract
        foreach ($exe in 'cappy.exe', 'wincappy.exe') {
            if (-not (Test-Path (Join-Path $extract $exe))) { throw "$exe is missing from $zipName" }
        }

        $wasRunning = Stop-TrayApp
        Write-Step "Installing to $InstallDir"
        New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
        Copy-Item -Path (Join-Path $extract '*') -Destination $InstallDir -Recurse -Force
        Get-ChildItem -Path $InstallDir -Recurse -File | Unblock-File
    } finally {
        Remove-Item -Path $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    $trayExe = Join-Path $InstallDir 'wincappy.exe'
    if ($AddPath) { Add-ToUserPath $InstallDir }
    if ($AddShortcut) {
        New-Shortcut $Shortcut $trayExe
        Write-Step "Created the Start menu shortcut $Shortcut"
    }

    $installed = & (Join-Path $InstallDir 'cappy.exe') version 2>&1
    Write-Host ''
    Write-Host "Installed: $installed" -ForegroundColor Green
    Write-Host ''
    Write-Host 'Next steps:'
    Write-Host '  cappy config edit   # create the config file'
    Write-Host '  cappy doctor        # check the setup'
    Write-Host '  wincappy            # start the tray app (also in the Start menu)'
    if ($AddPath) {
        Write-Host ''
        Write-Host 'Open a new terminal window if `cappy` is not found.'
    }

    if ($StartApp -or $wasRunning) {
        Start-Process -FilePath $trayExe
        Write-Step 'Started the tray app'
    }
}

function Uninstall-Wincappy {
    Stop-TrayApp | Out-Null

    # "Start with Windows" from the tray menu, if it points to this copy
    $run = Get-ItemProperty -Path $RunKey -Name $AppName -ErrorAction SilentlyContinue
    if ($run -and ($run.$AppName.Trim('"') -like "$InstallDir\*")) {
        Remove-ItemProperty -Path $RunKey -Name $AppName
        Write-Step 'Removed the "Start with Windows" entry'
    }
    if (Test-Path $Shortcut) {
        Remove-Item -Path $Shortcut -Force
        Write-Step "Removed $Shortcut"
    }
    Remove-FromUserPath $InstallDir
    if (Test-Path $InstallDir) {
        Remove-Item -Path $InstallDir -Recurse -Force
        Write-Step "Removed $InstallDir"
    }
    Write-Host ''
    Write-Host "Uninstalled $AppName. The config ($env:APPDATA\$AppName) and the recordings are kept." -ForegroundColor Green
}

# PowerShell 5.1 may not offer TLS 1.2 by default.
if ($PSVersionTable.PSVersion.Major -lt 6) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}

if ($Uninstall) {
    Uninstall-Wincappy
} else {
    Install-Wincappy -Tag $Version -AddPath (-not $NoPath) -AddShortcut (-not $NoShortcut) -StartApp $Start.IsPresent
}
