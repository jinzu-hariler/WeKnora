@echo off
setlocal
pushd "%~dp0"
wsl.exe -d Ubuntu-22.04 --exec bash local-tree/run.sh %*
set "exitcode=%errorlevel%"
popd
exit /b %exitcode%
