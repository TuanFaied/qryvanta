Unicode true

####
## Qryvanta's Windows installer (#86). Built by `wails3 task windows:package` and the release
## workflow; see docs/development/setup.md, "Windows installer".
##
## It installs qryvanta.exe, the parser sidecar next to it (architecture D2) and qryvanta-cli.exe,
## a Start menu entry, and optionally a desktop shortcut and the install folder on PATH. It installs
## the WebView2 runtime when it is missing. User data (settings, connections and their passwords,
## history, logs) is never touched by an install or an upgrade, and the uninstaller removes it only
## when the user asks.
##
## Defines (makensis -D...):
##   ARG_WAILS_AMD64_BINARY  path to qryvanta.exe (required)
##   QRYVANTA_BIN_DIR        folder with qryvanta-cli.exe and qryvanta-tsqlparser.exe (required)
##   WAILS_INSTALL_SCOPE     "user" (default here: no admin rights) or "machine" (all users)
##   INFO_PRODUCTVERSION     numeric version, x.y.z (default: from wails_tools.nsh)
##   QRYVANTA_VERSION        full version shown in Apps and features, e.g. 1.2.0-rc.1
##   QRYVANTA_OUTFILE        the installer's path (default: bin\qryvanta-<arch>-installer.exe)
##   QRYVANTA_SIGN           set (to 1) to sign the uninstaller and the installer with
##                           build/windows/sign.ps1, which reads the certificate from the environment
####

!ifndef WAILS_INSTALL_SCOPE
    !define WAILS_INSTALL_SCOPE "user"
!endif
!ifndef QRYVANTA_BIN_DIR
    !error "Define QRYVANTA_BIN_DIR: the folder with qryvanta-cli.exe and qryvanta-tsqlparser.exe"
!endif

## The Wails helpers: architecture check, WebView2, shell context, uninstall registration.
!include "wails_tools.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"

!ifndef QRYVANTA_VERSION
    !define QRYVANTA_VERSION "${INFO_PRODUCTVERSION}"
!endif

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${QRYVANTA_VERSION}"
VIAddVersionKey "FileVersion"     "${QRYVANTA_VERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!ifdef QRYVANTA_SIGN
    !uninstfinalize 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "${__FILEDIR__}\..\sign.ps1" "%1"' = 0
    !finalize 'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "${__FILEDIR__}\..\sign.ps1" "%1"' = 0
!endif

!include "MUI2.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_SMALLDESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT_EXECUTABLE}"
!define MUI_FINISHPAGE_RUN_TEXT "Start ${INFO_PRODUCTNAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "..\..\..\LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
UninstPage custom un.UserDataPage un.UserDataPageLeave
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Name "${INFO_PRODUCTNAME}"
!ifdef QRYVANTA_OUTFILE
    OutFile "${QRYVANTA_OUTFILE}"
!else
    OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe"
!endif
!if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
    !define UNINST_ROOT HKCU
    !define PATH_SCOPE "user"
!else
    InstallDir "$PROGRAMFILES64\${INFO_PRODUCTNAME}"
    !define UNINST_ROOT HKLM
    !define PATH_SCOPE "machine"
!endif
# An upgrade installs into the folder the previous version used.
InstallDirRegKey ${UNINST_ROOT} "${UNINST_KEY}" "InstallLocation"
ShowInstDetails show
ShowUninstDetails show


Var RemoveUserData
Var RemoveUserDataBox

# Asks to close Qryvanta (the app or the CLI) while files are replaced or removed.
!macro QRYVANTA_WAIT_FOR_CLOSE UN
Function ${UN}WaitForClose
    retry:
        nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq ${PRODUCT_EXECUTABLE}" /NH | find /I "${PRODUCT_EXECUTABLE}"'
        Pop $0
        Pop $1
        ${If} $0 == 0
            IfSilent 0 +3
                SetErrorLevel 5
                Quit
            MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "${INFO_PRODUCTNAME} is running. Close it, then choose Retry." IDRETRY retry
            Quit
        ${EndIf}
FunctionEnd
!macroend
!insertmacro QRYVANTA_WAIT_FOR_CLOSE ""
!insertmacro QRYVANTA_WAIT_FOR_CLOSE "un."

# Adds or removes the install folder on PATH (build/windows/nsis/path.ps1), and tells running
# programs the environment changed.
!macro QRYVANTA_PATH ACTION
    InitPluginsDir
    File "/oname=$PLUGINSDIR\path.ps1" "path.ps1"
    nsExec::ExecToLog 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\path.ps1" -Action ${ACTION} -Scope ${PATH_SCOPE} -Dir "$INSTDIR"'
    Pop $0
    ${If} $0 != 0
        DetailPrint "Could not update PATH (exit code $0). Add or remove $INSTDIR by hand."
    ${EndIf}
    SendMessage ${HWND_BROADCAST} ${WM_SETTINGCHANGE} 0 "STR:Environment" /TIMEOUT=5000
!macroend

Function .onInit
    !insertmacro wails.checkArchitecture
    Call WaitForClose
FunctionEnd

