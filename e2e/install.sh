#!/usr/bin/env bash
# Проверяет установщики на настоящих Linux и macOS: ставит программу, находит
# ярлык, открывает «Кузню» и удаляет. Меняет систему, поэтому запускать его
# стоит только на временной машине.
#
#   e2e/install.sh dist
set -euo pipefail
dist=$(cd "$1" && pwd)
shots=$(cd "$(dirname "$0")" && pwd)/shots
mkdir -p "$shots"
export KUZNYA_BASE=file://$dist

trap 'echo "Не выполнено: строка $LINENO" >&2' ERR
ok() { echo "✓ $1"; }
fail() {
	echo "Не выполнено: $1" >&2
	exit 1
}

# Ждёт, пока программа поднимет окно и ответит по своему адресу.
wait_window() {
	for _ in $(seq 60); do
		sleep 1
		url=$(sed -n 's/.*"url":"\([^"]*\)".*/\1/p' "$1/running.json" 2>/dev/null) || continue
		[ -n "$url" ] && [ "$(curl -s -o /dev/null -w '%{http_code}' "$url")" = 303 ] && return
	done
	return 1
}

if [ "$(uname -s)" = Darwin ]; then
	app=/Applications/Kuznya.app
	data="$HOME/Library/Application Support/Kuznya"
	sudo installer -pkg "$dist/Kuznya.pkg" -target /
	codesign --verify --strict --verbose=2 $app
	ok "приложение в «Программах», подпись цела"
	$app/Contents/MacOS/kuznya version
	[ "$(plutil -extract CFBundleDisplayName raw $app/Contents/Info.plist)" = Кузня ]
	ok "имя под значком"
	open $app
	wait_window "$data" || fail "программа не открылась"
	ok "программа открылась из «Программ»"
	sleep 20
	screencapture -x "$shots/после-установки.png" || true
	sudo installer -pkg "$dist/Kuznya.pkg" -target /
	ok "обновление поверх работающей программы"
	sudo rm -rf $app
	rm -f "$data/running.json"

	sh "$dist/install.sh"
	ok "установка одной командой"
	codesign --verify --strict $app
	wait_window "$data" || fail "программа не открылась после установки командой"
	ok "программа открылась сама"
	sh "$dist/install.sh" --remove
	[ ! -e $app ]
	[ ! -e "$HOME/Library/Caches/kuznya" ]
	[ -d "$data" ]
	ok "программа удалена, статистика осталась"
	exit
fi

case "$(uname -m)" in
x86_64) deb=amd64 rpm=x86_64 ;;
aarch64) deb=arm64 rpm=aarch64 ;;
esac
data=$HOME/.local/share/kuznya
sudo apt-get update -qq
sudo apt-get install -y -qq desktop-file-utils xvfb imagemagick "$dist/kuznya-$deb.deb" >/dev/null
ok "пакет .deb установлен"
desktop-file-validate /usr/share/applications/kuznya.desktop
ok "ярлык в меню программ"
[ "$(command -v kuznya)" = /usr/bin/kuznya ]
kuznya version
if command -v google-chrome >/dev/null; then
	Xvfb :77 -screen 0 1600x1000x24 &
	DISPLAY=:77 gtk-launch kuznya 2>/dev/null || DISPLAY=:77 kuznya &
	wait_window "$data" || fail "программа не открылась"
	ok "программа открылась"
	sleep 20
	DISPLAY=:77 import -window root "$shots/после-установки.png"
	pkill -x kuznya
	sleep 3
fi
sudo apt-get remove -y -qq kuznya >/dev/null
[ ! -e /usr/bin/kuznya ]
[ ! -e /usr/share/applications/kuznya.desktop ]
ok "пакет .deb удалён"

docker run --rm -v "$dist:/dist:ro" fedora:latest sh -ec "
	dnf install -y -q --setopt=install_weak_deps=False /dist/kuznya-$rpm.rpm >/dev/null 2>&1
	test -f /usr/share/applications/kuznya.desktop
	kuznya version
	dnf remove -y -q kuznya >/dev/null 2>&1
	test ! -e /usr/bin/kuznya"
ok "пакет .rpm ставится и удаляется в Fedora"

sh "$dist/install.sh"
ok "установка одной командой"
desktop-file-validate "$HOME/.local/share/applications/kuznya.desktop"
"$HOME/.local/bin/kuznya" version
if command -v google-chrome >/dev/null; then
	DISPLAY=:77 "$HOME/.local/bin/kuznya" &
	wait_window "$data" || fail "программа не открылась после установки командой"
	ok "программа открылась"
fi
sh "$dist/install.sh" --remove
[ ! -e "$HOME/.cache/kuznya" ]
[ ! -e "$HOME/.local/bin/kuznya" ]
[ ! -e "$HOME/.local/share/applications/kuznya.desktop" ]
ok "программа удалена"
