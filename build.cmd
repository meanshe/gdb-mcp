@echo off
setlocal EnableDelayedExpansion
rem Unified build entry (Windows). Output: dist\ at repo root.
rem   build.cmd           -> all
rem   build.cmd all       -> vet + test + dev + deploy
rem   build.cmd dev       -> current platform binary only
rem   build.cmd deploy    -> cross build + Unix-style packages + per-package SHA256
rem   build.cmd clean     -> remove dist\
rem Stage: STAGE=alpha|beta|rc|final (default final), STAGE_NUM=1..n
rem Package name: gdb-mcp-<version><stage>-<os>-<arch>[-<locale>].<ext>
rem Locale: omitted by default (= default Chinese); set LOCALE=en_US for non-Chinese builds.
rem CLDR underscore form (zh_CN, zh_Hans_CN, en_US); LOCALE=none also omits it.
rem NOTE: keep this file pure ASCII (GBK terminals break on non-ASCII bytes).

set "ROOT=%~dp0"
set "DIST=%ROOT%dist"
set "PKG=%DIST%\packages"
set "CODE=%ROOT%code"

rem ===== project settings start =====
set "PRODUCT=gdb-mcp"
set "APP_DIR=gdb-mcp"
set "MODULE=github.com/meanshe/gdb-mcp"
set "CMD=.\cmd\gdb-mcp"
set "VERSION_FILE=%CODE%\internal\version\version.go"
rem ===== project settings end =====

for /f "tokens=4 delims= " %%v in ('findstr /b /c:"var Version =" "%VERSION_FILE%"') do set "VERSION=%%v"
set "VERSION=%VERSION:"=%"
if "%VERSION%"=="" (
  echo cannot read Version from %VERSION_FILE%
  exit /b 1
)
rem %~dp0 ends with a backslash which escapes the closing quote; append "."
for /f "tokens=1" %%c in ('git -C "%ROOT%." rev-parse --short HEAD 2^>nul') do set "COMMIT=%%c"
if "%COMMIT%"=="" set "COMMIT=dev"
rem wmic is removed on modern Windows; use PowerShell for UTC build time.
for /f "delims=" %%t in ('powershell -NoProfile -Command "(Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')" 2^>nul') do set "BUILD_TIME=%%t"
if "%BUILD_TIME%"=="" set "BUILD_TIME=unknown"
set "LDFLAGS=-s -w -X %MODULE%/internal/version.Version=%VERSION% -X %MODULE%/internal/version.Commit=%COMMIT% -X %MODULE%/internal/version.BuildTime=%BUILD_TIME%"

set "STAGE=%STAGE%"
if "%STAGE%"=="" set "STAGE=final"
set "STAGE_NUM=%STAGE_NUM%"
set "TAG="
if /i "%STAGE%"=="alpha" set "TAG=-alpha%STAGE_NUM%"
if /i "%STAGE%"=="beta"  set "TAG=-beta%STAGE_NUM%"
if /i "%STAGE%"=="rc"    set "TAG=-rc%STAGE_NUM%"
if /i "%STAGE%"=="final" set "TAG="
if /i "%STAGE%"=="release" set "TAG="

