// Package window открывает интерфейс: отдельным окном браузера без адресной
// строки, если на компьютере есть браузер на основе Chromium, иначе вкладкой
// браузера по умолчанию.
package window

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// Window — открытое окно.
type Window struct {
	// Own означает, что это отдельное окно: программу можно закрыть вместе
	// с ним. У вкладки обычного браузера такого признака нет.
	Own     bool
	browser *os.Process
	profile string
	done    chan struct{}
}

// Done закрывается, когда завершился запущенный программой браузер. Если окно
// открыл уже работавший, это происходит сразу.
func (w *Window) Done() <-chan struct{} { return w.done }

// Close завершает браузер отдельного окна. На macOS он сам не выходит и после
// закрытия последнего окна, а оставшись без окон, перехватывает ссылки и
// щелчки по значку обычного браузера.
func (w *Window) Close() {
	if !w.Own {
		return
	}
	select {
	case <-w.done:
		if p := owner(w.profile); p != nil {
			terminate(p)
		}
	default:
		terminate(w.browser)
		select {
		case <-w.done:
		case <-time.After(3 * time.Second):
		}
	}
}

// Browser возвращает путь к браузеру, который умеет открывать отдельные окна.
func Browser() (string, bool) {
	if p := os.Getenv("KUZNYA_BROWSER"); p != "" {
		return p, true
	}
	for _, c := range candidates() {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, true
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, true
		}
	}
	return "", false
}

func candidates() []string {
	switch runtime.GOOS {
	case "windows":
		var out []string
		for _, rel := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`, `BraveSoftware\Brave-Browser\Application\brave.exe`, `Chromium\Application\chrome.exe`} {
			for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
				if d := os.Getenv(env); d != "" {
					out = append(out, filepath.Join(d, rel))
				}
			}
		}
		return out
	case "darwin":
		home, _ := os.UserHomeDir()
		var out []string
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Brave Browser", "Chromium", "Vivaldi"} {
			rel := app + ".app/Contents/MacOS/" + app
			out = append(out, "/Applications/"+rel, filepath.Join(home, "Applications", rel))
		}
		return out
	}
	return []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "microsoft-edge-stable", "microsoft-edge", "brave-browser", "brave", "vivaldi-stable", "vivaldi"}
}

// args — параметры отдельного окна. Профиль у него свой: программа не видит
// вкладок и паролей пользователя, а браузер не смешивает окно со своими.
func args(url, profile string) []string {
	a := []string{
		"--app=" + url,
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		"--disable-extensions",
		"--disable-default-apps",
		"--disable-component-update",
		"--disable-background-networking",
		"--disable-background-mode",
		"--disable-features=Translate,MediaRouter,OptimizationHints",
		"--window-size=1440,920",
		// Видеоядро должно рисовать само, даже если браузер считает его
		// драйвер ненадёжным: иначе испытание измерит процессор.
		"--ignore-gpu-blocklist",
		// Окно за другим окном продолжает рисовать нагрузку.
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
	}
	if runtime.GOOS == "linux" {
		a = append(a, "--class=kuznya", "--ozone-platform-hint=auto", "--password-store=basic")
	}
	if runtime.GOOS == "darwin" {
		a = append(a, "--use-mock-keychain")
	}
	return a
}

// Open открывает интерфейс. profile — каталог для служебных файлов браузера.
func Open(url, profile string) (*Window, error) {
	w := &Window{done: make(chan struct{})}
	if b, ok := Browser(); ok {
		if err := os.MkdirAll(profile, 0o700); err == nil {
			cmd := exec.Command(b, args(url, profile)...)
			if err := cmd.Start(); err == nil {
				w.Own, w.browser, w.profile = true, cmd.Process, profile
				go func() {
					_ = cmd.Wait()
					close(w.done)
				}()
				return w, nil
			}
		}
	}
	if err := openDefault(url); err != nil {
		return nil, errors.New("не нашлось браузера, чтобы показать окно")
	}
	return w, nil
}

func openDefault(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Run()
	}
	return exec.Command("xdg-open", url).Start()
}
