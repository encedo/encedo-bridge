; The Windows installer, for the current user: no administrator rights.
;
;   makensis -DVERSION=0.9.0 -DARCH=amd64|arm64 -DBIN=<directory with the programs> -DOUT=<setup.exe> installer.nsi
;
; Silent: setup.exe /S, "%LOCALAPPDATA%\Programs\Encedo Bridge\uninstall.exe" /S.
; The configuration (%AppData%\com.encedo.bridge) is never touched, not by the uninstaller either.
; Paths have backslashes: makensis takes them on every system, slashes not on Windows.
Unicode true
!include MUI2.nsh
!include LogicLib.nsh
!include x64.nsh

!define NAME "Encedo Bridge"
!define MAKER "RKV sp. z o.o."
!define APPID "com.encedo.bridge"
!define UNINST "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APPID}"
!define AUMID "Software\Classes\AppUserModelId\${APPID}"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${NAME}"
RequestExecutionLevel user
SetCompressor /SOLID lzma
VIProductVersion "${VERSION}.0"
VIAddVersionKey ProductName "${NAME}"
VIAddVersionKey ProductVersion "${VERSION}"
VIAddVersionKey FileVersion "${VERSION}"
VIAddVersionKey FileDescription "${NAME} setup"
VIAddVersionKey CompanyName "${MAKER}"
VIAddVersionKey LegalCopyright "Copyright (c) 2026 Krzysztof Rutecki"

!define MUI_ICON "icon.ico"
!define MUI_UNICON "icon.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\encedo-bridge-gui.exe"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; A running window's file cannot be replaced: the window is ended, after a question (a silent run does
; not ask).
!macro EndRunning
  ${If} ${FileExists} "$INSTDIR\encedo-bridge-gui.exe"
    ClearErrors
    FileOpen $0 "$INSTDIR\encedo-bridge-gui.exe" a
    ${If} ${Errors}
      ${If} ${Cmd} `MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION "${NAME} is running. It will be closed, and the PPA is off the internet until it is started again." /SD IDOK IDCANCEL`
        Abort
      ${EndIf}
      nsExec::Exec 'taskkill /F /IM encedo-bridge-gui.exe'
      Pop $0
      Sleep 1000
    ${Else}
      FileClose $0
    ${EndIf}
  ${EndIf}
!macroend

Function .onInit
  SetShellVarContext current
!if "${ARCH}" == "arm64"
  ${IfNot} ${IsNativeARM64}
    MessageBox MB_OK|MB_ICONSTOP "This installer is for Windows on ARM. This computer needs the amd64 one." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
!else
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "${NAME} needs a 64-bit Windows." /SD IDOK
    SetErrorLevel 2
    Quit
  ${EndIf}
!endif
FunctionEnd

Section
  !insertmacro EndRunning
  SetOutPath "$INSTDIR"
  File "${BIN}\encedo-bridge-gui.exe"
  File "${BIN}\encedo-bridge.exe"
  File "icon.ico"
  File "..\..\README.md"
  File "/oname=LICENSE.txt" "..\..\LICENSE"
  File "..\..\THIRD_PARTY_LICENSES.txt"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\${NAME}.lnk" "$INSTDIR\encedo-bridge-gui.exe" "" "$INSTDIR\icon.ico"

  ; What a notification calls this program: without it, its identifier.
  WriteRegStr HKCU "${AUMID}" "DisplayName" "${NAME}"
  WriteRegStr HKCU "${AUMID}" "IconUri" "$INSTDIR\icon.ico"

  WriteRegStr HKCU "${UNINST}" "DisplayName" "${NAME}"
  WriteRegStr HKCU "${UNINST}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST}" "Publisher" "${MAKER}"
  WriteRegStr HKCU "${UNINST}" "URLInfoAbout" "https://rkv.pl"
  WriteRegStr HKCU "${UNINST}" "DisplayIcon" "$INSTDIR\icon.ico"
  WriteRegStr HKCU "${UNINST}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINST}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST}" "NoRepair" 1
SectionEnd

Function un.onInit
  SetShellVarContext current
FunctionEnd

Section Uninstall
  !insertmacro EndRunning
  Delete "$INSTDIR\encedo-bridge-gui.exe"
  Delete "$INSTDIR\encedo-bridge.exe"
  Delete "$INSTDIR\icon.ico"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\THIRD_PARTY_LICENSES.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${NAME}.lnk"
  DeleteRegKey HKCU "${AUMID}"
  DeleteRegKey HKCU "${UNINST}"
SectionEnd
