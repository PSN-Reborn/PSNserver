$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$envFile = Join-Path $root ".env"
if (-not (Test-Path $envFile)) { Copy-Item (Join-Path $root ".env.example") $envFile; Write-Host "Created .env. Set PSN_DATABASE_URL, then run again."; exit 1 }
Get-Content $envFile | ForEach-Object { if ($_ -match '^([^#][^=]*)=(.*)$') { [Environment]::SetEnvironmentVariable($matches[1], $matches[2]) } }
$exe = Join-Path $root "psnserver.exe"
if (-not (Test-Path $exe)) { $exe = Join-Path $root "psnserver" }
if (-not (Test-Path $exe)) { throw "psnserver executable missing. Download release artifact." }
Start-Process -FilePath $exe -WorkingDirectory $root -NoNewWindow
Write-Host "PSN Reborn Server started. Check http://127.0.0.1:8080/readyz"
