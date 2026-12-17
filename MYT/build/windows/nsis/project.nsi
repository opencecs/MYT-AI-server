Unicode true

!include "wails_tools.nsh"
!include "WordFunc.nsh"

# WebView2 最低版本基线（与 Go 侧 miscsvc.MinWebviewVersion 保持一致：Tailwind v4 要求 Chromium ≥111）
!define WEBVIEW2_MIN_VERSION "111.0.0.0"
!define WEBVIEW2_OFFLINE_INSTALLER "MicrosoftEdgeWebView2RuntimeInstallerX64.exe"

# LZMA 压缩（不用 /SOLID，便于对自带高压缩的 ~170MB WebView2 离线包单独关闭二次压缩，大幅缩短打包与解压耗时）
SetCompressor lzma

# 签名工具修改 EXE 后 NSIS 内嵌 CRC 会失效，改用 Authenticode 签名保证完整性
CRCCheck off

VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} 安装程序"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

ManifestDPIAware true

!include "MUI.nsh"

# 签名卸载程序（由 package.sh 传入参数）
!ifdef SIGNTOOL_WIN
  !uninstfinalize '"${SIGNTOOL_WIN}" sign -a ${API_KEY} -s ${SIGN_SERVER} -t ${CERT_SHA1} --fd sha256 --tr ${TIMESTAMP} --td sha256 "%1"'
!endif

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_ABORTWARNING

# 欢迎页标题和描述
!define MUI_WELCOMEPAGE_TITLE "欢迎使用 ${INFO_PRODUCTNAME} 安装向导"
!define MUI_WELCOMEPAGE_TEXT "此向导将引导您完成 ${INFO_PRODUCTNAME} 的安装。\r\n\r\n建议在安装前关闭所有其他应用程序。\r\n\r\n点击「下一步」继续。"

# 安装完成页
!define MUI_FINISHPAGE_TITLE "${INFO_PRODUCTNAME} 安装完成"
!define MUI_FINISHPAGE_TEXT "${INFO_PRODUCTNAME} 已成功安装到您的计算机。\r\n\r\n点击「完成」退出安装向导。"
!define MUI_FINISHPAGE_LINK "访问魔云腾官网：www.opencecs.com"
!define MUI_FINISHPAGE_LINK_LOCATION "https://www.opencecs.com"
!define MUI_FINISHPAGE_LINK_COLOR "0x0066CC"

# 目录选择页
!define MUI_DIRECTORYPAGE_TEXT_TOP "选择 ${INFO_PRODUCTNAME} 的安装目录，点击「安装」开始。"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

# 卸载页面
!define MUI_UNFINISHPAGE_TEXT "${INFO_PRODUCTNAME} 已从您的计算机卸载。"
!insertmacro MUI_UNPAGE_INSTFILES

# 使用简体中文语言包
!insertmacro MUI_LANGUAGE "SimpChinese"

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe"
InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
ShowInstDetails show

# 检测 myt.exe 是否正在运行，如果在运行则提示并中止
!macro CheckRunning action
    nsExec::ExecToStack `tasklist /FI "IMAGENAME eq myt.exe" /NH`
    Pop $0
    Pop $1
    StrCmp $0 "0" 0 _crDone
    StrCpy $2 "myt.exe"
    StrLen $3 $2
    StrCpy $4 0
    _crLoop:
      StrCpy $5 $1 $3 $4
      StrCmp $5 $2 _crFound
      IntOp $4 $4 + 1
      StrCmp $4 200 _crDone _crLoop
    _crFound:
      MessageBox MB_OK|MB_ICONSTOP "程序正在运行，请先关闭 魔云腾-AI 再${action}。" /SD IDOK
      Abort
    _crDone:
!macroend

# 离线检测并安装/升级 WebView2 Runtime（缺失或低于 WEBVIEW2_MIN_VERSION 时静默安装）
!macro myt.ensureWebview2Offline
    SetRegView 64
    ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
    ${If} $0 != ""
        ${VersionCompare} "$0" "${WEBVIEW2_MIN_VERSION}" $R0
        ${If} $R0 != 2
            DetailPrint "已检测到 WebView2 Runtime ($0)，满足运行要求"
            Goto _wvDone
        ${EndIf}
        DetailPrint "检测到旧版 WebView2 Runtime ($0 < ${WEBVIEW2_MIN_VERSION})，准备离线升级..."
    ${Else}
        DetailPrint "未检测到系统级 WebView2 Runtime，准备离线安装..."
    ${EndIf}

    SetDetailsPrint both
    DetailPrint "正在离线安装 WebView2 运行环境（约 10~30 秒），请稍候..."
    SetDetailsPrint listonly

    InitPluginsDir
    CreateDirectory "$PLUGINSDIR\webview2"
    SetOutPath "$PLUGINSDIR\webview2"
    SetCompress off
    File "${WEBVIEW2_OFFLINE_INSTALLER}"
    SetCompress auto

    ExecWait '"$PLUGINSDIR\webview2\${WEBVIEW2_OFFLINE_INSTALLER}" /silent /install' $R1
    RMDir /r "$PLUGINSDIR\webview2"

    SetDetailsPrint both
    ${If} $R1 == 0
    ${OrIf} $R1 == 3010
        DetailPrint "WebView2 运行环境离线安装完成 (退出码: $R1)"
    ${Else}
        # 复查注册表：部分情况下（如系统已有更高通道版本）安装器可能返回非零码但实际已满足要求
        ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
        ${If} $0 != ""
            ${VersionCompare} "$0" "${WEBVIEW2_MIN_VERSION}" $R0
            ${If} $R0 != 2
                DetailPrint "复查 WebView2 Runtime ($0) 已满足运行要求"
                Goto _wvDone
            ${EndIf}
        ${EndIf}
        DetailPrint "WebView2 离线安装返回异常退出码: $R1"
        MessageBox MB_OK|MB_ICONEXCLAMATION "WebView2 运行环境离线安装失败（退出码：$R1）。$\r$\n$\r$\n安装将继续完成，若启动客户端异常请以管理员身份重试或联系技术支持。" /SD IDOK
    ${EndIf}
    _wvDone:
!macroend

Function .onInit
   !insertmacro wails.checkArchitecture
   !insertmacro CheckRunning "安装"
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro myt.ensureWebview2Offline

    SetOutPath $INSTDIR

    !insertmacro wails.files

    # 给安装目录赋予 Users 组完全控制权限
    ExecWait 'icacls "$INSTDIR" /grant Users:(OI)(CI)F /T /Q'

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.associateFiles
    !insertmacro wails.associateCustomProtocols

    !insertmacro wails.writeUninstaller
SectionEnd

Function un.onInit
    !insertmacro CheckRunning "卸载"
FunctionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateFiles
    !insertmacro wails.unassociateCustomProtocols

    RMDir /r "$INSTDIR\*.*"

    !insertmacro wails.deleteUninstaller

    Delete /REBOOTOK "$INSTDIR\uninstall.exe"
    RMDir /REBOOTOK "$INSTDIR"
SectionEnd
