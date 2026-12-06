<#
.SYNOPSIS
Builds the LM Relay for linux/amd64 and deploys it over SSH.

.DESCRIPTION
The remote installer stops lm-relay, backs up the binary and SQLite database,
installs the new binary, restarts the service and checks /healthz. On failure
the previous binary is restored automatically.

.EXAMPLE
.\deploy-relay.ps1 -Server relay.example.com -KeyPath ~\.ssh\deploy

.EXAMPLE
.\deploy-relay.ps1 -Server 87.120.165.9 -KeyPath ~\.ssh\shorkey_deploy -SkipBuild
#>
[CmdletBinding()]
param(
  [string]$Server = $env:LM_RELAY_SERVER,
  [string]$User = $(if ($env:LM_RELAY_USER) { $env:LM_RELAY_USER } else { 'root' }),
  [int]$Port = $(if ($env:LM_RELAY_PORT) { [int]$env:LM_RELAY_PORT } else { 22 }),
  [string]$KeyPath = $env:LM_RELAY_KEY,
  [string]$RemoteDir = $(if ($env:LM_RELAY_REMOTE_DIR) { $env:LM_RELAY_REMOTE_DIR } else { '/opt/lm-relay' }),
  [string]$Service = $(if ($env:LM_RELAY_SERVICE) { $env:LM_RELAY_SERVICE } else { 'lm-relay' }),
  [string]$DbPath = $(if ($env:LM_RELAY_DB) { $env:LM_RELAY_DB } else { '/var/lib/lm-relay/relay.db' }),
  [string]$BackupDir = $(if ($env:LM_RELAY_BACKUP_DIR) { $env:LM_RELAY_BACKUP_DIR } else { '/root/lm-relay-backups' }),
  [string]$HealthUrl = $(if ($env:LM_RELAY_HEALTH_URL) { $env:LM_RELAY_HEALTH_URL } else { 'http://127.0.0.1:8787/healthz' }),
  [string]$Binary = $env:LM_RELAY_BINARY,
  [switch]$SkipBuild,
  [switch]$BuildOnly
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($Server)) {
  throw 'Server is required. Pass -Server or set LM_RELAY_SERVER.'
}

foreach ($value in @($RemoteDir, $Service, $DbPath, $BackupDir, $HealthUrl)) {
  if ($value -match "['`r`n]") {
    throw "Remote paths and service names must not contain quotes or newlines: $value"
  }
}

$relayRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$repoRoot = (Resolve-Path (Join-Path $relayRoot '..\..')).Path
if ([string]::IsNullOrWhiteSpace($Binary)) {
  $Binary = Join-Path $repoRoot 'dist/lm-relay-linux-amd64'
}

function Assert-Native {
  param([Parameter(Mandatory = $true)][string]$Step)
  if ($LASTEXITCODE -ne 0) {
    throw "$Step failed with exit code $LASTEXITCODE"
  }
}

if (-not $SkipBuild) {
  $go = Get-Command go -ErrorAction SilentlyContinue
  if (-not $go) {
    throw 'Go was not found in PATH. Install Go or pass -SkipBuild with a ready binary.'
  }
  $binaryDir = Split-Path -Parent $Binary
  if (-not (Test-Path $binaryDir)) {
    New-Item -ItemType Directory -Path $binaryDir | Out-Null
  }
  $oldGOOS = $env:GOOS
  $oldGOARCH = $env:GOARCH
  try {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    Write-Host 'Building relay for linux/amd64...'
    Push-Location $relayRoot
    try {
      & $go.Source build -trimpath -ldflags '-s -w' -o $Binary ./cmd/relay
      Assert-Native 'go build'
    } finally {
      Pop-Location
    }
  } finally {
    $env:GOOS = $oldGOOS
    $env:GOARCH = $oldGOARCH
  }
}

if (-not (Test-Path $Binary)) {
  throw "Binary not found: $Binary"
}
if ($BuildOnly) {
  Write-Host "Built $Binary"
  return
}

if (-not (Get-Command ssh -ErrorAction SilentlyContinue) -or
    -not (Get-Command scp -ErrorAction SilentlyContinue)) {
  throw 'ssh and scp must be available.'
}

$sshArgs = @(
  '-p', "$Port",
  '-o', 'BatchMode=yes',
  '-o', 'StrictHostKeyChecking=accept-new'
)
$scpArgs = @(
  '-P', "$Port",
  '-o', 'BatchMode=yes',
  '-o', 'StrictHostKeyChecking=accept-new'
)
if (-not [string]::IsNullOrWhiteSpace($KeyPath)) {
  $KeyPath = (Resolve-Path $KeyPath).Path
  $sshArgs += @('-i', $KeyPath)
  $scpArgs += @('-i', $KeyPath)
}

$target = "$User@$Server"
$stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMdd-HHmmss')
$remoteBinary = "/tmp/lm-relay-$stamp"
$remoteScript = "/tmp/lm-relay-install-$stamp.sh"

# Windows may check out the remote installer with CRLF. Bash needs LF.
$tempScript = Join-Path ([IO.Path]::GetTempPath()) "lm-relay-install-$PID.sh"
$scriptText = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'remote-install.sh'))
$scriptText = $scriptText -replace "`r`n", "`n"
[IO.File]::WriteAllText($tempScript, $scriptText, (New-Object System.Text.UTF8Encoding($false)))

function Remove-RemoteTemps {
  try {
    & ssh @sshArgs $target "rm -f '$remoteBinary' '$remoteScript'" 2>$null | Out-Null
  } catch {
    # Best effort.
  }
  Remove-Item $tempScript -Force -ErrorAction SilentlyContinue
}

try {
  Write-Host "Checking $target..."
  & ssh @sshArgs $target "systemctl cat '$Service' >/dev/null 2>&1"
  Assert-Native "SSH check for $target"

  Write-Host 'Uploading binary...'
  & scp @scpArgs $Binary "${target}:${remoteBinary}"
  Assert-Native 'scp binary'
  & scp @scpArgs $tempScript "${target}:${remoteScript}"
  Assert-Native 'scp installer'

  Write-Host 'Installing...'
  $remoteCommand = @(
    "bash '$remoteScript'",
    "--binary '$remoteBinary'",
    "--remote-dir '$RemoteDir'",
    "--service '$Service'",
    "--db '$DbPath'",
    "--backup-dir '$BackupDir'",
    "--health-url '$HealthUrl'"
  ) -join ' '
  & ssh @sshArgs $target $remoteCommand
  Assert-Native 'remote install'

  Write-Host "Relay deployed to $target"
} finally {
  Remove-RemoteTemps
}
