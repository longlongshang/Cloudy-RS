Unicode true
RequestExecutionLevel user
Name "Cloudy-RS"
OutFile "${SETUP}"
Icon "..\resources\windows\cloudy.ico"
UninstallIcon "..\resources\windows\cloudy.ico"
InstallDir "$LOCALAPPDATA\Programs\Cloudy-RS"
SetCompressor /SOLID lzma
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Cloudy-RS"
VIAddVersionKey "FileDescription" "Cloudy-RS Setup"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "See LICENSE (AGPL-3.0)"
!define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Cloudy-RS-Native"
Page license
LicenseData "${STAGE}\LICENSE"
Page instfiles
UninstPage uninstConfirm
UninstPage instfiles

Section
  SetOutPath "$INSTDIR"
  File "${STAGE}\cloudy-desktop.exe"
  File "${STAGE}\cloudy-playback.exe"
  File "${STAGE}\icon.png"
  File "${STAGE}\LICENSE"
  SetOutPath "$INSTDIR\fonts"
  File "${STAGE}\fonts\*"
  SetOutPath "$INSTDIR"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Cloudy-RS.lnk" "$INSTDIR\cloudy-desktop.exe"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "Cloudy-RS"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "DisplayIcon" "$INSTDIR\cloudy-desktop.exe"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
SectionEnd

Section "Uninstall"
  Delete "$SMPROGRAMS\Cloudy-RS.lnk"
  Delete "$INSTDIR\cloudy-desktop.exe"
  Delete "$INSTDIR\cloudy-playback.exe"
  Delete "$INSTDIR\icon.png"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\fonts\LXGWWenKai-Medium.ttf"
  Delete "$INSTDIR\fonts\LXGWWenKai-Regular.ttf"
  Delete "$INSTDIR\fonts\OFL.txt"
  RMDir "$INSTDIR\fonts"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${REGKEY}"
SectionEnd
