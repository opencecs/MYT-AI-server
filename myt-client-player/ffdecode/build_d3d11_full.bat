@echo off
REM Build d3d11render.dll with MSVC (main renderer + WGC capture obj)
set MSVC_ROOT=C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools\VC\Tools\MSVC\14.44.35207
set MSVC_BIN=%MSVC_ROOT%\bin\Hostx64\x64
set SDK_ROOT=C:\Program Files (x86)\Windows Kits\10
set SDK_VER=10.0.26100.0
set "SCRIPT_DIR=%~dp0"
set "OUT=%SCRIPT_DIR%..\d3d11render.dll"

echo === compile d3d11render.cpp ===
"%MSVC_BIN%\cl.exe" /c /utf-8 /O2 /MT /EHa /std:c++17 ^
  "%SCRIPT_DIR%d3d11render.cpp" ^
  /I"%MSVC_ROOT%\include" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\ucrt" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\um" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\shared" ^
  /Fo"%SCRIPT_DIR%d3d11render.obj"
if errorlevel 1 (echo FAILED compile main & exit /b 1)

echo === compile d3d11render_wgc.cpp ===
"%MSVC_BIN%\cl.exe" /c /utf-8 /O2 /MT /EHa /std:c++17 ^
  "%SCRIPT_DIR%d3d11render_wgc.cpp" ^
  /I"%MSVC_ROOT%\include" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\ucrt" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\um" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\shared" ^
  /I"%SDK_ROOT%\Include\%SDK_VER%\winrt" ^
  /Fo"%SCRIPT_DIR%d3d11render_wgc.obj"
if errorlevel 1 (echo FAILED compile wgc & exit /b 1)

echo === link ===
"%MSVC_BIN%\link.exe" /DLL /NOENTRY? /OUT:"%OUT%" 2>nul
"%MSVC_BIN%\link.exe" /DLL ^
  "%SCRIPT_DIR%d3d11render.obj" "%SCRIPT_DIR%d3d11render_wgc.obj" ^
  /LIBPATH:"%MSVC_ROOT%\lib\x64" ^
  /LIBPATH:"%SDK_ROOT%\Lib\%SDK_VER%\ucrt\x64" ^
  /LIBPATH:"%SDK_ROOT%\Lib\%SDK_VER%\um\x64" ^
  d3d11.lib dxgi.lib d3dcompiler.lib User32.lib WindowsApp.lib ^
  /DEF:"%SCRIPT_DIR%d3d11render.def" ^
  /OUT:"%OUT%"

if exist "%OUT%" (
    echo SUCCESS: %OUT%
    del /q d3d11render.obj d3d11render.exp d3d11render.lib 2>nul
) else (
    echo FAILED
)
