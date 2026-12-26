# Проверяет установщик на настоящей Windows: ставит программу так же, как это
# сделал бы пользователь, находит ярлыки, открывает «Кузню» с ярлыка и удаляет.
#
#   e2e/install.ps1 dist/Kuznya-Setup.exe
param([Parameter(Mandatory)][string]$Setup)
$ErrorActionPreference = 'Stop'
$shots = New-Item -ItemType Directory -Force (Join-Path $PSScriptRoot 'shots')
$dir = Join-Path $env:LOCALAPPDATA 'Programs\Kuznya'
$data = Join-Path $env:LOCALAPPDATA 'Kuznya'
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Kuznya'
$links = 'Desktop', 'Programs' | ForEach-Object { Join-Path ([Environment]::GetFolderPath($_)) 'Кузня.lnk' }

function Assert($ok, $text) {
	if (-not $ok) { Shot 'ошибка'; throw "Не выполнено: $text" }
	Write-Host "✓ $text"
}

function Shot($name) {
	Add-Type -AssemblyName System.Windows.Forms, System.Drawing
	$b = [Windows.Forms.Screen]::PrimaryScreen.Bounds
	$i = New-Object Drawing.Bitmap $b.Width, $b.Height
	[Drawing.Graphics]::FromImage($i).CopyFromScreen($b.Location, [Drawing.Point]::Empty, $b.Size)
	$i.Save((Join-Path $shots "$name.png"))
}

# Ждёт, пока программа поднимет окно и ответит по своему адресу.
function WaitWindow {
	$file = Join-Path $data 'running.json'
	foreach ($n in 1..60) {
		Start-Sleep 1
		if (Test-Path $file) {
			$url = (Get-Content $file -Raw | ConvertFrom-Json).url
			$r = Invoke-WebRequest $url -MaximumRedirection 0 -SkipHttpErrorCheck -ErrorAction SilentlyContinue
			if ($r.StatusCode -eq 303) { return $true }
		}
	}
	$false
}

$time = [Diagnostics.Stopwatch]::StartNew()
$p = Start-Process $Setup -PassThru
Assert ($p.WaitForExit(60000)) 'установка завершилась сама, без вопросов'
Assert ($p.ExitCode -eq 0) "код установщика 0, заняло $([int]$time.Elapsed.TotalSeconds) с"
# WScript.Shell не открывает ярлыки с кириллицей в имени, Проводник открывает.
$shell = New-Object -ComObject Shell.Application
foreach ($l in $links) {
	Assert (Test-Path $l) "ярлык $l"
	$to = $shell.NameSpace((Split-Path $l)).ParseName((Split-Path $l -Leaf)).GetLink.Path
	Assert ((Get-Item $to).FullName -eq (Get-Item (Join-Path $dir 'Kuznya.exe')).FullName) "ярлык ведёт к программе: $to"
}
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$says = & (Join-Path $dir 'kuznya-cli.exe') version
Assert ($says -match "windows/$arch") "сборка подходит процессору: $says"
Assert ((Get-ItemProperty $key).DisplayName -eq 'Кузня') 'есть в списке приложений Windows'
Assert (WaitWindow) 'после установки программа открылась сама'
Start-Sleep 20
Shot 'после-установки'

& taskkill /F /T /IM Kuznya.exe | Out-Null
Start-Sleep 2
Remove-Item (Join-Path $data 'running.json') -ErrorAction SilentlyContinue
Invoke-Item $links[0]
Assert (WaitWindow) 'программа открылась с ярлыка на рабочем столе'

$p = Start-Process $Setup '/S' -PassThru
Assert ($p.WaitForExit(60000) -and $p.ExitCode -eq 0) 'обновление поверх работающей программы'

# Программа удаления копирует себя во временную папку, поэтому конца её работы
# приходится ждать по результату.
Start-Process (Join-Path $dir 'uninstall.exe') '/S' -Wait
foreach ($n in 1..30) { if (Test-Path $dir) { Start-Sleep 1 } }
Assert (-not (Test-Path $dir)) 'папка программы удалена'
Assert (-not ($links | Where-Object { Test-Path $_ })) 'ярлыки удалены'
Assert (-not (Test-Path $key)) 'записи в списке приложений нет'
Assert (Test-Path $data) 'собранная статистика осталась'