set "LOCALE=%LOCALE%"
set "LOCALE_TAG="
if "%LOCALE%"=="" goto :locale_ok
if /i "%LOCALE%"=="none" goto :locale_ok
set "LOCALE_TAG=-%LOCALE%"
rem '-' is the top-level field separator and must not appear in the locale field.
echo(%LOCALE%| findstr /c:"-" >nul
if not errorlevel 1 (
  echo illegal LOCALE: %LOCALE% ^(use CLDR underscore form, e.g. zh_CN^)
  exit /b 1
)
:locale_ok

set "ACTION=%~1"
if "%ACTION%"=="" set "ACTION=all"
if /i "%ACTION%"=="dev"    goto :dev
if /i "%ACTION%"=="deploy" goto :deploy
if /i "%ACTION%"=="clean"  goto :clean
if /i "%ACTION%"=="all"    goto :all
echo usage: %~nx0 {all^|dev^|deploy^|clean}
exit /b 1

:all
pushd "%CODE%"
go vet ./...
if errorlevel 1 goto :failall
go test ./... -count=1
if errorlevel 1 goto :failall
popd
call :dev
if errorlevel 1 goto :fail
call :deploy
if errorlevel 1 goto :fail
exit /b 0
:failall
popd
goto :fail

:dev
if not exist "%DIST%" mkdir "%DIST%"
pushd "%CODE%"
echo ==^> dev windows/amd64
set "CGO_ENABLED=0"
go build -trimpath -buildmode=exe -ldflags "%LDFLAGS%" -o "%DIST%\%PRODUCT%.exe" %CMD%
if errorlevel 1 (popd ^& goto :fail)
popd
echo     -^> %DIST%\%PRODUCT%.exe
exit /b 0

:deploy
if not exist "%PKG%" mkdir "%PKG%"
del /q "%PKG%\*.tar.gz" "%PKG%\*.zip" "%PKG%\*.sha256" "%PKG%\SHA256SUMS" 2>nul
call :pack windows amd64 "" windows-amd64 zip
if errorlevel 1 goto :fail
call :pack linux amd64 "" linux-amd64 tgz
if errorlevel 1 goto :fail
call :pack linux arm64 "" linux-arm64 tgz
if errorlevel 1 goto :fail
call :pack linux arm 5 linux-armv5 tgz
if errorlevel 1 goto :fail
call :pack linux arm 7 linux-armv7 tgz
if errorlevel 1 goto :fail
exit /b 0

rem %1=os %2=arch %3=goarm %4=suffix %5=kind(zip|tgz)
:pack
set "POS=%~1"
set "PARCH=%~2"
set "PGOARM=%~3"
set "PSUFFIX=%~4"
set "PKIND=%~5"
set "STAGE_DIR=%TEMP%\%PRODUCT%-stage-%PSUFFIX%"
if exist "%STAGE_DIR%" rmdir /s /q "%STAGE_DIR%"
for %%d in (bin etc\%APP_DIR% man skills lib includes logs) do mkdir "%STAGE_DIR%\%%d"
rem skills asset: copy whole tree from repo root skills\ (SKILL.md/references/scripts).
if exist "%ROOT%skills\" (
  xcopy /e /i /y /q "%ROOT%skills\*" "%STAGE_DIR%\skills\" >nul
) else (
  type nul > "%STAGE_DIR%\skills\.gitkeep"
)
copy /y "%CODE%\.mcp.json.http.example" "%STAGE_DIR%\etc\%APP_DIR%\" >nul
copy /y "%CODE%\.mcp.json.stdio.example" "%STAGE_DIR%\etc\%APP_DIR%\" >nul
copy /y "%CODE%\config\config.env.example" "%STAGE_DIR%\etc\%APP_DIR%\" >nul
copy /y "%ROOT%README.md" "%STAGE_DIR%\" >nul
copy /y "%ROOT%LICENSE" "%STAGE_DIR%\" >nul
type nul > "%STAGE_DIR%\lib\.gitkeep"
type nul > "%STAGE_DIR%\includes\.gitkeep"
type nul > "%STAGE_DIR%\logs\.gitkeep"
> "%STAGE_DIR%\man\%PRODUCT%.1" echo .TH %PRODUCT% 1 "%BUILD_TIME:~0,10%" "%PRODUCT% %VERSION%" "User Commands"
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo .SH NAME
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo %PRODUCT% - GDB debug session manager for MCP clients
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo .SH SYNOPSIS
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo %PRODUCT% [version^|serve^|stop^|token] [options]
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo .SH FILES
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo bin/%PRODUCT%, etc/%APP_DIR%/, man/%PRODUCT%.1, skills/, lib/, includes/, logs/
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo .SH ENVIRONMENT
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo GDB_MCP_HTTP_ADDR, GDB_MCP_MAX_SESSIONS, GDB_MCP_PATH_MAP
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo .SH VERSION
>> "%STAGE_DIR%\man\%PRODUCT%.1" echo %VERSION%%TAG%

set "BIN=%STAGE_DIR%\bin\%PRODUCT%"
set "BMODE="
set "EXT=.tar.gz"
if "%PKIND%"=="zip" (
  set "BIN=%BIN%.exe"
  set "BMODE=-buildmode=exe"
  set "EXT=.zip"
)
set "ARCHIVE=%PKG%\%PRODUCT%-%VERSION%%TAG%-%PSUFFIX%%LOCALE_TAG%%EXT%"
for %%f in ("%ARCHIVE%") do set "ARCHIVE_FILE=%%~nxf"

echo ==^> %POS%/%PARCH% GOARM=%PGOARM%
pushd "%CODE%"
set "CGO_ENABLED=0"
set "GOOS=%POS%"
set "GOARCH=%PARCH%"
set "GOARM=%PGOARM%"
go build -trimpath %BMODE% -ldflags "%LDFLAGS%" -o "%BIN%" %CMD%
if errorlevel 1 (popd ^& goto :failpack)
popd

rem tar on Windows resolves E:\... as a remote host; archive from inside stage
rem to the parent dir (relative path, no drive colon) so the archive cannot
rem contain itself. Capture rc before popd overwrites it.
if /i "%PKIND%"=="zip" goto :packzip
pushd "%STAGE_DIR%"
tar -czf "../%ARCHIVE_FILE%" .
set "TAR_RC=%ERRORLEVEL%"
popd
if not "%TAR_RC%"=="0" goto :failpack
move /y "%TEMP%\%ARCHIVE_FILE%" "%ARCHIVE%" >nul
if errorlevel 1 goto :failpack
goto :packed
:packzip
rem MSYS tar -a writes tar data even for .zip; use Python for a real zip.
python -c "import os,sys,zipfile; src,out=sys.argv[1:3]; z=zipfile.ZipFile(out,'w',zipfile.ZIP_DEFLATED); [z.write(p,os.path.relpath(p,src).replace(os.sep,'/')) for r,_,fs in os.walk(src) for f in fs for p in [os.path.join(r,f)]]; z.close()" "%STAGE_DIR%" "%ARCHIVE%"
if errorlevel 1 goto :failpack
:packed

rem Write LF-terminated "<hash>  <name>" so sha256sum -c works on Unix too.
python -c "import hashlib,os,sys; p=sys.argv[1]; h=hashlib.sha256(open(p,'rb').read()).hexdigest(); f=open(p+'.sha256','w',encoding='ascii',newline='\n'); f.write(h+'  '+os.path.basename(p)+'\n'); f.close()" "%ARCHIVE%"
if errorlevel 1 goto :failpack
rmdir /s /q "%STAGE_DIR%"
echo     -^> %ARCHIVE%
echo     -^> %ARCHIVE%.sha256
exit /b 0
:failpack
if exist "%STAGE_DIR%" rmdir /s /q "%STAGE_DIR%"
exit /b 1

:clean
if exist "%DIST%" rmdir /s /q "%DIST%"
echo ==^> cleaned %DIST%
exit /b 0

:fail
echo build failed.
exit /b 1
