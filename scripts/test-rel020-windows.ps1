$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:GITHUB_REF -notin @('refs/heads/beta', 'refs/heads/dev')) {
    throw 'REL-020 account fixture is restricted to disposable GitHub-hosted dev or beta runners'
}
$evidence = Join-Path $env:RUNNER_TEMP 'rel020-evidence'
New-Item -ItemType Directory -Path $evidence | Out-Null
$root = Join-Path $env:PUBLIC ("cp-rel020-" + $env:GITHUB_RUN_ID + "-" + $env:GITHUB_RUN_ATTEMPT)
$repo = Join-Path $root 'cp'
$oracle = Join-Path $root 'oracle'
$results = Join-Path $root 'results'
$account = 'cprel020'
$created = $false
function Check-Native([string]$what) {
    if ($LASTEXITCODE -ne 0) { throw "$what failed: $LASTEXITCODE" }
}
try {
    New-Item -ItemType Directory -Path $root,$repo,$results | Out-Null
    git rev-parse HEAD
    Check-Native 'candidate SHA'
    $archive = Join-Path $root 'source.zip'
    git archive --format=zip --output=$archive HEAD
    Check-Native 'candidate archive'
    Expand-Archive -LiteralPath $archive -DestinationPath $repo
    Remove-Item -LiteralPath $archive
    $oracleSha = git -C .rel020-oracle rev-parse HEAD
    Check-Native 'oracle SHA'
    if ($oracleSha -ne 'd8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b') { throw 'wrong oracle revision' }
    # Hosted workspace and Public may reside on different drives.
    # Copy only the separately checked-out public oracle (no saved credentials).
    robocopy.exe (Join-Path $PWD '.rel020-oracle') $oracle /E /NFL /NDL /NJH /NJS /NP
    if ($LASTEXITCODE -ge 8) { throw "oracle copy failed: $LASTEXITCODE" }
    $LASTEXITCODE = 0
    $packages = @('localfs','localfs/dcgrant','localprovider','localprocess','localsession','outputlog','dc','ripgrep','transport')
    foreach ($pkg in $packages) {
        $binary = Join-Path $repo "internal/$pkg/rel020.test.exe"
        go test -c -o $binary "./internal/$pkg"
        Check-Native "compile $pkg"
    }
    $node = (Get-Command node.exe).Source
    $git = (Get-Command git.exe).Source
    $python = (Get-Command python.exe -ErrorAction SilentlyContinue).Source
    $manifest = @{
        root = $root; repo = $repo; oracle = $oracle; results = $results
        packages = $packages; node = $node; git = $git; python = $python
        account = $account; sha = $env:GITHUB_SHA
    }
    $password = ConvertTo-SecureString ("Cp!" + [Guid]::NewGuid().ToString('N') + "a7") -AsPlainText -Force
    $user = New-LocalUser -Name $account -Password $password -Description 'Disposable REL-020 standard-user fixture'
    $created = $true
    $manifest.sid = $user.SID.Value
    $manifest | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $root 'manifest.json') -Encoding utf8
    $users = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $users | Where-Object SID -eq $user.SID)) {
        Add-LocalGroupMember -Group $users -Member $user
    }
    $admins = Get-LocalGroup -SID 'S-1-5-32-544'
    if (Get-LocalGroupMember -Group $admins | Where-Object SID -eq $user.SID) { throw 'fixture must not be an administrator' }
    icacls.exe $root /grant ("*" + $user.SID.Value + ':(OI)(CI)M') /T /Q | Out-Null
    Check-Native 'fixture directory access'
    $cred = [PSCredential]::new("$env:COMPUTERNAME\$account", $password)
    $harness = Join-Path $repo 'scripts/test-rel020-windows.cjs'
    $manifestFile = Join-Path $root 'manifest.json'
    $p = Start-Process -FilePath $node -ArgumentList @('"'+$harness+'"','"'+$manifestFile+'"') -WorkingDirectory $root -Credential $cred -LoadUserProfile -Wait -PassThru -RedirectStandardOutput (Join-Path $evidence 'standard-user.log') -RedirectStandardError (Join-Path $evidence 'standard-user.stderr.log')
    Get-Content -LiteralPath (Join-Path $evidence 'standard-user.log') -Tail 100
    Get-Content -LiteralPath (Join-Path $evidence 'standard-user.stderr.log') -Tail 40
    if ($p.ExitCode -ne 0) { throw "standard-user harness exit $($p.ExitCode)" }
} finally {
    if (Test-Path $results) { Copy-Item -Path "$results\*" -Destination $evidence -Recurse -Force }
    if ($created) { Remove-LocalUser -Name $account }
}
