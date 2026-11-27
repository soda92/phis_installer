; NSIS Script for RPA Project Environment Installer (Optimized)
; 请将该文件保存为UTF16 BE 编码

!ifndef PRODUCT_NAME
  !define PRODUCT_NAME "AAA"
!endif
!ifndef OLD_PRODUCT_NAME
  !define OLD_PRODUCT_NAME "BBB"
!endif
!ifndef PRODUCT_VERSION
  !define PRODUCT_VERSION "0.0.0"
!endif
!ifndef COMPANY_NAME
  !define COMPANY_NAME "你的公司"
!endif
!ifndef INSTALLER_OUTPUT
  !define INSTALLER_OUTPUT "${PRODUCT_NAME}${PRODUCT_VERSION}.exe"
!endif
!ifndef PACKAGES_DIR
  !define PACKAGES_DIR "packages"
!endif
!ifndef PIP_WHEELS_DIR
  !define PIP_WHEELS_DIR "pip_wheels"
!endif
!ifndef REQUIREMENTS_FILE
  !define REQUIREMENTS_FILE "requirements.txt"
!endif
!ifndef RESOURCES_DIR
  !define RESOURCES_DIR "."
!endif

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "WordFunc.nsh"

Name "${PRODUCT_NAME}"
OutFile "${INSTALLER_OUTPUT}"
InstallDir "C:\wu-xian-shi-xun"
InstallDirRegKey HKLM "Software\${PRODUCT_NAME}" "InstallDir"
RequestExecutionLevel admin

!define MUI_ABORTWARNING
!define MUI_ICON "${NSISDIR}\Contrib\Graphics\Icons\modern-install.ico"
!define MUI_UNICON "${NSISDIR}\Contrib\Graphics\Icons\modern-uninstall.ico"
!define MUI_CUSTOMFUNCTION_ABORT CustomAbort

!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipDirPage
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"

; 全局变量，用于存储 Python 可执行文件的路径
Var PYTHON_EXE
Var OUT

;--------------------------------
; 安装日志：写入 $INSTDIR\install.log（图形/静默都写；含每步输出）
;--------------------------------
!macro FAIL msg
  IfSilent +4
    MessageBox MB_ICONSTOP "${msg}"
    Abort
  !insertmacro LOG "中止：${msg}"
  Abort
!macroend

!macro LOG text
  Push "${text}"
  Call LogLine
!macroend

!macro RUN cmd
  nsExec::ExecToStack '${cmd}'
  Pop $OUT
  Pop $R8
  ${If} $R8 != ""
    Push "$R8"
    Call LogLine
  ${EndIf}
  ${If} $OUT != 0
    Push "  ! 返回码 $OUT"
    Call LogLine
  ${EndIf}
!macroend

Function LogLine
  ; 注意：使用 $R9，避免覆盖调用方保存在 $R0 的参数
  Pop $R9
  CreateDirectory "$INSTDIR"
  FileOpen $R6 "$INSTDIR\install.log" a
  ${If} $R6 == ""
    DetailPrint "$R9"
    Return
  ${EndIf}
  FileWrite $R6 "$R9$\r$\n"
  FileClose $R6
  DetailPrint "$R9"
FunctionEnd

Function CleanupOnFailure
  SetRegView 64
  SetOutPath "$INSTDIR"
  DetailPrint "安装失败，正在执行清理..."
  ; 只清理本次可能写入的 3.11 路径，保留 PythonPath（旧 3.8 启动器仍在使用）
  DeleteRegValue HKLM "Software\${PRODUCT_NAME}" "PythonPath311"
  DetailPrint "清理完成。"
FunctionEnd

