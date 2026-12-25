@echo off
setlocal

set "ROOT=%~dp0"
where go.exe >nul 2>nul
if errorlevel 1 (
    echo Go is not installed or is not available on PATH.
    exit /b 1
)
where ffmpeg >nul 2>nul
if errorlevel 1 (
    echo FFmpeg is not installed or is not available on PATH.
    exit /b 1
)

pushd "%ROOT%"
%ROOT%ee14filter.exe %*
set "RESULT=%ERRORLEVEL%"
popd
exit /b %RESULT%
