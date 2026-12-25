@echo off
setlocal

REM ============================================================================
REM compile.bat  -  Cross-platform compile script for ee14filter
REM
REM Builds native executables for:
REM   - Windows (amd64, 386)
REM   - Linux   (amd64, arm64 [Raspberry Pi 4/5 64-bit], arm [Raspberry Pi 3/Zero])
REM   - macOS   (amd64 [Intel], arm64 [Apple Silicon])
REM
REM Prerequisites:
REM   - Go toolchain installed and on PATH  (go 1.20+)
REM   - Run from the executables/ folder or pass the project root as arg #1
REM ============================================================================

:: ---- resolve project root ---------------------------------------------------
if "%~1"=="" (
    set "PROJECT_ROOT=%~dp0.."
) else (
    set "PROJECT_ROOT=%~1"
)

pushd "%PROJECT_ROOT%" >nul
set "PROJECT_ROOT=%CD%"
popd >nul

set "SOURCE=%PROJECT_ROOT%\main.go"
set "OUT_ROOT=%~dp0"

if not exist "%SOURCE%" (
    echo ERROR: Source file not found: %SOURCE%
    exit /b 1
)

where go.exe >nul 2>nul
if errorlevel 1 (
    echo ERROR: Go is not installed or not on PATH.
    exit /b 1
)

set "GO_EXE=go.exe"

:: ---- create output directories ---------------------------------------------
mkdir "%OUT_ROOT%windows\amd64"  >nul 2>&1
mkdir "%OUT_ROOT%windows\386"    >nul 2>&1
mkdir "%OUT_ROOT%linux\amd64"    >nul 2>&1
mkdir "%OUT_ROOT%linux\arm64"    >nul 2>&1
mkdir "%OUT_ROOT%linux\arm"      >nul 2>&1
mkdir "%OUT_ROOT%macos\amd64"    >nul 2>&1
mkdir "%OUT_ROOT%macos\arm64"    >nul 2>&1

:: ---- Windows ----------------------------------------------------------------
pushd "%PROJECT_ROOT%" >nul
echo [1/8] Building Windows amd64 ...
set GOOS=windows
set GOARCH=amd64
%GO_EXE% build -o "%OUT_ROOT%windows\amd64\ee14filter.exe" "%SOURCE%"
if errorlevel 1 goto error
copy /Y "%OUT_ROOT%windows\amd64\ee14filter.exe" "%PROJECT_ROOT%\ee14filter.exe" >nul
if errorlevel 1 goto error

echo [2/8] Building Windows 386 ...
set GOOS=windows
set GOARCH=386
%GO_EXE% build -o "%OUT_ROOT%windows\386\ee14filter.exe" "%SOURCE%"
if errorlevel 1 goto error

:: ---- Linux ------------------------------------------------------------------
echo [3/8] Building Linux amd64 ...
set GOOS=linux
set GOARCH=amd64
%GO_EXE% build -o "%OUT_ROOT%linux\amd64\ee14filter" "%SOURCE%"
if errorlevel 1 goto error

echo [4/8] Building Linux arm64 (Raspberry Pi 4/5 64-bit) ...
set GOOS=linux
set GOARCH=arm64
%GO_EXE% build -o "%OUT_ROOT%linux\arm64\ee14filter" "%SOURCE%"
if errorlevel 1 goto error

echo [5/8] Building Linux arm v7 (Raspberry Pi 3/Zero 32-bit) ...
set GOOS=linux
set GOARCH=arm
set GOARM=7
%GO_EXE% build -o "%OUT_ROOT%linux\arm\ee14filter" "%SOURCE%"
if errorlevel 1 goto error

:: ---- macOS ------------------------------------------------------------------
echo [6/8] Building macOS amd64 (Intel) ...
set GOOS=darwin
set GOARCH=amd64
%GO_EXE% build -o "%OUT_ROOT%macos\amd64\ee14filter" "%SOURCE%"
if errorlevel 1 goto error

echo [7/8] Building macOS arm64 (Apple Silicon) ...
set GOOS=darwin
set GOARCH=arm64
%GO_EXE% build -o "%OUT_ROOT%macos\arm64\ee14filter" "%SOURCE%"
if errorlevel 1 goto error

:: ---- done ------------------------------------------------------------------
echo [8/8] All builds complete.
echo.
echo Executables are in:
echo   %PROJECT_ROOT%\ee14filter.exe
echo   %OUT_ROOT%windows\amd64\ee14filter.exe
echo   %OUT_ROOT%windows\386\ee14filter.exe
echo   %OUT_ROOT%linux\amd64\ee14filter
echo   %OUT_ROOT%linux\arm64\ee14filter   (Raspberry Pi 4/5 64-bit)
echo   %OUT_ROOT%linux\arm\ee14filter      (Raspberry Pi 3/Zero 32-bit)
echo   %OUT_ROOT%macos\amd64\ee14filter    (macOS Intel)
echo   %OUT_ROOT%macos\arm64\ee14filter    (macOS Apple Silicon)
goto end

:error
popd >nul 2>&1
echo.
echo ERROR: Build failed. Check the output above.
exit /b 1

:end
popd >nul 2>&1
set GOOS=
set GOARCH=
set GOARM=
endlocal
exit /b 0



