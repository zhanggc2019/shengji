Unicode true
!define WAILS_INSTALL_SCOPE "user"
!define REQUEST_EXECUTION_LEVEL "user"
!define PRODUCT_EXECUTABLE "Shengji.exe"
!define SHENGJI_INSTALL_KEY "Software\Shengji"
!define UNINST_KEY_NAME "Shengji"
!include "wails_tools.nsh"
!include "FileFunc.nsh"
!include "MUI2.nsh"
!include "Sections.nsh"
!include "upgrade.nsh"

Name "${INFO_PRODUCTNAME}"
OutFile "${SHENGJI_INSTALLER}"
InstallDir "$LOCALAPPDATA\Programs\Shengji"
InstallDirRegKey HKCU "${SHENGJI_INSTALL_KEY}" "InstallDir"
ManifestDPIAware true
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIAddVersionKey "CompanyName" "${INFO_COMPANYNAME}"
VIAddVersionKey "ProductName" "${INFO_PRODUCTNAME}"
VIAddVersionKey "LegalCopyright" "${INFO_COPYRIGHT}"
VIAddVersionKey "FileDescription" "声记 Windows 安装程序"
VIAddVersionKey "FileVersion" "${INFO_PRODUCTVERSION}"
VIAddVersionKey "ProductVersion" "${INFO_PRODUCTVERSION}"
!define MUI_ICON "shengji.ico"
!define MUI_UNICON "shengji.ico"
!define MUI_COMPONENTSPAGE_NODESC

!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"
LangString DesktopShortcutLabel ${LANG_ENGLISH} "Create a desktop shortcut"
LangString DesktopShortcutLabel ${LANG_SIMPCHINESE} "创建桌面快捷方式"

Section "声记" SEC_APP
  SectionIn RO
  !insertmacro wails.setShellContext
  !insertmacro wails.webview2runtime
  SetOutPath "$INSTDIR"
  !insertmacro wails.files
  !ifdef SHENGJI_SHERPA
    SetOutPath "$INSTDIR\sherpa"
    File "${SHENGJI_SHERPA}\Shengji-sherpa.exe"
    File "${SHENGJI_SHERPA}\sherpa-onnx-c-api.dll"
    File "${SHENGJI_SHERPA}\onnxruntime.dll"
    File "${SHENGJI_SHERPA}\Sherpa-ONNX-LICENSE.txt"
    File "${SHENGJI_SHERPA}\ONNX-Runtime-LICENSE.txt"
    File "${SHENGJI_SHERPA}\ONNX-Runtime-ThirdPartyNotices.txt"
    SetOutPath "$INSTDIR"
  !endif
  File "LICENSE.txt"
  File /oname=Shengji-brand.ico "shengji.ico"
  CreateShortcut "$SMPROGRAMS\声记.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}" "" "$INSTDIR\Shengji-brand.ico" 0
  ; Refresh this application's shell entries without clearing other applications' icons.
  System::Call 'shell32::SHChangeNotify(i 0x2000, i 0x5, w "$INSTDIR\${PRODUCT_EXECUTABLE}", p 0)'
  System::Call 'shell32::SHChangeNotify(i 0x2000, i 0x5, w "$SMPROGRAMS\声记.lnk", p 0)'
  !insertmacro wails.writeUninstaller
  WriteRegStr HKCU "${SHENGJI_INSTALL_KEY}" "InstallDir" "$INSTDIR"
SectionEnd

Section "$(DesktopShortcutLabel)" SEC_DESKTOP_SHORTCUT
  CreateShortcut "$DESKTOP\声记.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}" "" "$INSTDIR\Shengji-brand.ico" 0
  System::Call 'shell32::SHChangeNotify(i 0x2000, i 0x5, w "$DESKTOP\声记.lnk", p 0)'
SectionEnd

Section "-Save desktop shortcut choice"
  Call FinishUpgrade
  ${If} ${SectionIsSelected} ${SEC_DESKTOP_SHORTCUT}
    WriteRegDWORD HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut" 1
  ${Else}
    ReadRegDWORD $0 HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut"
    ${If} ${Errors}
      StrCpy $0 $PreviousShortcut
      ClearErrors
    ${EndIf}
    ${If} $0 == 1
      Delete "$DESKTOP\声记.lnk"
    ${EndIf}
    WriteRegDWORD HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut" 0
  ${EndIf}
SectionEnd

Section "Uninstall"
  !insertmacro wails.setShellContext
  Delete "$SMPROGRAMS\声记.lnk"
  Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
  Delete "$INSTDIR\Shengji-brand.ico"
  Delete "$INSTDIR\LICENSE.txt"
  Delete "$INSTDIR\sherpa\Shengji-sherpa.exe"
  Delete "$INSTDIR\sherpa\sherpa-onnx-c-api.dll"
  Delete "$INSTDIR\sherpa\onnxruntime.dll"
  Delete "$INSTDIR\sherpa\Sherpa-ONNX-LICENSE.txt"
  Delete "$INSTDIR\sherpa\ONNX-Runtime-LICENSE.txt"
  Delete "$INSTDIR\sherpa\ONNX-Runtime-ThirdPartyNotices.txt"
  RMDir "$INSTDIR\sherpa"
  !insertmacro wails.deleteUninstaller
  ReadRegStr $0 HKCU "${SHENGJI_INSTALL_KEY}" "InstallDir"
  ${If} $0 == $INSTDIR
    ReadRegDWORD $1 HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut"
    ${If} $1 == 1
      Delete "$DESKTOP\声记.lnk"
    ${EndIf}
    DeleteRegValue HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut"
    DeleteRegValue HKCU "${SHENGJI_INSTALL_KEY}" "InstallDir"
  ${EndIf}
  DeleteRegKey /ifempty HKCU "${SHENGJI_INSTALL_KEY}"
  RMDir "$INSTDIR"
SectionEnd

; Restore the shortcut choice and wait for the old application during upgrades.
Function .onInit
  !insertmacro wails.checkArchitecture
  SetRegView 64
  Call ReadPreviousInstall
  ClearErrors
  ReadRegDWORD $0 HKCU "${SHENGJI_INSTALL_KEY}" "DesktopShortcut"
  ${If} ${Errors}
    StrCpy $0 $PreviousShortcut
  ${EndIf}
  ${If} $0 == 0
    !insertmacro UnselectSection ${SEC_DESKTOP_SHORTCUT}
  ${EndIf}
  ClearErrors
  ${GetParameters} $0
  ${GetOptions} "$0" "/SHENGJI_PID=" $1
  IfErrors ready
  ; Wait for the existing instance to flush the library and release the executable.
  System::Call 'kernel32::OpenProcess(i 0x00100000, i 0, i r1) p .r2'
  StrCmp $2 0 ready
  System::Call 'kernel32::WaitForSingleObject(p r2, i 30000) i .r3'
  System::Call 'kernel32::CloseHandle(p r2)'
  StrCmp $3 0 ready
  MessageBox MB_OK|MB_ICONSTOP "声记尚未退出。请从托盘退出声记后重新安装。"
  Abort
ready:
FunctionEnd

; Restart only for updates started by Shengji after the installer finishes successfully.
Function .onInstSuccess
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} "$0" "/SHENGJI_RESTART" $1
  IfErrors done
  ReadEnvStr $0 "SHENGJI_UPDATE_ARGS"
  ReadEnvStr $1 "SHENGJI_UPDATE_CWD"
  IfFileExists "$1\*.*" 0 launch
  SetOutPath "$1"
launch:
  Exec '"$INSTDIR\${PRODUCT_EXECUTABLE}" $0'
done:
FunctionEnd
