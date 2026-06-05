@echo off
REM Test script to verify process kill functionality
REM Run: .\test_stop.bat

echo === Testing Stop Functionality ===

REM Start a test process
start /B cmd /c "ping -t 127.0.0.1 > nul"

REM Give it time to start
timeout /t 2 /nobreak > nul

REM Find the ping process
for /f "tokens=2" %%a in ('tasklist /FI "IMAGENAME eq ping.exe" /NH') do (
    echo Found ping process with PID: %%a
    echo Killing PID %%a...
    taskkill /T /F /PID %%a
    if errorlevel 1 (
        echo Failed to kill process
    ) else (
        echo Process killed successfully!
    )
)

pause
