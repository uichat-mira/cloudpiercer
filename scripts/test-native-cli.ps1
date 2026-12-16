$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:GITHUB_EVENT_NAME -ne 'push') {
    throw 'Requires disposable hosted runner'
}
$root = Join-Path $env:PUBLIC "cp-cli-$env:GITHUB_RUN_ID"
New-Item -ItemType Directory -Path $root | Out-Null
go build -tags cloudpiercer_native -o "$root\candidate.exe" ./cmd/cloudpiercer
if ($LASTEXITCODE) { throw 'candidate build failed' }
go test -c -o "$root\fixture.exe" ./cmd/cloudpiercer
if ($LASTEXITCODE) { throw 'fixture build failed' }
@'
$ErrorActionPreference = 'Stop'
$id = [Security.Principal.WindowsIdentity]::GetCurrent()
if ([Security.Principal.WindowsPrincipal]::new($id).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'elevated fixture' }
$key = "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$($id.User.Value)"
$env:USERPROFILE = (Get-ItemProperty -LiteralPath $key).ProfileImagePath
if ((Split-Path $env:USERPROFILE -Leaf) -ne 'cpclitest' -or !(Test-Path "Registry::HKEY_USERS\$($id.User.Value)")) { throw 'wrong profile' }
# Secondary logon on Server Core can precede shell folder initialization.
$env:APPDATA = Join-Path $env:USERPROFILE 'AppData\Roaming'
$env:LOCALAPPDATA = Join-Path $env:USERPROFILE 'AppData\Local'
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
$env:TMP = $env:TEMP
New-Item -Force -ItemType Directory -Path $env:APPDATA,$env:TEMP | Out-Null
$env:Path = "$env:SystemRoot\System32;$env:SystemRoot\System32\WindowsPowerShell\v1.0;$env:SystemRoot"
$env:RUNNER_ENVIRONMENT = 'github-hosted'
$env:CP_TEST_USER_PROFILE = '1'
$env:CP_NATIVE_STANDALONE = '1'
$env:CLOUDPIERCER_NATIVE_SERVICE_TEST = '1'
$env:CLOUDPIERCER_NATIVE_CANDIDATE = "$PSScriptRoot\candidate.exe"
Write-Output "standard user $($id.Name) profile=$env:APPDATA"
& "$PSScriptRoot\fixture.exe" '-test.v' '-test.run=^TestNativeServiceLifecycle
exit $LASTEXITCODE
'@ | Set-Content "$root\test.ps1" -Encoding ascii
$password = ConvertTo-SecureString ("Cp!" + [Guid]::NewGuid().ToString('N') + "a7") -AsPlainText -Force
$user = New-LocalUser -Name cpclitest -Password $password
try {
    $group = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $group | Where-Object SID -eq $user.SID)) {
        Add-LocalGroupMember -Group $group -Member $user
    }
    $cred = [PSCredential]::new("$env:COMPUTERNAME\cpclitest", $password)
    $p = Start-Process powershell.exe -Credential $cred -LoadUserProfile -WorkingDirectory $root -ArgumentList "-NoProfile -File $root\test.ps1" -Wait -PassThru -RedirectStandardOutput "$env:RUNNER_TEMP\cli.out" -RedirectStandardError "$env:RUNNER_TEMP\cli.err"
    Get-Content "$env:RUNNER_TEMP\cli.out","$env:RUNNER_TEMP\cli.err"
    Write-Output "Hosted login comparison"
    whoami.exe
    query.exe user
    $env:CP_TEST_USER_PROFILE = '1'
    $env:CP_NATIVE_STANDALONE = '1'
    $env:CLOUDPIERCER_NATIVE_SERVICE_TEST = '1'
    $env:CLOUDPIERCER_NATIVE_CANDIDATE = "$root\candidate.exe"
    $env:Path = "$env:SystemRoot\System32;$env:SystemRoot\System32\WindowsPowerShell\v1.0;$env:SystemRoot"
    & "$root\fixture.exe" '-test.v' '-test.run=^TestNativeServiceLifecycle -or !(Select-String -Path "$env:RUNNER_TEMP\cli.out" -SimpleMatch 'NATIVE_SERVICE_LIFECYCLE_OK')) { throw 'standard user CLI failed' }
} finally {
    Remove-LocalUser -SID $user.SID
} '-test.timeout=240s'
exit $LASTEXITCODE
'@ | Set-Content "$root\test.ps1" -Encoding ascii
$password = ConvertTo-SecureString ("Cp!" + [Guid]::NewGuid().ToString('N') + "a7") -AsPlainText -Force
$user = New-LocalUser -Name cpclitest -Password $password
try {
    $group = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $group | Where-Object SID -eq $user.SID)) {
        Add-LocalGroupMember -Group $group -Member $user
    }
    $cred = [PSCredential]::new("$env:COMPUTERNAME\cpclitest", $password)
    $p = Start-Process powershell.exe -Credential $cred -LoadUserProfile -WorkingDirectory $root -ArgumentList "-NoProfile -File $root\test.ps1" -Wait -PassThru -RedirectStandardOutput "$env:RUNNER_TEMP\cli.out" -RedirectStandardError "$env:RUNNER_TEMP\cli.err"
    Get-Content "$env:RUNNER_TEMP\cli.out","$env:RUNNER_TEMP\cli.err"
    if ($p.ExitCode -or !(Select-String -Path "$env:RUNNER_TEMP\cli.out" -SimpleMatch 'NATIVE_SERVICE_LIFECYCLE_OK')) { throw 'standard user CLI failed' }
} finally {
    Remove-LocalUser -SID $user.SID
} '-test.timeout=240s'
    if ($LASTEXITCODE) { throw 'hosted login comparison failed' }
    if ($p.ExitCode -or !(Select-String -Path "$env:RUNNER_TEMP\cli.out" -SimpleMatch 'NATIVE_SERVICE_LIFECYCLE_OK')) { throw 'standard user CLI failed' }
} finally {
    Remove-LocalUser -SID $user.SID
} '-test.timeout=240s'
exit $LASTEXITCODE
'@ | Set-Content "$root\test.ps1" -Encoding ascii
$password = ConvertTo-SecureString ("Cp!" + [Guid]::NewGuid().ToString('N') + "a7") -AsPlainText -Force
$user = New-LocalUser -Name cpclitest -Password $password
try {
    $group = Get-LocalGroup -SID 'S-1-5-32-545'
    if (-not (Get-LocalGroupMember -Group $group | Where-Object SID -eq $user.SID)) {
        Add-LocalGroupMember -Group $group -Member $user
    }
    $cred = [PSCredential]::new("$env:COMPUTERNAME\cpclitest", $password)
    $p = Start-Process powershell.exe -Credential $cred -LoadUserProfile -WorkingDirectory $root -ArgumentList "-NoProfile -File $root\test.ps1" -Wait -PassThru -RedirectStandardOutput "$env:RUNNER_TEMP\cli.out" -RedirectStandardError "$env:RUNNER_TEMP\cli.err"
    Get-Content "$env:RUNNER_TEMP\cli.out","$env:RUNNER_TEMP\cli.err"
    if ($p.ExitCode -or !(Select-String -Path "$env:RUNNER_TEMP\cli.out" -SimpleMatch 'NATIVE_SERVICE_LIFECYCLE_OK')) { throw 'standard user CLI failed' }
} finally {
    Remove-LocalUser -SID $user.SID
}
