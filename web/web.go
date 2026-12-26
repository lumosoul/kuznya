// Package web содержит интерфейс программы, встроенный в исполняемый файл.
// Исходники лежат в каталоге src, собранные файлы — в dist. Они хранятся
// вместе с кодом, поэтому для сборки программы Node.js не нужен. Пересобрать:
// cd web && npm ci && node build.mjs.
package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

// Files возвращает файлы интерфейса.
func Files() fs.FS {
	f, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // каталог встроен при сборке
	}
	return f
}
