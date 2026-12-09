; Cross Copy Paste for Windows: installer.
;
; Per-user (no administrator rights): installs to
; %LOCALAPPDATA%\Programs\Cross Copy Paste, adds a Start menu entry, an entry
; under Settings > Apps (with an uninstaller) and, optionally, starts with
; Windows. Running a newer installer upgrades in place: it closes the running
; app, replaces it, keeps your choices and settings, and starts it again.
;
; Built by the Dockerfile next to this folder:
;   makensis -NOCD -DVERSION=0.1.0 -DEXE=crosscopypaste.exe -DICON=setup.ico -DLICENSE=LICENSE \
;            -DNOTICES=notices.txt -DOUTFILE=CrossCopyPaste-Setup-0.1.0.exe installer.nsi
; Silent install / uninstall: add /S.

; 64-bit installer, matching the x64 app.
Target amd64-unicode
ManifestDPIAware true
SetCompressor /SOLID lzma

!ifndef VERSION
  !error "Pass -DVERSION=x.y.z"
!endif

!define APP_NAME "Cross Copy Paste"
!define APP_ID "CrossCopyPaste"
!define EXE_NAME "crosscopypaste.exe"
!define TRAY_CLASS "CrossCopyPasteTray"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"
!define RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"
!define REPO "https://github.com/DenocyteLab/CrossCopyPaste"

Name "${APP_NAME}"
OutFile "${OUTFILE}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\${APP_NAME}"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
BrandingText "${APP_NAME} ${VERSION}"
ShowInstDetails nevershow
ShowUninstDetails nevershow

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "FileDescription" "${APP_NAME} Setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "GNU General Public License 3"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "Sections.nsh"
!include "WinMessages.nsh"

Var WasRunning

; The installer's own icon (pages rising out of a box, drawn by src/icon.rs),
; for the Setup .exe and the uninstaller; the app keeps its icon.
!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_WELCOMEFINISHPAGE_BITMAP "installer/sidebar.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "installer/sidebar.bmp"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC

!define MUI_WELCOMEPAGE_TITLE "Install ${APP_NAME} ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Copy text on one device and paste it on another.$\r$\n$\r$\nThis installs ${APP_NAME} for your Windows account only, so it doesn't need administrator rights.$\r$\n$\r$\nIf ${APP_NAME} is running, it's closed for the update and started again afterwards. Your settings are kept."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "${APP_NAME} is installed"
!define MUI_FINISHPAGE_TEXT "Look for its icon in the notification area, next to the clock. The first time it starts, it opens its window so you can sign in."
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE_NAME}"
!define MUI_FINISHPAGE_RUN_TEXT "Start ${APP_NAME} now"
!define MUI_FINISHPAGE_LINK "Setup guide"
!define MUI_FINISHPAGE_LINK_LOCATION "https://crosscopypaste.com/guides/windows"
!insertmacro MUI_PAGE_FINISH

!define MUI_UNCONFIRMPAGE_TEXT_TOP "${APP_NAME} will be uninstalled from the following folder. Sign out in the app first to free this PC's place."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

; ---------------------------------------------------------------------------

Section "${APP_NAME}" SecApp
  SectionIn RO
  Call CloseRunning
  SetOutPath "$INSTDIR"
  File "/oname=${EXE_NAME}" "${EXE}"
  File "/oname=LICENSE.txt" "${LICENSE}"
  ; The licenses of the crates in the app (notices.sh).
  File "/oname=licenses.txt" "${NOTICES}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"

  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${APP_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${EXE_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegStr HKCU "${UNINST_KEY}" "URLInfoAbout" "${REPO}"
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" $0
SectionEnd

Section "Start menu entry" SecStartMenu
  CreateShortcut "$SMPROGRAMS\${APP_NAME}.lnk" "$INSTDIR\${EXE_NAME}"
SectionEnd

Section "Start with Windows" SecAutostart
  ; The same entry the app's own "Start with Windows" switch uses.
  WriteRegStr HKCU "${RUN_KEY}" "${APP_ID}" '"$INSTDIR\${EXE_NAME}"'
SectionEnd

Section "-Finish"
  ; Choices turned off on an upgrade are removed.
  ${IfNot} ${SectionIsSelected} ${SecStartMenu}
    Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  ${EndIf}
  ${IfNot} ${SectionIsSelected} ${SecAutostart}
    DeleteRegValue HKCU "${RUN_KEY}" "${APP_ID}"
  ${EndIf}
  ; A silent upgrade restarts the app if it was running.
  ${If} ${Silent}
  ${AndIf} $WasRunning == 1
    Exec '"$INSTDIR\${EXE_NAME}"'
  ${EndIf}
SectionEnd

Function .onInit
  ; Upgrading: start from what's there now instead of the defaults.
  ReadRegStr $0 HKCU "${UNINST_KEY}" "InstallLocation"
  ${If} $0 != ""
    ${IfNot} ${FileExists} "$SMPROGRAMS\${APP_NAME}.lnk"
      !insertmacro UnselectSection ${SecStartMenu}
    ${EndIf}
    ReadRegStr $1 HKCU "${RUN_KEY}" "${APP_ID}"
    ${If} $1 == ""
      !insertmacro UnselectSection ${SecAutostart}
    ${EndIf}
  ${EndIf}
FunctionEnd

!macro CLOSE_RUNNING un
  Function ${un}CloseRunning
    StrCpy $WasRunning 0
    FindWindow $0 "${TRAY_CLASS}"
    ${If} $0 <> 0
      StrCpy $WasRunning 1
      DetailPrint "Closing ${APP_NAME}…"
      SendMessage $0 ${WM_CLOSE} 0 0 /TIMEOUT=5000
      ${For} $1 1 50
        Sleep 100
        FindWindow $0 "${TRAY_CLASS}"
        ${If} $0 = 0
          ${Break}
        ${EndIf}
      ${Next}
      Sleep 500 ; let the process finish exiting so its exe can be replaced
    ${EndIf}
  FunctionEnd
!macroend
!insertmacro CLOSE_RUNNING ""
!insertmacro CLOSE_RUNNING "un."

; ---------------------------------------------------------------------------

Section "Uninstall"
  Call un.CloseRunning
  Delete "$INSTDIR\${EXE_NAME}"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\licenses.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  DeleteRegValue HKCU "${RUN_KEY}" "${APP_ID}"
  DeleteRegKey HKCU "${UNINST_KEY}"
  ; The app's name and icon for notifications (registered by the app).
  DeleteRegKey HKCU "Software\Classes\AppUserModelId\com.crosscopypaste"

  ; Settings (server address, encrypted token and key, certificate) are kept
  ; unless the user asks; a silent uninstall keeps them.
  MessageBox MB_YESNO|MB_ICONQUESTION "Also delete your ${APP_NAME} settings (server address, encrypted token and key, certificate)?" /SD IDNO IDNO keep_settings
    RMDir /r "$LOCALAPPDATA\${APP_ID}"
  keep_settings:
SectionEnd