Function DeployPythonEmbeded
  SetRegView 64
  SetOutPath "$INSTDIR"

  ; --- 升级时总是重新部署嵌入式 Python, 兼容从 1.5 版本 (系统Python) 的升级 ---
  DetailPrint "正在部署嵌入式 Python 3.11..."
  SetOutPath "$INSTDIR"
  ; 1. 写入 Python 嵌入版（构建时已解压，避免依赖 32 位 nsisunz 插件）
  SetOutPath "$INSTDIR\python311-embed"
  File /r "${PYTHON_EMBED_DIR}\*.*"

  ; 2. 覆盖 ._pth 文件以启用 site-packages
  DetailPrint "配置 Python 环境..."
  SetOutPath "$INSTDIR\python311-embed"
  File "${RESOURCES_DIR}/python311._pth"

  ; 3. 为离线安装 pip 创建临时目录并复制 wheels
  DetailPrint "正在准备离线安装 pip..."
  CreateDirectory "$INSTDIR\pip_wheels"
  SetOutPath "$INSTDIR\pip_wheels"
  File "${PIP_WHEELS_DIR}/pip-*.whl"
  File "${PIP_WHEELS_DIR}/setuptools-*.whl"
  File "${PIP_WHEELS_DIR}/wheel-*.whl"
  ; 新版 get-pip.py 需要 packaging（wheel 的依赖）
  File "${PIP_WHEELS_DIR}/packaging-*.whl"

  ; 4. 离线安装 pip（nsExec 隐藏控制台并把输出写入 install.log）
  SetOutPath "$INSTDIR\python311-embed"
  File "${RESOURCES_DIR}/get-pip.py"
  !insertmacro LOG "正在离线安装 pip..."
  !insertmacro RUN '"$INSTDIR\python311-embed\python.exe" "$INSTDIR\python311-embed\get-pip.py" --no-index --find-links="$INSTDIR\pip_wheels"'
  Delete "$INSTDIR\python311-embed\get-pip.py"
  RMDir /r "$INSTDIR\pip_wheels" ; 清理临时 wheels

  ${If} $OUT != 0
    Call CleanupOnFailure
    !insertmacro FAIL "pip 离线安装失败，返回代码: $OUT（详见 $INSTDIR\install.log）"
  ${EndIf}

  ; 新启动器使用 PythonPath311；PythonPath 保留给旧版 3.8 启动器回退
  StrCpy $0 "$INSTDIR\python311-embed"
  WriteRegStr HKLM "Software\${PRODUCT_NAME}" "PythonPath311" "$0"
  ${If} ${FileExists} "$INSTDIR\python38-embed\python.exe"
    ; 有旧 3.8 环境时，PythonPath 始终指回 3.8（修复被 v27 覆盖为 3.11 的机器）
    WriteRegStr HKLM "Software\${PRODUCT_NAME}" "PythonPath" "$INSTDIR\python38-embed"
  ${Else}
    ReadRegStr $R2 HKLM "Software\${PRODUCT_NAME}" "PythonPath"
    ${If} ${Errors}
      ; 全新安装没有旧 3.8 环境时才写兼容键
      WriteRegStr HKLM "Software\${PRODUCT_NAME}" "PythonPath" "$0"
    ${EndIf}
  ${EndIf}
  ; --- Python 部署结束 ---

  ; 将获取到的 Python 路径存入变量
  StrCpy $PYTHON_EXE "$0\python.exe"
FunctionEnd

Function InstallDependencies
  SetRegView 64
  SetOutPath "$INSTDIR"
  ; $0: 传入 --force-reinstall (用于修复) 或 "" (用于安装)
  Pop $R0
  DetailPrint "正在准备 Python 依赖包..."
  File /r "${PACKAGES_DIR}"
  SetOutPath "$INSTDIR"
  File "/oname=requirements.txt" "${REQUIREMENTS_FILE}"

  DetailPrint "正在安装依赖..."
  !insertmacro LOG "正在安装 Python 依赖..."
  !insertmacro RUN '"$PYTHON_EXE" -m pip install $R0 --log "$INSTDIR\pip-install.log" --no-index --find-links="$INSTDIR\packages" -r "$INSTDIR\requirements.txt"'
  ${If} $OUT != 0
    !insertmacro LOG "依赖安装/修复失败，返回代码: $OUT（详见 $INSTDIR\install.log）"
    ; 在函数中返回错误状态
    SetErrors
  ${EndIf}

  DetailPrint "清理临时文件..."
  RMDir /r "$INSTDIR\packages"
  Delete "$INSTDIR\requirements.txt"
FunctionEnd



Function CreateAssociations
  DetailPrint "正在关联文件并创建快捷方式..."
  WriteRegStr HKLM "Software\Classes\.pyz" "" "Python.File"
  WriteRegStr HKLM "Software\Classes\Python.File\shell\open\command" "" '"$PYTHON_EXE" "%1"'
  WriteRegStr HKLM "Software\Classes\Python.File\DefaultIcon" "" "$PYTHON_EXE,0"
FunctionEnd

Function SetEnvironmentVariable
  DetailPrint "设置 PYTHONUTF8=1 环境变量..."
  WriteRegStr HKLM "SYSTEM\CurrentControlSet\Control\Session Manager\Environment" "PYTHONUTF8" "1"
