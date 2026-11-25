# Builds one of the two programs for Linux, copies it to ser8 and puts it in
# place. Secrets stay on ser8 (the unit's EnvironmentFile); this script never
# reads or copies an environment file, the master key or a data directory.
#
#   -Target study           (default) the study server and its page; restarts study.service
#   -Target contest-runner  the contest runner; contest-runner.timer starts the new binary at its next run
#
# It builds WITHOUT the "dev" tag. A dev build (test login, fake provider,
# fake backend, loopback fetching) must never be deployed; the script also
# refuses a binary that contains a dev-only name.
#
# Remote layout of study, matching deploy/study.service (WorkingDirectory is $RemoteDir):
#   $RemoteDir/$Binary        server binary (ExecStart)
#   $RemoteDir/web/dist/      built page (STUDY_WEB_DIR)
#   $RemoteDir/data/          study.db and uploaded files, untouched by deploys
#   $RemoteDir/server.env     secrets (EnvironmentFile), untouched by deploys
#
# Remote layout of contest-runner, matching deploy/contest-runner.service:
#   $RemoteDir/$Binary        runner binary (ExecStart)
#   $RemoteDir/state/         run history and lock, untouched by deploys
#   /etc/harness/contest-runner.env   secrets (EnvironmentFile, root only), untouched by deploys
[CmdletBinding()]
param(
    [ValidateSet('study', 'contest-runner')]
    [string]$Target = 'study',
    [string]$SshHost,
    [string]$RemoteDir,
    [string]$Binary,
    [string]$Unit = 'study',
    [string]$GoArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) "harness-deploy-$PID"

$targets = @{
    'study'          = @{ SshHost = 'study@ser8'; RemoteDir = '/home/study/harness-study'; Binary = 'study-linux-amd64'; DevName = 'api/dev/login' }
    'contest-runner' = @{ SshHost = 'contest@ser8'; RemoteDir = '/home/contest/harness-contest'; Binary = 'contest-runner-linux-amd64'; DevName = 'CONTEST_DEV_' }
}
$defaults = $targets[$Target]
if (-not $SshHost) { $SshHost = $defaults.SshHost }
if (-not $RemoteDir) { $RemoteDir = $defaults.RemoteDir }
if (-not $Binary) { $Binary = $defaults.Binary }

function Invoke-Checked([string]$Name, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$Name failed (exit $LASTEXITCODE)" }
}

try {
    New-Item -ItemType Directory -Path $stage | Out-Null

    if ($Target -eq 'study') {
        Invoke-Checked 'web build' { npm --prefix (Join-Path $root 'web') run build }
    }

    $built = Join-Path $stage $Target
    $env:GOOS = 'linux'; $env:GOARCH = $GoArch; $env:CGO_ENABLED = '0'
    try {
        Push-Location $root
        Invoke-Checked 'go build' { go build -trimpath -o $built "./cmd/$Target" }
    } finally {
        Pop-Location
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
    }
    if (Select-String -Path $built -Pattern $defaults.DevName -SimpleMatch -Quiet) {
        throw "this binary contains dev-only code ($($defaults.DevName)); build without -tags dev"
    }

    # Upload next to the live file, then swap in one remote step so a failed
    # upload leaves the running version intact.
    if ($Target -eq 'contest-runner') {
        Invoke-Checked 'prepare remote' { ssh $SshHost "mkdir -p $RemoteDir/state && rm -f $RemoteDir/$Binary.new" }
        Invoke-Checked 'upload runner' { scp $built "${SshHost}:$RemoteDir/$Binary.new" }
        # A run in progress keeps the old binary; the timer's next run starts the new one.
        Invoke-Checked 'swap' { ssh $SshHost "cd $RemoteDir && chmod +x $Binary.new && mv -f $Binary.new $Binary" }
        Write-Host "deployed to ${SshHost}:$RemoteDir (contest-runner.timer starts it at its next run)"
        return
    }

    Invoke-Checked 'prepare remote' { ssh $SshHost "mkdir -p $RemoteDir/web && rm -rf $RemoteDir/$Binary.new $RemoteDir/web/dist.new" }
    Invoke-Checked 'upload server' { scp $built "${SshHost}:$RemoteDir/$Binary.new" }
    Invoke-Checked 'upload web' { scp -r (Join-Path $root 'web/dist') "${SshHost}:$RemoteDir/web/dist.new" }

    $swap = @(
        "cd $RemoteDir",
        "chmod +x $Binary.new",
        "mv -f $Binary.new $Binary",
        'rm -rf web/dist.old',
        '{ [ ! -d web/dist ] || mv web/dist web/dist.old; }',
        'mv web/dist.new web/dist',
        "sudo -n systemctl restart $Unit",
        "systemctl is-active $Unit"
    ) -join ' && '
    Invoke-Checked 'swap and restart' { ssh $SshHost $swap }
    Write-Host "deployed to ${SshHost}:$RemoteDir ($Unit restarted)"
} finally {
    Remove-Item -Recurse -Force $stage -ErrorAction SilentlyContinue
}
