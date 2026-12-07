# Builds study for Linux, copies it to ser8 and puts it in
# place. Secrets stay on ser8 (the unit's EnvironmentFile); this script never
# reads or copies an environment file, the master key or a data directory.
#
# It builds WITHOUT the "dev" tag and checks for the test login route.
# A development build must never be deployed.
#
# Remote layout of study, matching deploy/study.service (WorkingDirectory is $RemoteDir):
#   $RemoteDir/$Binary        server binary (ExecStart)
#   $RemoteDir/web/dist/      built page (STUDY_WEB_DIR)
#   $RemoteDir/data/          study.db and uploaded files, untouched by deploys
#   $RemoteDir/server.env     secrets (EnvironmentFile), untouched by deploys
[CmdletBinding()]
param(
    [ValidateSet('study')]
    [string]$Target = 'study',
    [string]$SshHost = 'study@ser8',
    [string]$RemoteDir = '/home/study/harness-study',
    [string]$Binary = 'study-linux-amd64',
    [string]$Unit = 'study',
    [string]$GoArch = 'amd64'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$root = Split-Path -Parent $PSScriptRoot
$stage = Join-Path ([IO.Path]::GetTempPath()) "harness-deploy-$PID"

function Invoke-Checked([string]$Name, [scriptblock]$Command) {
    & $Command
    if ($LASTEXITCODE -ne 0) { throw "$Name failed (exit $LASTEXITCODE)" }
}

try {
    New-Item -ItemType Directory -Path $stage | Out-Null

    Invoke-Checked 'web build' { npm --prefix (Join-Path $root 'web') run build }

    $built = Join-Path $stage $Target
    $env:GOOS = 'linux'; $env:GOARCH = $GoArch; $env:CGO_ENABLED = '0'
    try {
        Push-Location $root
        Invoke-Checked 'go build' { go build -trimpath -o $built "./cmd/$Target" }
    } finally {
        Pop-Location
        Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
    }
    if (Select-String -Path $built -Pattern 'api/dev/login' -SimpleMatch -Quiet) {
        throw "this binary contains dev-only code (api/dev/login); build without -tags dev"
    }

    # Upload next to the live file, then swap in one remote step so a failed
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