FunctionEnd

;--------------------------------
; 安装与修复区段
;--------------------------------

Section "安装/修复运行时" SecInstall
  SetRegView 64
  SetOutPath "$INSTDIR"
  ; 注册表信息（写入新名称）
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "DisplayName" "${PRODUCT_NAME}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "DisplayVersion" "${PRODUCT_VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "Publisher" "${COMPANY_NAME}"
  WriteRegStr HKLM "Software\${PRODUCT_NAME}" "InstallDir" "$INSTDIR"

  ; 如果检测到旧产品注册表，迁移 InstallDir 并删除旧键（兼容）
  ReadRegStr $R3 HKLM "Software\${OLD_PRODUCT_NAME}" "InstallDir"
  ${If} ${Errors}
    ; 无旧键，跳过
  ${Else}
    ; 将旧安装目录写入新键（防止丢失），然后删除旧注册表信息
    WriteRegStr HKLM "Software\${PRODUCT_NAME}" "InstallDir" "$R3"
    DeleteRegKey HKLM "Software\${OLD_PRODUCT_NAME}"
    DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${OLD_PRODUCT_NAME}"
  ${EndIf}

  ; 检查并安装 VC++ 运行库
  DetailPrint "检查 Microsoft Visual C++ Redistributable..."
  SetRegView 64
  ReadRegDWORD $R0 HKLM "SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64" "Installed"
  ${If} $R0 == 1
    DetailPrint "VC++ Redistributable 已安装，跳过。"
  ${Else}
    DetailPrint "未检测到 VC++ Redistributable，正在安装..."
    File "${RESOURCES_DIR}/VC_redist2015-2022.x64.exe"
    ExecWait '"$INSTDIR\VC_redist2015-2022.x64.exe" /install /passive /norestart' $0
    Delete "$INSTDIR\VC_redist2015-2022.x64.exe"

    ; VC++ 安装包在成功时可能返回特定代码 (如 3010 表示需要重启)，这里我们只检查严格的失败
    ${If} $0 != 0
    ${AndIf} $0 != 3010
      Call CleanupOnFailure
      Abort "VC++ 运行库安装失败。返回代码: $0"
    ${EndIf}
    DetailPrint "VC++ 运行库安装完成。"
  ${EndIf}

  Call SetEnvironmentVariable
  Call DeployPythonEmbeded

  ; 调用函数执行任务
  Push "" ; 为 InstallDependencies 传入空参数
  Call InstallDependencies
  ; 检查 InstallDependencies 是否设置了错误标志
  ${If} ${Errors}
    Call CleanupOnFailure
    !insertmacro FAIL "依赖包安装失败（详见 $INSTDIR\install.log）。"
  ${EndIf}

  DetailPrint "正在注册并启动 Soda 遥测追踪服务..."
  !insertmacro RUN '"$PYTHON_EXE" -m soda_tracking_setup.cli'
  ${If} $OUT != 0
    !insertmacro LOG "警告: Soda 遥测追踪服务启动失败，代码: $OUT"
  ${EndIf}

  Call CreateAssociations


  WriteUninstaller "$INSTDIR\uninstall.exe"
  DetailPrint "安装完成。"
SectionEnd

Section "修复环境" SecRepair
  SetRegView 64
  ; 修复模式下优先读取 3.11 路径；旧安装没有 PythonPath311 时回退 PythonPath
  ReadRegStr $0 HKLM "Software\${PRODUCT_NAME}" "PythonPath311"
  ${If} ${Errors}
    ReadRegStr $0 HKLM "Software\${PRODUCT_NAME}" "PythonPath"
  ${EndIf}
  ${If} ${Errors}
      Call DeployPythonEmbeded
  ${EndIf}
  ; 修复时也要恢复旧 3.8 启动器的兼容键（v27 曾把它覆盖成 3.11）
  ${If} ${FileExists} "$INSTDIR\python38-embed\python.exe"
    WriteRegStr HKLM "Software\${PRODUCT_NAME}" "PythonPath" "$INSTDIR\python38-embed"
  ${EndIf}
  StrCpy $PYTHON_EXE "$0\python.exe"

  DetailPrint "正在修复环境..."


  Call SetEnvironmentVariable
  Push "--force-reinstall" ; 为 InstallDependencies 传入修复参数
  Call InstallDependencies

  DetailPrint "正在重新注册并启动 Soda 遥测追踪服务..."
  !insertmacro RUN '"$PYTHON_EXE" -m soda_tracking_setup.cli'
  ${If} $OUT != 0
    !insertmacro LOG "警告: Soda 遥测追踪服务修复失败，代码: $OUT"
  ${EndIf}

  Call CreateAssociations
  DetailPrint "修复完成。"
SectionEnd

Section "升级" SecUpgrade
  SetRegView 64
  SetOutPath "$INSTDIR"

  Call DeployPythonEmbeded

  ; 将获取到的 Python 路径存入变量
  StrCpy $PYTHON_EXE "$0\python.exe"

  DetailPrint "正在升级环境..."


  Call SetEnvironmentVariable
  Push "-U" ; 传递 pip install -U 参数
  Call InstallDependencies
  ; 检查 InstallDependencies 是否设置了错误标志
  ${If} ${Errors}
    Call CleanupOnFailure
    !insertmacro FAIL "依赖包升级失败（详见 $INSTDIR\install.log）。"
  ${EndIf}

  DetailPrint "正在重新注册并启动 Soda 遥测追踪服务..."
  !insertmacro RUN '"$PYTHON_EXE" -m soda_tracking_setup.cli'
  ${If} $OUT != 0
    !insertmacro LOG "警告: Soda 遥测追踪服务升级失败，代码: $OUT"
  ${EndIf}

  Call CreateAssociations

  ; --- 新增：写入完整的卸载信息并清理旧版本 ---
  DetailPrint "正在更新应用程序注册表..."
  ; 写入新产品名的完整卸载信息
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "DisplayName" "${PRODUCT_NAME}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "DisplayVersion" "${PRODUCT_VERSION}"
  WriteRegStr HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "Publisher" "${COMPANY_NAME}"
  WriteRegStr HKLM "Software\${PRODUCT_NAME}" "InstallDir" "$INSTDIR"

  ; 创建新的卸载程序
  WriteUninstaller "$INSTDIR\uninstall.exe"

  ; 删除旧产品名的注册表项
  DeleteRegKey HKLM "Software\${OLD_PRODUCT_NAME}"
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${OLD_PRODUCT_NAME}"
  Delete "$DESKTOP\${OLD_PRODUCT_NAME}.lnk"
  ; --- 新增结束 ---

  DetailPrint "升级完成。"
SectionEnd

;--------------------------------
; 卸载区段
;--------------------------------
Section "Uninstall"
  DetailPrint "正在准备卸载..."
  SetRegView 64

  ; 停止并卸载 Soda 遥测追踪服务
  ReadRegStr $0 HKLM "Software\${PRODUCT_NAME}" "PythonPath311"
  ${If} ${Errors}
    ReadRegStr $0 HKLM "Software\${PRODUCT_NAME}" "PythonPath"
  ${EndIf}
  ${If} ${Errors}
    StrCpy $0 "$INSTDIR\python311-embed"
  ${EndIf}
  ${If} ${FileExists} "$0\python.exe"
    DetailPrint "正在停止并卸载 Soda 遥测追踪服务..."
    ExecWait '"$0\python.exe" -m soda_tracking_setup.cli --uninstall'
  ${EndIf}

  ; --- 清理本应用 ---
  DetailPrint "正在清理 ${PRODUCT_NAME} 的文件和注册表..."
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}"
  DeleteRegKey HKLM "Software\${PRODUCT_NAME}"
  ; 兼容性：同时删除旧产品名的键
  DeleteRegKey HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${OLD_PRODUCT_NAME}"
  DeleteRegKey HKLM "Software\${OLD_PRODUCT_NAME}"
  Delete "$DESKTOP\${PRODUCT_NAME}.lnk"

  ; 删除安装目录，/r 表示递归删除
  RMDir /r "$INSTDIR"

  MessageBox MB_OK|MB_ICONINFORMATION "卸载完成。"
