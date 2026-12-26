; Установщик «Кузни» для Windows. Ни о чём не спрашивает и прав администратора
; не требует: ставит программу в профиль пользователя, создаёт ярлыки на рабочем
; столе и в меню «Пуск» и открывает окно. Собирает его cmd/release.
;
; Тихая установка: Kuznya-Setup.exe /S

Unicode true
!define KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Kuznya"
!define RUN "Software\Microsoft\Windows\CurrentVersion\Run"
!define APPROVED "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run"

!include LogicLib.nsh
!include WinVer.nsh
!include x64.nsh
!include FileFunc.nsh

Name "Кузня"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Kuznya"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ManifestDPIAware true
ManifestSupportedOS all
Icon "${FILES}\kuznya.ico"
UninstallIcon "${FILES}\kuznya.ico"
BrandingText "Кузня ${VERSION}"
AutoCloseWindow true
ShowInstDetails nevershow
ShowUninstDetails nevershow

LoadLanguageFile "${NSISDIR}\Contrib\Language files\Russian.nlf"
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=1049 "ProductName" "Кузня"
VIAddVersionKey /LANG=1049 "FileDescription" "Установка «Кузни»"
VIAddVersionKey /LANG=1049 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "LegalCopyright" "lumosoul"

Page instfiles
UninstPage instfiles

; Запущенную программу Windows не даёт ни заменить, ни удалить. Вместе с ней
; закрывается и её окно: это отдельная копия браузера.
!macro CloseRunning
	nsExec::Exec 'taskkill /F /T /IM Kuznya.exe'
	Pop $0
	nsExec::Exec 'taskkill /F /IM kuznya-cli.exe'
	Pop $0
	${If} ${FileExists} "$INSTDIR\Kuznya.exe"
		Sleep 500
	${EndIf}
!macroend

Function .onInit
	${IfNot} ${AtLeastWin10}
	${OrIfNot} ${RunningX64} ; верно и для Windows на ARM
		MessageBox MB_ICONSTOP "«Кузне» нужна 64-разрядная Windows 10 или новее." /SD IDOK
		SetErrorLevel 2
		Quit
	${EndIf}
FunctionEnd

Section
	!insertmacro CloseRunning
	SetOutPath "$INSTDIR"
	ClearErrors
	${If} ${IsNativeARM64}
		File "${FILES}\arm64\Kuznya.exe"
		File "${FILES}\arm64\kuznya-cli.exe"
	${Else}
		File "${FILES}\amd64\Kuznya.exe"
		File "${FILES}\amd64\kuznya-cli.exe"
	${EndIf}
	File "${FILES}\ЛИЦЕНЗИИ.txt"
	${If} ${Errors}
		MessageBox MB_ICONSTOP "Не удалось записать программу в папку $INSTDIR. Закройте «Кузню» и запустите установку ещё раз." /SD IDOK
		SetErrorLevel 3
		Quit
	${EndIf}
	WriteUninstaller "$INSTDIR\uninstall.exe"

	CreateShortcut "$SMPROGRAMS\Кузня.lnk" "$INSTDIR\Kuznya.exe" "" "" 0 SW_SHOWNORMAL "" "Редкость, класс и состояние деталей компьютера"
	CreateShortcut "$DESKTOP\Кузня.lnk" "$INSTDIR\Kuznya.exe" "" "" 0 SW_SHOWNORMAL "" "Редкость, класс и состояние деталей компьютера"

	WriteRegStr HKCU "${KEY}" "DisplayName" "Кузня"
	WriteRegStr HKCU "${KEY}" "DisplayVersion" "${VERSION}"
	WriteRegStr HKCU "${KEY}" "DisplayIcon" "$INSTDIR\Kuznya.exe"
	WriteRegStr HKCU "${KEY}" "Publisher" "lumosoul"
	WriteRegStr HKCU "${KEY}" "URLInfoAbout" "https://github.com/lumosoul/kuznya"
	WriteRegStr HKCU "${KEY}" "InstallLocation" "$INSTDIR"
	WriteRegStr HKCU "${KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
	WriteRegStr HKCU "${KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
	WriteRegDWORD HKCU "${KEY}" "NoModify" 1
	WriteRegDWORD HKCU "${KEY}" "NoRepair" 1
	${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
	WriteRegDWORD HKCU "${KEY}" "EstimatedSize" $0
SectionEnd

Function .onInstSuccess
	; Сбор статистики в фоне, если он был включён, продолжает новая версия.
	ReadRegStr $0 HKCU "${RUN}" "KuznyaCollect"
	${If} $0 != ""
		Exec $0
	${EndIf}
	${IfNot} ${Silent}
		Exec '"$INSTDIR\Kuznya.exe"'
	${EndIf}
FunctionEnd

Section "Uninstall"
	!insertmacro CloseRunning
	Delete "$INSTDIR\Kuznya.exe"
	Delete "$INSTDIR\kuznya-cli.exe"
	Delete "$INSTDIR\ЛИЦЕНЗИИ.txt"
	Delete "$INSTDIR\uninstall.exe"
	RMDir "$INSTDIR"
	Delete "$SMPROGRAMS\Кузня.lnk"
	Delete "$DESKTOP\Кузня.lnk"
	DeleteRegKey HKCU "${KEY}"
	; Сбор статистики в фоне, если его включали.
	DeleteRegValue HKCU "${RUN}" "KuznyaCollect"
	DeleteRegValue HKCU "${APPROVED}" "KuznyaCollect"
	; Профиль окна восстановится сам, а статистика — нет, поэтому о ней вопрос.
	RMDir /r "$LOCALAPPDATA\Kuznya\window"
	RMDir "$LOCALAPPDATA\Kuznya"
	${If} ${FileExists} "$LOCALAPPDATA\Kuznya\*.*"
		MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Удалить и собранную статистику с итогами испытаний?" /SD IDNO IDNO keep
		RMDir /r "$LOCALAPPDATA\Kuznya"
		keep:
	${EndIf}
SectionEnd
