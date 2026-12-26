package main

import "golang.org/x/sys/unix"

const getTermios = unix.TIOCGETA

// dialogs — чем показать сообщение. Текст передаётся отдельным аргументом,
// поэтому кавычки в нём ничего не сломают.
func dialogs(text string) [][]string {
	// Без activate окно фоновой программы открывается позади остальных.
	return [][]string{{"osascript", "-e", "on run argv", "-e", "tell current application to activate", "-e", `display alert "Кузня" message (item 1 of argv) as critical`, "-e", "end run", text}}
}
