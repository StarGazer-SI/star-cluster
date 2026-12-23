# Project Rem — Star Cluster Installer (Windows PowerShell)
# Usage: irm https://get.projectrem.dev/install.ps1 | iex
$ErrorActionPreference = "Stop"

$Repo = if ($env:REM_RELEASE_REPO) { $env:REM_RELEASE_REPO } else { "StarGazer-SI/star-cluster" }
$Version = if ($env:REM_VERSION) { $env:REM_VERSION } else { "latest" }
$InstallDir = Join-Path $env:LOCALAPPDATA "Programs\ProjectRem"

function Write-Info($msg) { Write-Host "[rem-install] $msg" -ForegroundColor Cyan }

$Arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { throw "Unsupported Windows architecture: $env:PROCESSOR_ARCHITECTURE" }
}

$BaseUrl = if ($Version -eq "latest") {
    "https://github.com/$Repo/releases/latest/download"
} else {
    "https://github.com/$Repo/releases/download/$Version"
}

$Archive = "remctl_windows_$Arch.zip"
$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("rem-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $TmpDir -Force | Out-Null

try {
    Write-Info "Downloading $Archive and checksums.txt..."
    $ArchivePath = Join-Path $TmpDir $Archive
    $ChecksumPath = Join-Path $TmpDir "checksums.txt"
    Invoke-WebRequest -Uri "$BaseUrl/$Archive" -OutFile $ArchivePath -UseBasicParsing
    Invoke-WebRequest -Uri "$BaseUrl/checksums.txt" -OutFile $ChecksumPath -UseBasicParsing

    Write-Info "Verifying SHA-256 checksum..."
    $ExpectedLine = Get-Content $ChecksumPath | Where-Object { $_ -match "\s+$([regex]::Escape($Archive))$" } | Select-Object -First 1
    if (-not $ExpectedLine) { throw "Checksum entry not found for $Archive" }
    $ExpectedHash = ($ExpectedLine -split "\s+")[0].ToLowerInvariant()
    $ActualHash = (Get-FileHash -Path $ArchivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($ExpectedHash -ne $ActualHash) {
        throw "Checksum mismatch for $Archive (expected $ExpectedHash, got $ActualHash)"
    }

    Expand-Archive -Path $ArchivePath -DestinationPath $TmpDir -Force
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    Copy-Item -Path (Join-Path $TmpDir "remctl.exe") -Destination (Join-Path $InstallDir "remctl.exe") -Force

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($UserPath -notlike "*$InstallDir*") {
        [Environment]::SetEnvironmentVariable("Path", "$UserPath;$InstallDir", "User")
        $env:Path = "$env:Path;$InstallDir"
    }

    Write-Info "Installed remctl.exe to $InstallDir"

    if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
        Write-Warning "Docker Desktop was not detected. Install Docker Desktop (https://www.docker.com/products/docker-desktop/) and then run 'remctl init --web'."
        return
    }

    Write-Info "Launching Project Rem Setup Wizard in your browser..."
    & (Join-Path $InstallDir "remctl.exe") init --web
} finally {
    Remove-Item -Path $TmpDir -Recurse -Force -ErrorAction SilentlyContinue
}
