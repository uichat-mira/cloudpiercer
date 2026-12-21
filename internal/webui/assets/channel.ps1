& {
    $ErrorActionPreference = 'Stop'
    {{if eq .Channel "classic"}}& node -e "const [a,b]=process.versions.node.split('.').map(Number);process.exit(a>22||a===22&&b>=12?0:1)"
    if ($LASTEXITCODE -ne 0 -or !(Get-Command npm -ErrorAction SilentlyContinue)) { throw 'Classic requires Node.js >=22.12 and npm.' }
    {{end}}$arch = $env:PROCESSOR_ARCHITEW6432
    if (!$arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    if ($env:OS -ne 'Windows_NT' -or $arch -ne 'AMD64') { throw 'Expected Windows x64.' }
    {{range .Downloads}}{{if eq .Platform "windows"}}$url = '{{.URL}}'
    $mirror = '{{.Mirror}}'
    $digest = '{{.SHA256}}'
    {{end}}{{end}}$tmp = Join-Path ([IO.Path]::GetTempPath()) ("cloudpiercer-" + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $zip = Join-Path $tmp 'device.zip'
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $zip -TimeoutSec 300
        } catch {
            if (!$mirror) { throw }
            Invoke-WebRequest -UseBasicParsing -Uri $mirror -OutFile $zip -TimeoutSec 300
        }
        if ((Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash -ne $digest) { throw 'SHA-256 mismatch' }
        Expand-Archive -LiteralPath $zip -DestinationPath $tmp
        if ((Get-Content -Raw -LiteralPath (Join-Path $tmp 'REVISION')).Trim() -cne '{{.Revision}}') { throw 'Revision mismatch' }
        & (Join-Path $tmp 'cloudpiercer.exe') {{.Command}}{{if .Server}} -server '{{.Server}}'{{end}}
        if ($LASTEXITCODE -ne 0) { throw "Setup failed (exit $LASTEXITCODE)." }
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force
    }
}
