try { Invoke-RestMethod http://127.0.0.1:8080/readyz | ConvertTo-Json } catch { Write-Error "Server unavailable: $($_.Exception.Message)"; exit 1 }
