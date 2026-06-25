@echo off
REM centosBuild.bat - 在 Windows 上交叉构建并打包用于 CentOS 的 Linux 可执行文件
REM 用法：在项目根目录运行此脚本：centosBuild.bat

setlocal enabledelayedexpansion

nREM 脚本所在目录（项目根）
set SCRIPT_DIR=%~dp0
set DIST=%SCRIPT_DIR%dist

nREM 清理旧的 dist
if exist "%DIST%" rd /s /q "%DIST%"
mkdir "%DIST%"

nREM 尝试用 git 获取短 commit id 作为版本号，否则使用时间戳
set GIT_COMMIT=
for /f "delims=" %%v in ('git rev-parse --short HEAD 2^>nul') do set GIT_COMMIT=%%v
if "%GIT_COMMIT%"=="" (
  for /f "tokens=1-3 delims=/ " %%a in ('date /t') do set DATE_PART=%%a
  for /f "tokens=1-2 delims=:" %%h in ("%time%") do set TIME_PART=%%h%%~n
  set GIT_COMMIT=%DATE_PART%_%TIME:~0,2%%TIME:~3,2%
)
set VERSION=%GIT_COMMIT%

nREM 构建环境：交叉编译为 linux/amd64。若需要 cgo，请把 CGO_ENABLED=1 并在 Linux 上构建或安装交叉编译链
set GOOS=linux
set GOARCH=amd64
set CGO_ENABLED=0

necho Building version %VERSION% for %GOOS%/%GOARCH% (CGO_ENABLED=%CGO_ENABLED%) ...

go build -ldflags "-s -w" -o "%DIST%\ssq-monitor-linux-amd64" .
if errorlevel 1 (
  echo Build failed.
  exit /b 1
)

nREM 进入 dist 并打包为 tar.gz（Windows 自带 tar 支持）
pushd "%DIST%"
set TAR_NAME=ssq-monitor-linux-amd64-%VERSION%.tar.gz
rem 使用 tar 创建 gz 包
 tar -czf "%TAR_NAME%" "ssq-monitor-linux-amd64"
if errorlevel 1 (
  echo Packaging failed.
  popd
  exit /b 1
)
popd

necho Packaged: %DIST%\%TAR_NAME%
endlocal
exit /b 0
