$ErrorActionPreference = 'Stop'
docker compose up --build -d postgres
docker compose run --rm server /psnserver migrate
docker compose up -d server
Write-Host 'PSN Reborn server ready at http://127.0.0.1:8080'
