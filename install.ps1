# nexus-omp installer for Windows (PowerShell 5.1+ / PowerShell 7+)
#
# Simple install:
#   irm https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.ps1 | iex
#
# With options:
#   & ([scriptblock]::Create((irm https://github.com/gaoxiang89/nexus-omp/releases/latest/download/install.ps1))) -Version v0.1.1 -InstallDir C:\Tools\nexus-omp
#
# Environment variables (for use with `irm ... | iex`):
#   NEXUS_OMP_INSTALL_DIR, NEXUS_OMP_VERSION, NEXUS_OMP_REPO, NEXUS_OMP_NO_PATH_UPDATE=1
param(
  [string]$InstallDir = $(if ($env:NEXUS_OMP_INSTALL_DIR) { $env:NEXUS_OMP_INSTALL_DIR } else { Join-Path $HOME '.local\bin' }),
  [string]$Version = $(if ($env:NEXUS_OMP_VERSION) { $env:NEXUS_OMP_VERSION } else { 'latest' }),
  [string]$Repo = $(if ($env:NEXUS_OMP_REPO) { $env:NEXUS_OMP_REPO } else { 'gaoxiang89/nexus-omp' }),
  [switch]$NoPathUpdate
)

& {
  $ErrorActionPreference = 'Stop'
  $skipPathUpdate = $NoPathUpdate -or ($env:NEXUS_OMP_NO_PATH_UPDATE -match '^(1|true|yes)$')
  $ProgressPreference = 'SilentlyContinue'

  function Get-Sha256Hex([string]$Path) {
    $stream = [System.IO.File]::OpenRead($Path)
    try {
      $sha = [System.Security.Cryptography.SHA256]::Create()
      try {
        $bytes = $sha.ComputeHash($stream)
        return ([System.BitConverter]::ToString($bytes) -replace '-', '').ToLowerInvariant()
      } finally {
        $sha.Dispose()
      }
    } finally {
      $stream.Dispose()
    }
  }
  try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
  } catch { }

  $archRaw = $env:PROCESSOR_ARCHITEW6432
  if ([string]::IsNullOrEmpty($archRaw)) {
    $archRaw = $env:PROCESSOR_ARCHITECTURE
  }
  switch ($archRaw.ToUpperInvariant()) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw "Unsupported Windows architecture: $archRaw (supported: amd64, arm64)" }
  }

  if ([string]::IsNullOrEmpty($Version) -or $Version -eq 'latest') {
    $baseUrl = "https://github.com/$Repo/releases/latest/download"
  } else {
    $tag = $Version
    if (-not $tag.StartsWith('v')) {
      $tag = "v$tag"
    }
    $baseUrl = "https://github.com/$Repo/releases/download/$tag"
  }

  $asset = "nexus-omp-windows-$arch.exe"
  $tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("nexus-omp-" + [guid]::NewGuid().ToString('N'))
  New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null
  try {
    $assetPath = Join-Path $tmpDir $asset
    $sumsPath = Join-Path $tmpDir 'SHA256SUMS'
    Write-Host "Downloading $asset ..."
    Invoke-WebRequest -Uri "$baseUrl/$asset" -OutFile $assetPath -UseBasicParsing
    Invoke-WebRequest -Uri "$baseUrl/SHA256SUMS" -OutFile $sumsPath -UseBasicParsing

    $expected = $null
    foreach ($line in Get-Content -LiteralPath $sumsPath) {
      $trimmed = $line.Trim()
      if ($trimmed -match '^([0-9a-fA-F]{64})\s+(.+)$' -and $Matches[2].Trim() -eq $asset) {
        $expected = $Matches[1].ToLowerInvariant()
        break
      }
    }
    if (-not $expected) {
      throw "SHA256SUMS does not contain an entry for $asset"
    }
    $actual = Get-Sha256Hex $assetPath
    if ($actual -ne $expected) {
      throw "Checksum mismatch for $asset (expected $expected, got $actual)"
    }

    if (-not (Test-Path -LiteralPath $InstallDir)) {
      New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    }
    $InstallDir = (Resolve-Path -LiteralPath $InstallDir).Path
    $target = Join-Path $InstallDir 'nexus-omp.exe'
    Copy-Item -LiteralPath $assetPath -Destination $target -Force
    Unblock-File -LiteralPath $target -ErrorAction SilentlyContinue

    # Keep an existing cmd wrapper pointing at the binary instead of an old JS entry.
    $cmdPath = Join-Path $InstallDir 'nexus-omp.cmd'
    if (Test-Path -LiteralPath $cmdPath) {
      Set-Content -LiteralPath $cmdPath -Encoding Ascii -Value "@echo off`r`n`"%~dp0nexus-omp.exe`" %*"
    }

    if (-not $skipPathUpdate) {
      $normalized = $InstallDir.TrimEnd('\')
      $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
      if ($null -eq $userPath) {
        $userPath = ''
      }
      $hasUser = $false
      foreach ($entry in ($userPath -split ';')) {
        if ($entry.Trim().TrimEnd('\') -ieq $normalized) {
          $hasUser = $true
          break
        }
      }
      if (-not $hasUser) {
        if ($userPath.Trim() -eq '') {
          $newUserPath = $InstallDir
        } else {
          $newUserPath = $userPath.TrimEnd(';') + ';' + $InstallDir
        }
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
        Write-Host "Added $InstallDir to user PATH (restart your terminal if needed)."
      }
      $hasProcess = $false
      foreach ($entry in ($env:Path -split ';')) {
        if ($entry.Trim().TrimEnd('\') -ieq $normalized) {
          $hasProcess = $true
          break
        }
      }
      if (-not $hasProcess) {
        $env:Path = "$InstallDir;$env:Path"
      }
    }

    Write-Host "Installed nexus-omp ($arch) -> $target"
    Write-Host "Next: nexus-omp on --default"
  } finally {
    if (Test-Path -LiteralPath $tmpDir) {
      Remove-Item -LiteralPath $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
  }
}