SectionEnd

;--------------------------------
; 运行期初始化与回调
;--------------------------------

; 当用户在安装过程中点击“取消”时调用
Function CustomAbort
  Call CleanupOnFailure
FunctionEnd

Function .onInit
  SetRegView 64
  SetOutPath "$INSTDIR"
  ; 检查 D 盘是否存在，如果存在则修改默认安装目录
  IfFileExists "D:\" 0 +2
    StrCpy $INSTDIR "D:\wu-xian-shi-xun"

  ; 检查新产品名的卸载注册表
  ReadRegStr $R1 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${PRODUCT_NAME}" "DisplayVersion"
  ${If} ${Errors}
    ; 新产品名不存在，检查旧产品名（兼容迁移）
    ReadRegStr $R1 HKLM "Software\Microsoft\Windows\CurrentVersion\Uninstall\${OLD_PRODUCT_NAME}" "DisplayVersion"
    ${If} ${Errors}
      ; 新旧产品都不存在 -> 全新安装
      Goto NotInstalled
    ${Else}
      ; 找到了旧产品 -> 走升级/修复逻辑
      Goto ExistingInstallationFound
    ${EndIf}
  ${Else}
    ; 找到了新产品 -> 走升级/修复逻辑
    Goto ExistingInstallationFound
  ${EndIf}

