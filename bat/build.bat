@echo off
setlocal
cd /d "%~dp0.."

if not exist "dist" mkdir "dist"
if not exist "dist\config" mkdir "dist\config"

if exist "assets\app.syso" copy /y "assets\app.syso" "app.syso" >nul

echo Building OpenWebUi...
go build -ldflags="-H=windowsgui" -o "dist\openwebui.exe" .
set BUILD_ERR=%ERRORLEVEL%

if exist "app.syso" del /q "app.syso" >nul

if %BUILD_ERR% neq 0 (
    echo.
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo [OK] Built dist\openwebui.exe successfully.
endlocal
