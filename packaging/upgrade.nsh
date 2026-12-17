; These keys are read only to match an existing installation of 声记.
!define PREVIOUS_INSTALL_KEY "Software\OddMeta\Shengji"
!define PREVIOUS_UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\OddMeta声记"
Var PreviousDir
Var PreviousShortcut

; ReadPreviousInstall keeps an existing user's directory and shortcut choice on an in-place upgrade.
Function ReadPreviousInstall
  StrCpy $PreviousShortcut -1
  StrCpy $PreviousDir ""
  ReadRegStr $0 HKCU "${SHENGJI_INSTALL_KEY}" "InstallDir"
  StrCmp $0 "" 0 done
  ClearErrors
  ReadRegStr $0 HKCU "${PREVIOUS_INSTALL_KEY}" "InstallDir"
  StrCmp $0 "" done
  IfFileExists "$0\${PRODUCT_EXECUTABLE}" 0 done
  ReadRegStr $1 HKCU "${PREVIOUS_UNINSTALL_KEY}" "DisplayIcon"
  StrCmp $1 "$0\${PRODUCT_EXECUTABLE}" 0 done
  ReadRegStr $1 HKCU "${PREVIOUS_UNINSTALL_KEY}" "UninstallString"
  StrCmp $1 '$\"$0\uninstall.exe$\"' 0 done
  StrCpy $PreviousDir $0
  ; Silent self-updates pass their exact target via /D. Keep an explicit target.
  IfSilent keepTarget
  StrCmp $INSTDIR "$LOCALAPPDATA\Programs\Shengji" 0 keepTarget
  StrCpy $INSTDIR $PreviousDir
keepTarget:
  StrCmp $PreviousDir $INSTDIR 0 done
  ReadRegDWORD $1 HKCU "${PREVIOUS_INSTALL_KEY}" "DesktopShortcut"
  IfErrors done
  StrCpy $PreviousShortcut $1
done:
  ClearErrors
FunctionEnd

; FinishUpgrade removes superseded entries only after the matching program has been replaced.
Function FinishUpgrade
  StrCmp $PreviousDir "" done
  StrCmp $PreviousDir $INSTDIR 0 done
  DeleteRegKey HKCU "${PREVIOUS_UNINSTALL_KEY}"
  DeleteRegValue HKCU "${PREVIOUS_INSTALL_KEY}" "InstallDir"
  DeleteRegValue HKCU "${PREVIOUS_INSTALL_KEY}" "DesktopShortcut"
  DeleteRegKey /ifempty HKCU "${PREVIOUS_INSTALL_KEY}"
  Delete "$INSTDIR\sherpa\OddMinutes-sherpa.exe"
done:
  ClearErrors
FunctionEnd
