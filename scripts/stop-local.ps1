$process = Get-Process psnserver -ErrorAction SilentlyContinue
if ($process) { $process | Stop-Process; Write-Host "PSN Reborn Server stopped." } else { Write-Host "PSN Reborn Server not running." }
