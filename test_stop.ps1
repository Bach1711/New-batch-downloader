# Test script to verify process kill functionality
# Run: .\test_stop.ps1

Write-Host "=== Testing Stop Functionality ===" -ForegroundColor Cyan

# Start a test process (ping)
Write-Host "Starting test process..."
$proc = Start-Process -FilePath "ping.exe" -ArgumentList "-t", "127.0.0.1" -PassThru -WindowStyle Hidden

Write-Host "Started process with PID: $($proc.Id)" -ForegroundColor Green

# Wait 3 seconds
Write-Host "Waiting 3 seconds..."
Start-Sleep -Seconds 3

# Kill the process
Write-Host "Killing process PID: $($proc.Id)..."
try {
    Stop-Process -Id $proc.Id -Force -ErrorAction Stop
    Write-Host "Process killed successfully!" -ForegroundColor Green
} catch {
    Write-Host "Failed to kill: $_" -ForegroundColor Red
}

# Also test with taskkill command
Write-Host ""
Write-Host "=== Testing with taskkill command ===" -ForegroundColor Cyan

$proc2 = Start-Process -FilePath "ping.exe" -ArgumentList "-t", "127.0.0.1" -PassThru -WindowStyle Hidden
Write-Host "Started process with PID: $($proc2.Id)" -ForegroundColor Green

Start-Sleep -Seconds 2

Write-Host "Killing with taskkill /T /F /PID..."
$result = & taskkill /T /F /PID $proc2.Id 2>&1
Write-Host $result

Start-Sleep -Seconds 1

# Check if process is still running
$stillRunning = Get-Process -Id $proc2.Id -ErrorAction SilentlyContinue
if ($stillRunning) {
    Write-Host "ERROR: Process is still running!" -ForegroundColor Red
} else {
    Write-Host "SUCCESS: Process is killed!" -ForegroundColor Green
}

Write-Host ""
Write-Host "Test complete!" -ForegroundColor Cyan
