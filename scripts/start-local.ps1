param([switch]$Migrate)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$envFile = Join-Path $root '.env'
if (-not (Test-Path $envFile)) { throw 'Copy .env.example to .env and set your PostgreSQL connection string first.' }
Get-Content $envFile | ForEach-Object {
    if ($_ -match '^([A-Z_]+)=(.*)$') {
        [Environment]::SetEnvironmentVariable($matches[1], $matches[2], 'Process')
    }
}
$exe = Join-Path $root 'psnserver.exe'
if (-not (Test-Path $exe)) { throw 'psnserver.exe missing. Download a verified Windows build.' }
if ($Migrate) {
    & $exe migrate
    if ($LASTEXITCODE -ne 0) { throw "Migration failed with exit code $LASTEXITCODE" }
}
Write-Host 'Starting in foreground. Press Ctrl+C for graceful shutdown. Readiness is reported by /readyz.'
& $exe
if ($LASTEXITCODE -ne 0) { throw "Server exited with code $LASTEXITCODE" }
