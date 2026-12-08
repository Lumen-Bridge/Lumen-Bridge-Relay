# Enrolls the relay agent and registers it to start at user logon.
#
# The agent also serves a loopback-only panel at http://127.0.0.1:8798/:
# connection status, relay accounts allowed to use this device, local models
# and one-time enrollment. Pass -PanelAddress off to disable it.
#
# LM Studio itself runs in the user session, so a per-user scheduled task is
# enough; no Windows service or administrator rights are required.
#
# Pairing-code flow (the code is created in Lumen Bridge: Аккаунт relay →
# Подключить сервер):
#   .\install-agent.ps1 -AgentPath .\agent.exe `
#       -Relay https://lm.example.com -Code K7M4-P9QX
#
# Username flow (the password is prompted once and is passed through an
# environment variable, not through the command line):
#   .\install-agent.ps1 -AgentPath .\agent.exe `
#       -Relay https://lm.example.com -Username alice
#
# To register a task over an existing configuration, omit -Relay/-Code/-Username
# or pass -SkipEnroll explicitly:
#   .\install-agent.ps1 -AgentPath .\agent.exe -SkipEnroll

param(
    [Parameter(Mandatory = $true)]
    [string]$AgentPath,

    [string]$ConfigPath = "$env:USERPROFILE\.config\lm-computer\relay-agent.json",

    [Alias("Relay")]
    [string]$RelayUrl,

    [Alias("Code")]
    [string]$PairingCode,

    [string]$Username,

    [System.Security.SecureString]$Password,

    [string]$DeviceName,

    [string]$LMStudioToken,

    [string]$TaskName = "LM Relay Agent",

    [string]$PanelAddress = "127.0.0.1:8798",

    [switch]$NoPanelShortcut,

    [switch]$SkipEnroll,

    [switch]$NoStart
)

$ErrorActionPreference = "Stop"

$agent = (Resolve-Path -LiteralPath $AgentPath).Path
$config = [System.IO.Path]::GetFullPath(
    $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($ConfigPath)
)
$configDir = Split-Path -Parent $config
New-Item -ItemType Directory -Force -Path $configDir | Out-Null

$requestedEnroll = -not $SkipEnroll -and (
    -not [string]::IsNullOrWhiteSpace($RelayUrl) -or
    -not [string]::IsNullOrWhiteSpace($PairingCode) -or
    -not [string]::IsNullOrWhiteSpace($Username)
)

if ($requestedEnroll) {
    if ([string]::IsNullOrWhiteSpace($RelayUrl)) {
        throw "Pass -Relay with -Code or -Username to enroll the agent."
    }
    if (-not [string]::IsNullOrWhiteSpace($PairingCode) -and
        -not [string]::IsNullOrWhiteSpace($Username)) {
        throw "Use either -Code or -Username, not both."
    }
    if ([string]::IsNullOrWhiteSpace($PairingCode) -and
        [string]::IsNullOrWhiteSpace($Username)) {
        throw "Pass -Code (recommended) or -Username to enroll the agent."
    }

    $enrollArgs = @(
        "enroll",
        "--relay", $RelayUrl,
        "--config", $config
    )
    if (-not [string]::IsNullOrWhiteSpace($PairingCode)) {
        $enrollArgs += @("--code", $PairingCode.Trim())
    }
    if (-not [string]::IsNullOrWhiteSpace($Username)) {
        $enrollArgs += @("--username", $Username.Trim())
        if ($null -eq $Password) {
            $Password = Read-Host -AsSecureString "Relay password for $($Username.Trim())"
        }
    }
    if (-not [string]::IsNullOrWhiteSpace($DeviceName)) {
        $enrollArgs += @("--device-name", $DeviceName)
    }
    if (-not [string]::IsNullOrWhiteSpace($LMStudioToken)) {
        $enrollArgs += @("--lmstudio-token", $LMStudioToken)
    }

    $previousPassword = $env:LM_RELAY_PASSWORD
    try {
        if ($null -ne $Password) {
            $env:LM_RELAY_PASSWORD = [System.Net.NetworkCredential]::new(
                "", $Password
            ).Password
        }
        & $agent @enrollArgs
        if ($LASTEXITCODE -ne 0) {
            throw "Agent enrollment failed with exit code $LASTEXITCODE."
        }
    }
    finally {
        if ($null -eq $previousPassword) {
            Remove-Item Env:\LM_RELAY_PASSWORD -ErrorAction SilentlyContinue
        }
        else {
            $env:LM_RELAY_PASSWORD = $previousPassword
        }
    }
}

if (-not (Test-Path -LiteralPath $config)) {
    throw "Agent config not found: $config. Pass -Relay with -Code or -Username."
}

$workdir = Split-Path -Parent $agent

$agentArgs = "-config `"$config`""
if (-not [string]::IsNullOrWhiteSpace($PanelAddress)) {
    $agentArgs += " -panel `"$PanelAddress`""
}

$action = New-ScheduledTaskAction `
    -Execute $agent `
    -Argument $agentArgs `
    -WorkingDirectory $workdir

$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME

$settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -RestartCount 10 `
    -RestartInterval (New-TimeSpan -Minutes 1) `
    -StartWhenAvailable

$principal = New-ScheduledTaskPrincipal `
    -UserId $env:USERNAME `
    -LogonType Interactive `
    -RunLevel Limited

Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $trigger `
    -Settings $settings `
    -Principal $principal `
    -Description "Lumen Bridge relay agent for LM Studio" `
    -Force | Out-Null

if (-not $NoStart) {
    Start-ScheduledTask -TaskName $TaskName
    Write-Host "Installed scheduled task '$TaskName' and started the agent."
}
else {
    Write-Host "Installed scheduled task '$TaskName'."
}
Write-Host "Config: $config"
if (-not [string]::IsNullOrWhiteSpace($PanelAddress) -and $PanelAddress -ne "off") {
    if (-not $NoPanelShortcut) {
        $shortcut = Join-Path ([Environment]::GetFolderPath("Programs")) "Lumen Bridge Panel.url"
        "[InternetShortcut]`r`nURL=http://$PanelAddress/`r`n" |
            Set-Content -LiteralPath $shortcut -Encoding ASCII
        Write-Host "Panel shortcut: $shortcut"
    }
    Write-Host "Panel: http://$PanelAddress/ (loopback only)"
}
Write-Host "Check: Get-ScheduledTask -TaskName '$TaskName' | Get-ScheduledTaskInfo"
