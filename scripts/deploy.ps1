# Builds the study page and the Linux server, copies them to ser8 and restarts
# the systemd unit. Secrets stay on ser8 (the unit's EnvironmentFile); this
# script never reads or copies server.env, the master key or the data directory.
#
# It builds WITHOUT the "dev" tag. A dev build (test login, fake provider) must
# never be deployed; the script also refuses a binary that contains the dev
# login route.
#
# Remote layout, matching deploy/study.service (WorkingDirectory is $RemoteDir):
#   $RemoteDir/$Binary        server binary (ExecStart)
#   $RemoteDir/web/dist/      built page (STUDY_WEB_DIR)
#   $RemoteDir/data/          study.db and uploaded files, untouched by deploys
#   $RemoteDir/server.env     secrets (EnvironmentFile), untouched by deploys
[CmdletBinding()]
param(
    [string]$SshHost = 'study@ser8',
    [string]$RemoteDir = '/home/study/harness-study',
    [string]$Binary = 'study-linux-amd64',
    [string]$Unit = 'study',
    [string]$GoArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) "study-deploy-$PID"

function Invoke-Checked([string]$Name, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$Name failed (exit $LASTEXITCODE)" }
}

try {
    New-Item -ItemType Directory -Path $stage | Out-Null

    Invoke-Checked 'web build' { npm --prefix (Join-Path $root 'web') run build }

    $built = Join-Path $stage 'study'
    $env:GOOS = 'linux'; $env:GOARCH = $GoArch; $env:CGO_ENABLED = '0'
    try {
        Push-Location $root
        Invoke-Checked 'go build' { go build -trimpath -o $built ./cmd/study }
    } finally {
        Pop-Location
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
    }
    if (Select-String -Path $built -Pattern 'api/dev/login' -SimpleMatch -Quiet) {
        throw 'this binary contains the dev login route; build without -tags dev'
    }

    # Upload next to the live files, then swap in one remote step so a failed
    # upload leaves the running version intact.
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