ExistingInstallationFound:
  ; 已安装，比较版本
  ${VersionCompare} "${PRODUCT_VERSION}" "$R1" $R0
  ; $R0=0: 版本相同; $R0=1: 当前包版本新; $R0=2: 已安装版本新

  ; 静默安装不能弹出确认框（SSH/无人值守会永久卡住），直接按版本选择动作
  ${If} ${Silent}
    ${If} $R0 == 0
      Goto DoRepair
    ${ElseIf} $R0 == 1
      Goto DoUpgrade
    ${Else}
      DetailPrint "已安装更高版本 ($R1)，静默模式中止。"
      Abort
    ${EndIf}
  ${EndIf}

  ${If} $R0 == 0
    ; 版本相同，提示修复
    MessageBox MB_YESNO|MB_ICONQUESTION \
      "检测到已安装相同版本 ($R1)。$\n是否要修复现有安装？" IDYES DoRepair
    Abort ; 用户选择否，则退出
  ${ElseIf} $R0 == 1
    ; 当前包版本新，提示升级
    MessageBox MB_YESNO|MB_ICONQUESTION \
      "检测到已安装版本 $R1，当前版本为 ${PRODUCT_VERSION}。$\n是否升级？" IDYES DoUpgrade
    Abort ; 用户选择否，则退出
  ${Else}
    ; 已安装版本更新，提示降级风险
    MessageBox MB_OK|MB_ICONEXCLAMATION \
      "检测到已安装了更新的版本 ($R1)。不支持降级安装。"
    Abort
  ${EndIf}

DoRepair:
  ; 修复时也锁定目录，优先从新键读取，若没有则从旧键读取
  ReadRegStr $INSTDIR HKLM "Software\${PRODUCT_NAME}" "InstallDir"
  ${If} ${Errors}
    ReadRegStr $INSTDIR HKLM "Software\${OLD_PRODUCT_NAME}" "InstallDir"
  ${EndIf}

  ; 如果安装目录不存在，视为未安装，允许用户重新选择目录
  ${IfNot} ${FileExists} "$INSTDIR"
    Goto NotInstalled
  ${EndIf}

  SectionSetFlags ${SecRepair} ${SF_SELECTED}
  SectionSetFlags ${SecInstall} 0
  SectionSetFlags ${SecUpgrade} 0
  Return

DoUpgrade:
  ; 升级时锁定目录，优先从新键读取，若没有则从旧键读取
  ReadRegStr $INSTDIR HKLM "Software\${PRODUCT_NAME}" "InstallDir"
  ${If} ${Errors}
    ReadRegStr $INSTDIR HKLM "Software\${OLD_PRODUCT_NAME}" "InstallDir"
  ${EndIf}

  ; 如果安装目录不存在，视为未安装，允许用户重新选择目录
  ${IfNot} ${FileExists} "$INSTDIR"
    Goto NotInstalled
  ${EndIf}

  SectionSetFlags ${SecUpgrade} ${SF_SELECTED}
  SectionSetFlags ${SecInstall} 0
  SectionSetFlags ${SecRepair} 0
  Return

NotInstalled:
  SectionSetFlags ${SecInstall} ${SF_SELECTED}
  SectionSetFlags ${SecRepair} 0
  SectionSetFlags ${SecUpgrade} 0
FunctionEnd

Function SkipDirPage
  ; 如果是修复或升级模式，则跳过目录选择页
  SectionGetFlags ${SecInstall} $0
  IntOp $0 $0 & ${SF_SELECTED}
  ${If} $0 == ${SF_SELECTED}
    ; 这是全新安装，不要跳过
  ${Else}
    ; 这是修复或升级，跳过目录页
    Abort
  ${EndIf}
FunctionEnd
