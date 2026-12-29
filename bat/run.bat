@echo off
setlocal
cd /d "%~dp0.."

if not exist "dist\openwebui.exe" (
    echo dist\openwebui.exe not found. Running build.bat first...
    call "%~dp0build.bat"
    if errorlevel 1 exit /b 1
)

echo Starting OpenWebUi...
start "" "%~dp0..\dist\openwebui.exe"
endlocal
