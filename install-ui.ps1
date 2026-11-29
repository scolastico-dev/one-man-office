[CmdletBinding()]
param()

# Installs the omo ui (the native desktop app) on Windows from the latest
# release's installer, after verifying its checksum.

$ErrorActionPreference = "Stop"
$Repository = "scolastico-dev/one-man-office"
$ProductName = "omo ui"

if ($env:OS -ne "Windows_NT") {
    throw "This installer only supports Windows. Use install-ui.sh on Linux."
}

$WindowsArchitecture = if ($env:PROCESSOR_ARCHITEW6432) {
    $env:PROCESSOR_ARCHITEW6432
} else {
    $env:PROCESSOR_ARCHITECTURE
}
$Architecture = switch ($WindowsArchitecture) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { throw "Unsupported Windows architecture: $WindowsArchitecture" }
}

$Headers = @{ "User-Agent" = "omo-ui-installer" }
$Release = Invoke-RestMethod `
    -Uri "https://api.github.com/repos/$Repository/releases/latest" `
    -Headers $Headers
$Tag = [string]$Release.tag_name
if (-not $Tag) {
    throw "Could not determine the latest release."
}

$Version = $Tag -replace "^v", ""
$Asset = "omo-ui-$Version-windows-$Architecture.exe"
$ReleaseUrl = "https://github.com/$Repository/releases/download/$Tag"
$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("omo-ui-install-" + [guid]::NewGuid())
$Installer = Join-Path $TempDir $Asset
$Checksums = Join-Path $TempDir "SHA256SUMS"

try {
    New-Item -ItemType Directory -Path $TempDir | Out-Null
    try {
        Invoke-WebRequest -Uri "$ReleaseUrl/$Asset" -OutFile $Installer -Headers $Headers
    } catch {
        throw "Release $Tag has no $Asset."
    }
    Invoke-WebRequest -Uri "$ReleaseUrl/SHA256SUMS" -OutFile $Checksums -Headers $Headers

    $ChecksumPattern = "^([A-Fa-f0-9]{64})\s+\*?(\./)?$([regex]::Escape($Asset))$"
    $Expected = Get-Content $Checksums | ForEach-Object {
        if ($_ -match $ChecksumPattern) { [string]$Matches[1] }
    } | Select-Object -First 1
    if (-not $Expected) {
        throw "Release checksum for $Asset was not found."
    }

    $Actual = [string]((Get-FileHash -Algorithm SHA256 -Path $Installer).Hash)
    if (-not $Actual) {
        throw "Could not calculate the checksum for $Asset."
    }
    if ($Actual -ine $Expected) {
        throw "Checksum verification failed for $Asset."
    }

    $InstalledVersion = ""
    foreach ($Hive in @("HKCU", "HKLM")) {
        $Key = "${Hive}:\Software\Microsoft\Windows\CurrentVersion\Uninstall\$ProductName"
        if (Test-Path $Key) {
            $InstalledVersion = [string](Get-ItemProperty -Path $Key).DisplayVersion
            break
        }
    }

    if ($InstalledVersion -eq $Version) {
        Write-Host "$ProductName $Tag is already installed"
    } else {
        # The installer has no developer certificate, so Windows may show
        # SmartScreen; the checksum above is what vouches for the file.
        $Process = Start-Process -FilePath $Installer -ArgumentList "/S" -Wait -PassThru
        if ($Process.ExitCode -ne 0) {
            throw "The installer failed with exit code $($Process.ExitCode)."
        }
        if ($InstalledVersion) {
            Write-Host "Updated $ProductName from $InstalledVersion to $Version"
        } else {
            Write-Host "Installed $ProductName $Version"
        }
    }
} finally {
    if (Test-Path $TempDir) {
        Remove-Item -Recurse -Force $TempDir
    }
}
