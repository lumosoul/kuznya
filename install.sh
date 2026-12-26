#!/bin/sh
# Ставит «Кузню» одной командой в Linux и macOS, без прав администратора:
#
#   curl -fsSL https://github.com/lumosoul/kuznya/releases/latest/download/install.sh | sh
#
# Скачивает последний выпуск, сверяет контрольную сумму, ставит программу в
# меню (в macOS — в «Программы») и открывает её. С ключом --remove удаляет.
set -eu

base=${KUZNYA_BASE:-https://github.com/lumosoul/kuznya/releases/latest/download}

fail() {
	echo "Ошибка: $1" >&2
	exit 1
}

# Закрывает программу вместе с её окном и ждёт, пока они завершатся: до этого
# браузер ещё пишет в свою папку, и удалить её нельзя.
stop() {
	pkill -u "$(id -u)" -x kuznya || return 0
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		sleep 1
		pgrep -u "$(id -u)" -x kuznya >/dev/null || pgrep -u "$(id -u)" -f "$1/window" >/dev/null || return 0
	done
}

# Всё внутри функции: оборванная загрузка не выполнится наполовину.
main() {
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) fail "для процессора $(uname -m) сборки нет" ;;
	esac
	case "$(uname -s)" in
	Linux) file=kuznya-linux-$arch.tar.gz ;;
	Darwin) file=kuznya-macos.zip ;;
	*) fail "эта команда для Linux и macOS. Для Windows скачайте Kuznya-Setup.exe" ;;
	esac

	if [ "${1:-}" = --remove ] && [ "$(uname -s)" = Darwin ]; then
		launchctl bootout "gui/$(id -u)/ru.kuznya.collect" 2>/dev/null || true
		stop "$HOME/Library/Caches/kuznya"
		rm -rf /Applications/Kuznya.app "$HOME/Applications/Kuznya.app" "$HOME/Library/LaunchAgents/ru.kuznya.collect.plist" "$HOME/Library/Caches/kuznya"
		echo "«Кузня» удалена. Записанная статистика осталась в папке ~/Library/Application Support/Kuznya."
		return
	fi

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	echo "Скачиваю «Кузню»…"
	curl -fsSL -o "$tmp/$file" "$base/$file" || fail "не удалось скачать $base/$file"
	curl -fsSL -o "$tmp/sums" "$base/SHA256SUMS" || fail "не удалось скачать контрольные суммы"
	if command -v sha256sum >/dev/null 2>&1; then
		sum=$(sha256sum "$tmp/$file")
	else
		sum=$(shasum -a 256 "$tmp/$file")
	fi
	grep -qxF "${sum%% *}  $file" "$tmp/sums" || fail "контрольная сумма не сошлась, файл повреждён. Попробуйте ещё раз"

	if [ "$(uname -s)" = Linux ]; then
		tar -xzf "$tmp/$file" -C "$tmp"
		"$tmp/kuznya/install.sh" "$@"
		[ "${1:-}" = --remove ] && return
		if [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] && [ -z "${KUZNYA_NO_WINDOW:-}" ]; then
			nohup "$HOME/.local/bin/kuznya" >/dev/null 2>&1 </dev/null &
		fi
		return
	fi

	ditto -x -k "$tmp/$file" "$tmp/app"
	dir=/Applications
	[ -w "$dir" ] || dir=$HOME/Applications
	mkdir -p "$dir"
	stop "$HOME/Library/Caches/kuznya"
	rm -rf "$dir/Kuznya.app"
	mv "$tmp/app/Kuznya.app" "$dir/"
	# Сбор статистики в фоне, если он был включён, продолжает новая версия.
	launchctl kickstart "gui/$(id -u)/ru.kuznya.collect" 2>/dev/null || true
	echo "«Кузня» установлена: $dir/Kuznya.app"
	[ -n "${KUZNYA_NO_WINDOW:-}" ] || open "$dir/Kuznya.app"
}

main "$@"
