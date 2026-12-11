$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    docker compose run --build --rm migrate
    if ($LASTEXITCODE -ne 0) { throw 'Database migration failed.' }
    docker compose up --build -d server
    if ($LASTEXITCODE -ne 0) { throw 'Server startup failed.' }
    Write-Host 'Server started. Check http://127.0.0.1:8080/readyz for readiness.'
} finally {
    Pop-Location
}