Section "${INFO_PRODUCTNAME} (required)" SecApp
    SectionIn RO
    !insertmacro wails.setShellContext
    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR
    !insertmacro wails.files
    File "${QRYVANTA_BIN_DIR}\qryvanta-tsqlparser.exe"
    File "${QRYVANTA_BIN_DIR}\qryvanta-cli.exe"
    File "/oname=LICENSE.txt" "..\..\..\LICENSE"

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    # Options from an earlier install that are not chosen this time are undone below, and the
    # chosen ones added again by their sections.
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"
    ReadRegDWORD $0 ${UNINST_ROOT} "${UNINST_KEY}" "AddedToPath"
    ${If} $0 == 1
        !insertmacro QRYVANTA_PATH remove
        DeleteRegValue ${UNINST_ROOT} "${UNINST_KEY}" "AddedToPath"
    ${EndIf}

    !insertmacro wails.writeUninstaller
    SetRegView 64
    WriteRegStr ${UNINST_ROOT} "${UNINST_KEY}" "DisplayVersion" "${QRYVANTA_VERSION}"
    WriteRegStr ${UNINST_ROOT} "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
    WriteRegStr ${UNINST_ROOT} "${UNINST_KEY}" "URLInfoAbout" "https://github.com/TuanFaied/qryvanta"
    WriteRegDWORD ${UNINST_ROOT} "${UNINST_KEY}" "NoModify" 1
    WriteRegDWORD ${UNINST_ROOT} "${UNINST_KEY}" "NoRepair" 1
SectionEnd

Section /o "Desktop shortcut" SecDesktop
    !insertmacro wails.setShellContext
    CreateShortcut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
SectionEnd

Section /o "Add the CLI to PATH" SecPath
    !insertmacro QRYVANTA_PATH add
    SetRegView 64
    WriteRegDWORD ${UNINST_ROOT} "${UNINST_KEY}" "AddedToPath" 1
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
    !insertmacro MUI_DESCRIPTION_TEXT ${SecApp} "The desktop app, the parser it uses to check scripts, and qryvanta-cli."
    !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "A shortcut to ${INFO_PRODUCTNAME} on the desktop."
    !insertmacro MUI_DESCRIPTION_TEXT ${SecPath} "Adds the install folder to PATH, so qryvanta-cli runs from any terminal."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

# --- Uninstaller ---

Function un.onInit
    StrCpy $RemoveUserData 0
    # Silent uninstalls keep the user's data unless asked: uninstall.exe /S /REMOVEUSERDATA
    ${GetParameters} $0
    ClearErrors
    ${GetOptions} $0 "/REMOVEUSERDATA" $1
    ${IfNot} ${Errors}
        StrCpy $RemoveUserData 1
    ${EndIf}
    Call un.WaitForClose
FunctionEnd

Function un.UserDataPage
    !insertmacro MUI_HEADER_TEXT "Your data" "Choose whether to keep your Qryvanta data."
    nsDialogs::Create 1018
    Pop $0
    ${NSD_CreateLabel} 0 0 100% 72u "${INFO_PRODUCTNAME} is removed from this computer. Your data is kept unless you choose to delete it, so a later install finds your settings and connections again.$\r$\n$\r$\nDeleting it removes, for $USERNAME only: settings, saved connections and their passwords (Windows Credential Manager), the query history with its SQL text, the logs, and the window layout. This cannot be undone."
    Pop $0
    ${NSD_CreateCheckbox} 0 80u 100% 12u "&Delete my Qryvanta data too"
    Pop $RemoveUserDataBox
    ${If} $RemoveUserData == 1
        ${NSD_Check} $RemoveUserDataBox
    ${EndIf}
    nsDialogs::Show
FunctionEnd

Function un.UserDataPageLeave
    ${NSD_GetState} $RemoveUserDataBox $RemoveUserData
    ${If} $RemoveUserData == ${BST_CHECKED}
        StrCpy $RemoveUserData 1
    ${Else}
        StrCpy $RemoveUserData 0
    ${EndIf}
FunctionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    # User data first, while qryvanta-cli.exe is still there to remove the saved passwords.
    ${If} $RemoveUserData == 1
        DetailPrint "Deleting your Qryvanta data"
        nsExec::ExecToLog '"$INSTDIR\qryvanta-cli.exe" data remove --yes'
        Pop $0
        ${If} $0 != 0
            DetailPrint "Some of your data could not be deleted (exit code $0). qryvanta-cli data paths shows where it is."
        ${EndIf}
    ${EndIf}

    SetRegView 64
    ReadRegDWORD $0 ${UNINST_ROOT} "${UNINST_KEY}" "AddedToPath"
    ${If} $0 == 1
        !insertmacro QRYVANTA_PATH remove
    ${EndIf}

    # Only the files the installer put there: the folder may have been chosen by the user.
    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\qryvanta-tsqlparser.exe"
    Delete "$INSTDIR\qryvanta-cli.exe"
    Delete "$INSTDIR\LICENSE.txt"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.deleteUninstaller
    RMDir $INSTDIR
SectionEnd
