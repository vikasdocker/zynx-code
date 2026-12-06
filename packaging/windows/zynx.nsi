; Zynx Code installer (NSIS) - wraps the tested PowerShell install/uninstall logic.
!include "MUI2.nsh"

!define APPNAME "Zynx Code"
!define COMPANY "Blueflutex"
!ifndef ARCH
  !define ARCH "x64"
!endif

Name "${APPNAME}"
OutFile "${__FILEDIR__}\..\..\release-win\Zynx-Code-Setup-${ARCH}.exe"
InstallDir "$LOCALAPPDATA\Blueflutex\Zynx"
InstallDirRegKey HKCU "Software\Blueflutex\Zynx" "InstallDir"
RequestExecutionLevel user
Unicode true
SetCompressor /SOLID lzma

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Section "Install"
  SetOutPath "$INSTDIR"
  File /r "${__FILEDIR__}\..\..\release-win\stage\*"
  ExecWait 'powershell -NoProfile -ExecutionPolicy Bypass -File "$INSTDIR\install.ps1" -InstallDir "$INSTDIR"' $0
  WriteRegStr HKCU "Software\Blueflutex\Zynx" "InstallDir" "$INSTDIR"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
SectionEnd

Section "Uninstall"
  ExecWait 'powershell -NoProfile -ExecutionPolicy Bypass -File "$INSTDIR\uninstall.ps1" -InstallDir "$INSTDIR"' $0
  RMDir /r "$INSTDIR"
SectionEnd
