& {
    $ErrorActionPreference = 'Stop'
    if (-not (Get-Command node -ErrorAction SilentlyContinue)) {
        throw 'Cloudpiercer DC edition requires Node.js >=22.12 with npm. Install from https://nodejs.org/ and reopen PowerShell.'
    }
    & node -e 'const [a,b]=process.versions.node.split(".").map(Number);process.exit(a>22||a===22&&b>=12?0:1)'
    if ($LASTEXITCODE -ne 0) { throw 'Node.js >=22.12 is required.' }
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("cloudpiercer-" + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $script = Join-Path $tmp 'install.cjs'
        Invoke-WebRequest -UseBasicParsing -Uri 'https://cloud-piercer.tomzlab.cn/install.cjs' -OutFile $script
        & node $script
        if ($LASTEXITCODE -ne 0) { throw "Cloudpiercer setup failed (exit $LASTEXITCODE)." }
    } finally {
        Remove-Item -LiteralPath $tmp -Recurse -Force
    }
}
