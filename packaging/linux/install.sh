#!/bin/sh
# Ставит «Кузню» для текущего пользователя, без прав администратора.
# С ключом --remove убирает её.
set -e
here=$(cd "$(dirname "$0")" && pwd)
data=${XDG_DATA_HOME:-$HOME/.local/share}
bin=$HOME/.local/bin/kuznya
entry=$data/applications/kuznya.desktop
icon=$data/icons/hicolor/scalable/apps/kuznya.svg

# Закрывает программу вместе с её окном и ждёт, пока они завершатся: до этого
# браузер ещё пишет в свою папку, и удалить её нельзя.
stop() {
	pkill -u "$(id -u)" -x kuznya || return 0
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		sleep 1
		pgrep -u "$(id -u)" -x kuznya >/dev/null || pgrep -u "$(id -u)" -f "$1/window" >/dev/null || return 0
	done
}

cache=${XDG_CACHE_HOME:-$HOME/.cache}/kuznya
if [ "$1" = --remove ]; then
	stop "$cache"
	rm -f "$bin" "$entry" "$icon" "${XDG_CONFIG_HOME:-$HOME/.config}/autostart/kuznya-collect.desktop"
	rm -rf "$cache"
	echo "«Кузня» удалена. Записанная статистика осталась в папке $data/kuznya."
	exit 0
fi

mkdir -p "$(dirname "$bin")" "$(dirname "$entry")" "$(dirname "$icon")"
# Замена на ходу не мешает уже запущенной программе.
cp "$here/kuznya" "$bin.new" && chmod 755 "$bin.new" && mv -f "$bin.new" "$bin"
cp "$here/kuznya.svg" "$icon"
# По этому имени рабочий стол узнаёт окно и показывает у него значок «Кузни».
# В X11 его задаёт программа, а в Wayland браузер составляет сам.
class=kuznya
if [ "$XDG_SESSION_TYPE" = wayland ]; then
	for pair in google-chrome-stable:chrome google-chrome:chrome chromium:chromium chromium-browser:chromium \
		microsoft-edge-stable:msedge microsoft-edge:msedge brave-browser:brave brave:brave vivaldi-stable:vivaldi vivaldi:vivaldi; do
		if command -v "${pair%%:*}" >/dev/null 2>&1; then
			class=${pair#*:}-127.0.0.1__enter-Default
			break
		fi
	done
fi
cat > "$entry" <<END
[Desktop Entry]
Type=Application
Name=Кузня
Comment=Редкость, класс и состояние деталей компьютера
Exec="$bin"
Icon=kuznya
Categories=System;Monitor;HardwareSettings;
Terminal=false
StartupWMClass=$class
END
command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database "$(dirname "$entry")" 2>/dev/null || true
echo "«Кузня» установлена: ищите её в меню программ или запустите $bin"
