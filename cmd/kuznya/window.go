package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kuznya/internal/core"
	"kuznya/internal/server"
	"kuznya/internal/window"
	"kuznya/web"
)

// instance — сведения о работающей копии программы. Повторный запуск не
// поднимает вторую копию, а открывает окно у первой: две копии мешали бы друг
// другу измерять.
type instance struct {
	URL string `json:"url"`
}

func running(file string) (string, bool) {
	b, err := os.ReadFile(file)
	var i instance
	if err != nil || json.Unmarshal(b, &i) != nil || i.URL == "" {
		return "", false
	}
	c := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := c.Get(i.URL)
	if err != nil {
		return "", false
	}
	r.Body.Close()
	return i.URL, r.StatusCode == http.StatusSeeOther
}

func openWindow(ctx context.Context, k *core.Core, dir string) error {
	hideConsole()
	k.HistoryWait = 1500 * time.Millisecond
	profile := filepath.Join(dir, "window")
	if c, err := os.UserCacheDir(); err == nil {
		profile = filepath.Join(c, "kuznya", "window")
	}
	file := filepath.Join(dir, "running.json")
	if url, ok := running(file); ok {
		_, err := window.Open(url, profile)
		return err
	}
	s, err := server.New(k, web.Files())
	if err != nil {
		return err
	}
	defer s.Close()
	if b, err := json.Marshal(instance{s.URL()}); err == nil && os.WriteFile(file, b, 0o600) == nil {
		defer os.Remove(file)
	}
	failed := make(chan error, 1)
	go func() { failed <- s.Serve() }()
	watch, stop := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		k.Watch(watch, 2*time.Second)
	}()
	defer func() {
		k.Stop()
		stop()
		<-watched
	}()
	w := (*window.Window)(nil)
	if os.Getenv("KUZNYA_NO_WINDOW") != "" {
		// Для проверок и удалённой отладки: окно откроют снаружи.
		fmt.Println(s.URL())
	} else if w, err = window.Open(s.URL(), profile); err != nil {
		return fmt.Errorf("%w. Откройте этот адрес сами: %s", err, s.URL())
	} else {
		defer w.Close()
	}
	// Отдельное окно закрыто — программа больше не нужна. У вкладки обычного
	// браузера запас больше: её могут обновить или перенести.
	grace := 45 * time.Second
	if w != nil && w.Own {
		grace = 4 * time.Second
	}
	start := time.Now()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-failed:
			return err
		case <-tick.C:
		}
		if idle, ok := s.Idle(); ok && idle > grace {
			return nil
		}
		if _, ok := s.Idle(); !ok && w != nil && w.Own && time.Since(start) > 40*time.Second {
			select {
			case <-w.Done():
				if !s.Opened() {
					return fmt.Errorf("браузер закрылся, не показав окно. Откройте этот адрес сами: %s", s.URL())
				}
			default:
			}
		}
	}
}
