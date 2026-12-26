package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// writeFile создаёт файл автозапуска вместе с каталогом.
func writeFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// desktopEntry — описание автозапуска по стандарту XDG.
func desktopEntry(program string) string {
	// В поле Exec кавычки, обратная косая черта, доллар и обратный апостроф
	// внутри кавычек экранируются, а процент удваивается.
	quoted := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`, `%`, `%%`).Replace(program)
	return "[Desktop Entry]\nType=Application\nName=Кузня: сбор статистики\nComment=Записывает загрузку и температуру компьютера раз в несколько секунд\n" +
		"Exec=\"" + quoted + "\" " + strings.Join(Args, " ") + "\nTerminal=false\nNoDisplay=true\nX-GNOME-Autostart-enabled=true\n"
}

// launchAgent — описание фоновой задачи macOS.
func launchAgent(program string) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
	args := "\t\t<string>" + esc(program) + "</string>\n"
	for _, a := range Args {
		args += "\t\t<string>" + esc(a) + "</string>\n"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + agentLabel + `</string>
	<key>ProgramArguments</key>
	<array>
` + args + `	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>LowPriorityIO</key>
	<true/>
</dict>
</plist>
`
}

const agentLabel = "ru.kuznya.collect"
