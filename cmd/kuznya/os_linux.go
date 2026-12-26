package main

import "golang.org/x/sys/unix"

const getTermios = unix.TCGETS

// dialogs — чем показать сообщение: подойдёт первая найденная программа.
func dialogs(text string) [][]string {
	return [][]string{
		{"zenity", "--error", "--no-markup", "--title=Кузня", "--text=" + text},
		{"kdialog", "--title", "Кузня", "--error", text},
		{"notify-send", "Кузня", text},
	}
}
