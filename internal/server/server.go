// Package server отдаёт окну программы интерфейс и данные.
//
// Сервер слушает только этот компьютер, но этого мало: любая открытая в
// браузере страница может попробовать к нему обратиться. Поэтому каждый
// запрос проверяется трижды: адрес в заголовке Host (защита от подмены DNS),
// источник Origin (защита от чужих страниц) и секретная cookie, которую
// получает только окно, открытое самой программой.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"kuznya/internal/core"
	"kuznya/internal/trial"
)

// Server — сервер интерфейса.
type Server struct {
	core   *core.Core
	files  fs.FS
	token  string
	host   string
	ln     net.Listener
	http   *http.Server
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	streams  int
	lastSeen time.Time
	seen     bool
}

// New готовит сервер на свободном порту.
func New(c *core.Core, files fs.FS) (*Server, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("не удалось открыть локальный порт: %w", err)
	}
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{core: c, files: files, token: hex.EncodeToString(secret), host: ln.Addr().String(), ln: ln, ctx: ctx, cancel: cancel}
	s.http = &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	return s, nil
}

// URL возвращает адрес для первого входа. Секрет из него превращается в
// cookie и из адресной строки исчезает.
func (s *Server) URL() string { return "http://" + s.host + "/enter?key=" + s.token }

// Serve обслуживает запросы до Close.
func (s *Server) Serve() error {
	if err := s.http.Serve(s.ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Close останавливает сервер.
func (s *Server) Close() {
	s.cancel()
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if s.http.Shutdown(ctx) != nil {
		s.http.Close()
	}
}

// Idle сообщает, как давно от сервера отключилось последнее окно. Пока окно
// открыто или ещё не открывалось, возвращает false.
func (s *Server) Idle() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams > 0 || !s.seen {
		return 0, false
	}
	return time.Since(s.lastSeen), true
}

// Opened сообщает, подключалось ли к серверу хоть одно окно.
func (s *Server) Opened() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

func (s *Server) cookieName() string {
	// Браузер не различает порты в cookie, поэтому порт входит в имя.
	_, port, _ := net.SplitHostPort(s.host)
	return "kuznya_" + port
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /enter", s.enter)
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/export", s.export)
	mux.HandleFunc("POST /api/refresh", func(w http.ResponseWriter, r *http.Request) {
		s.core.Refresh()
		s.state(w, r)
	})
	mux.HandleFunc("POST /api/trial", s.trial)
	mux.HandleFunc("POST /api/trial/stop", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]bool{"stopped": s.core.Stop()})
	})
	mux.HandleFunc("POST /api/gpu", s.gpu)
	mux.HandleFunc("POST /api/collector", s.collector)
	mux.HandleFunc("GET /", s.static)
	return s.guard(mux)
}

// guard пропускает только запросы собственного окна.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		if r.Host != s.host {
			http.Error(w, "Чужой адрес", http.StatusMisdirectedRequest)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.host {
			http.Error(w, "Чужая страница", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("Origin") == "" {
			http.Error(w, "Не указан источник запроса", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/enter" {
			c, err := r.Cookie(s.cookieName())
			if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) != 1 {
				h.Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, "<!doctype html><meta charset=utf-8><title>Кузня</title><p>Эта страница открывается только из программы «Кузня». Запустите её ещё раз.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) enter(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("key")), []byte(s.token)) != 1 {
		http.Error(w, "Неверный ключ", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: s.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// types заданы явно: на Windows тип файла берётся из реестра, где для .js
// нередко записан text/plain, и браузер отказывается выполнять модуль.
var types = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".svg": "image/svg+xml",
	".woff2": "font/woff2", ".png": "image/png", ".json": "application/json", ".txt": "text/plain; charset=utf-8",
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	b, err := fs.ReadFile(s.files, name)
	t, ok := types[path.Ext(name)]
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", t)
	_, _ = w.Write(b)
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	reply(w, code, map[string]string{"error": err.Error()})
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("запрос не разобран: %w", err))
		return false
	}
	return true
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	st, err := s.core.State(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	reply(w, http.StatusOK, st)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Disposition", `attachment; filename="kuznya-`+time.Now().Format(time.DateOnly)+`.json"`)
	s.state(w, r)
}

func (s *Server) trial(w http.ResponseWriter, r *http.Request) {
	var o trial.Options
	if !read(w, r, &o) {
		return
	}
	if _, busy := s.core.Busy(); busy {
		fail(w, http.StatusConflict, trial.ErrBusy)
		return
	}
	// Испытание живёт дольше запроса. Если оно не началось, ошибка приходит
	// почти сразу, и окно узнаёт о ней из ответа.
	started := make(chan error, 1)
	go func() {
		_, err := s.core.Run(s.ctx, o)
		started <- err
	}()
	wait := time.NewTimer(5 * time.Second)
	defer wait.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case err := <-started:
			switch {
			case errors.Is(err, trial.ErrBusy):
				fail(w, http.StatusConflict, err)
			case err != nil:
				fail(w, http.StatusUnprocessableEntity, err)
			default:
				reply(w, http.StatusOK, map[string]bool{"finished": true})
			}
			return
		case <-poll.C:
			if e, ok := s.core.Busy(); ok {
				reply(w, http.StatusAccepted, e)
				return
			}
		case <-wait.C:
			fail(w, http.StatusGatewayTimeout, errors.New("испытание не началось за 5 секунд"))
			return
		}
	}
}

func (s *Server) gpu(w http.ResponseWriter, r *http.Request) {
	var g trial.GPUReport
	if !read(w, r, &g) {
		return
	}
	if !s.core.GPUReport(g) {
		fail(w, http.StatusConflict, errors.New("это испытание уже окончено"))
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) collector(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Enabled bool `json:"enabled"`
	}
	if !read(w, r, &v) {
		return
	}
	if err := s.core.SetCollector(v.Enabled); err != nil {
		fail(w, http.StatusInternalServerError, fmt.Errorf("не получилось изменить автозапуск: %w", err))
		return
	}
	reply(w, http.StatusOK, core.Collector{Enabled: v.Enabled})
}

// events — поток событий для окна.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	f, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, errors.New("поток событий не поддерживается"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	ch, stop := s.core.Subscribe(true)
	defer stop()
	s.mu.Lock()
	s.streams++
	s.seen = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.streams--
		s.lastSeen = time.Now()
		s.mu.Unlock()
	}()
	fmt.Fprint(w, "retry: 1000\n\n")
	if e, busy := s.core.Busy(); busy {
		send(w, "trial", e)
	}
	f.Flush()
	alive := time.NewTicker(10 * time.Second)
	defer alive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case <-alive.C:
			fmt.Fprint(w, ": жив\n\n")
		case m := <-ch:
			send(w, m.Type, m.Data)
		}
		f.Flush()
	}
}

func send(w http.ResponseWriter, kind string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
	}
}
