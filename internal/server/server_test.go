package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"kuznya/internal/core"
	"kuznya/internal/demo"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/trial"
)

type bench struct {
	t    *testing.T
	s    *Server
	core *core.Core
	base string
	own  *http.Client // окно программы: с cookie
	any  *http.Client // чужой: без cookie
}

func open(t *testing.T) *bench {
	t.Helper()
	m, err := demo.New("desktop")
	if err != nil {
		t.Fatal(err)
	}
	st, err := journal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := core.New("проба", m, st, market.Default())
	s, err := New(k, fstest.MapFS{"index.html": {Data: []byte("<!doctype html>лист")}, "app.js": {Data: []byte("1")}, "secret.go": {Data: []byte("package x")}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve() }()
	t.Cleanup(s.Close)
	jar, _ := cookiejar.New(nil)
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	b := &bench{t: t, s: s, core: k, base: "http://" + s.host, own: &http.Client{Jar: jar, CheckRedirect: stay, Timeout: 20 * time.Second}, any: &http.Client{CheckRedirect: stay, Timeout: 5 * time.Second}}
	r, err := b.own.Get(s.URL())
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != "/" {
		t.Fatalf("вход: %d, %q", r.StatusCode, r.Header.Get("Location"))
	}
	c := r.Header.Get("Set-Cookie")
	if !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Strict") {
		t.Errorf("cookie доступна посторонним: %q", c)
	}
	return b
}

func (b *bench) do(c *http.Client, method, path, body string, change func(*http.Request)) (int, string, http.Header) {
	b.t.Helper()
	q, err := http.NewRequest(method, b.base+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	if method != http.MethodGet {
		q.Header.Set("Origin", b.base)
	}
	if change != nil {
		change(q)
	}
	r, err := c.Do(q)
	if err != nil {
		b.t.Fatal(err)
	}
	defer r.Body.Close()
	x, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(x), r.Header
}

// Сервер отвечает только собственному окну.
func TestStrangersAreRejected(t *testing.T) {
	b := open(t)
	port := b.s.host[strings.LastIndex(b.s.host, ":"):]
	for name, x := range map[string]struct {
		c            *http.Client
		method, path string
		change       func(*http.Request)
		want         int
	}{
		"своё окно":               {b.own, "GET", "/api/state", nil, 200},
		"без cookie":              {b.any, "GET", "/api/state", nil, 403},
		"страница без cookie":     {b.any, "GET", "/", nil, 403},
		"неверный ключ":           {b.any, "GET", "/enter?key=123", nil, 403},
		"пустой ключ":             {b.any, "GET", "/enter", nil, 403},
		"подделанная cookie":      {b.any, "GET", "/api/state", func(r *http.Request) { r.Header.Set("Cookie", b.s.cookieName()+"=00") }, 403},
		"подмена DNS":             {b.own, "GET", "/api/state", func(r *http.Request) { r.Host = "evil.example" + port }, 421},
		"localhost вместо адреса": {b.own, "GET", "/api/state", func(r *http.Request) { r.Host = "localhost" + port }, 421},
		"чужая страница читает":   {b.own, "GET", "/api/state", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		"чужая страница пишет":    {b.own, "POST", "/api/refresh", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		"страница из песочницы":   {b.own, "POST", "/api/refresh", func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
		"запись без источника":    {b.own, "POST", "/api/refresh", func(r *http.Request) { r.Header.Del("Origin") }, 403},
		"своя запись":             {b.own, "POST", "/api/refresh", nil, 200},
		"испытание через GET":     {b.own, "GET", "/api/trial", nil, 404},
	} {
		if code, body, _ := b.do(x.c, x.method, x.path, "", x.change); code != x.want {
			t.Errorf("%s: %d вместо %d (%.80s)", name, code, x.want, body)
		}
	}
}

func TestStaticFiles(t *testing.T) {
	b := open(t)
	code, body, h := b.do(b.own, "GET", "/", "", nil)
	if code != 200 || !strings.Contains(body, "лист") || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Errorf("страница: %d %q", code, body)
	}
	csp := h.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self';", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("в CSP нет %q: %s", want, csp)
		}
	}
	if _, _, h := b.do(b.own, "GET", "/app.js", "", nil); !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") {
		t.Errorf("тип модуля %q", h.Get("Content-Type"))
	}
	for _, p := range []string{"/нет.js", "/secret.go", "/../secret.go", "/%2e%2e/server.go", "/.", "//app.css"} {
		if code, body, _ := b.do(b.own, "GET", p, "", nil); code == 200 && !strings.Contains(body, "лист") {
			t.Errorf("%s: отдано %q", p, body)
		}
	}
}

func TestBadRequests(t *testing.T) {
	b := open(t)
	for name, x := range map[string]struct {
		path, body string
		want       int
	}{
		"не JSON":               {"/api/trial", "cpu", 400},
		"лишнее поле":           {"/api/trial", `{"kind":"cpu","shell":"rm"}`, 400},
		"слишком много":         {"/api/trial", `{"kind":"` + strings.Repeat("a", 1<<17) + `"}`, 400},
		"неизвестное испытание": {"/api/trial", `{"kind":"тостер","seconds":5}`, 422},
		"видеоядро без окна":    {"/api/trial", `{"kind":"gpu","seconds":15}`, 422},
		"показания ни к чему":   {"/api/gpu", `{"trial":"x","rate":1}`, 409},
	} {
		code, body, _ := b.do(b.own, "POST", x.path, x.body, nil)
		var e struct{ Error string }
		if code != x.want || json.Unmarshal([]byte(body), &e) != nil || e.Error == "" {
			t.Errorf("%s: %d %q, ожидалось %d", name, code, body, x.want)
		}
	}
	if code, body, _ := b.do(b.own, "POST", "/api/trial/stop", "", nil); code != 200 || !strings.Contains(body, "false") {
		t.Errorf("остановка без испытания: %d %s", code, body)
	}
}

func TestExport(t *testing.T) {
	b := open(t)
	code, body, h := b.do(b.own, "GET", "/api/export", "", nil)
	var st core.State
	if err := json.Unmarshal([]byte(body), &st); code != 200 || err != nil || len(st.Forge.Items) != 5 {
		t.Fatalf("%d, %v, предметов %d", code, err, len(st.Forge.Items))
	}
	if d := h.Get("Content-Disposition"); !strings.Contains(d, "attachment") || !strings.Contains(d, ".json") {
		t.Errorf("файл предлагается как %q", d)
	}
}

// Окно открывает поток событий, запускает испытание видеоядра, шлёт показания и
// получает итог, который тут же виден в состоянии.
func TestTrialThroughWindow(t *testing.T) {
	b := open(t)
	if _, idle := b.s.Idle(); idle || b.s.Opened() {
		t.Error("окно ещё не открывалось")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q, _ := http.NewRequestWithContext(ctx, "GET", b.base+"/api/events", nil)
	r, err := (&http.Client{Jar: b.own.Jar}).Do(q)
	if err != nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("поток событий: %v", err)
	}
	defer r.Body.Close()
	events := make(chan trial.Event, 100)
	go func() {
		in := bufio.NewScanner(r.Body)
		in.Buffer(nil, 1<<20)
		for in.Scan() {
			var e trial.Event
			if d, ok := bytes.CutPrefix(in.Bytes(), []byte("data: ")); ok && json.Unmarshal(d, &e) == nil && e.Trial != "" {
				events <- e
			}
		}
		close(events)
	}()
	for range 100 {
		if b.s.Opened() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if code, body, _ := b.do(b.own, "POST", "/api/trial", `{"kind":"gpu","target":"g0","seconds":15}`, nil); code != 202 {
		t.Fatalf("испытание не началось: %d %s", code, body)
	}
	if code, _, _ := b.do(b.own, "POST", "/api/trial", `{"kind":"ram","seconds":5}`, nil); code != 409 {
		t.Errorf("второе испытание поверх первого: %d", code)
	}
	limit, sent := time.After(30*time.Second), false
	for {
		select {
		case <-limit:
			t.Fatal("итог не пришёл")
		case e := <-events:
			if e.Phase == "gpu" && !sent {
				sent = true
				for _, done := range []string{"false", "true"} {
					if code, body, _ := b.do(b.own, "POST", "/api/gpu", `{"trial":"`+e.Trial+`","rate":4000,"frames":500,"artifacts":0,"renderer":"ANGLE (NVIDIA, NVIDIA GeForce RTX 4070 Direct3D11 vs_5_0 ps_5_0, D3D11)","software":false,"done":`+done+`}`, nil); code != 200 {
						t.Fatalf("показания не приняты: %d %s", code, body)
					}
				}
			}
			if e.Result == nil {
				continue
			}
			if e.Result.Status != trial.Done || e.Result.GPU.Frames != 500 {
				t.Errorf("итог: %+v", e.Result)
			}
			_, body, _ := b.do(b.own, "GET", "/api/state", "", nil)
			var st core.State
			if err := json.Unmarshal([]byte(body), &st); err != nil || len(st.Trials) != 1 || st.Busy != nil {
				t.Fatalf("состояние после испытания: %v, испытаний %d", err, len(st.Trials))
			}
			for _, i := range st.Forge.Items {
				if i.ID == "g0" && (i.Last == nil || !i.Condition.Known) {
					t.Errorf("карточка видеокарты не обновилась: %+v", i)
				}
			}
			cancel()
			for range 200 {
				if d, idle := b.s.Idle(); idle && d >= 0 {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatal("сервер не заметил, что окно закрылось")
		}
	}
}

// Ключ из адреса для входа не должен оставаться в ответах.
func TestTokenStaysSecret(t *testing.T) {
	b := open(t)
	u, _ := url.Parse(b.s.URL())
	for _, p := range []string{"/", "/api/state", "/api/export"} {
		if _, body, _ := b.do(b.own, "GET", p, "", nil); strings.Contains(body, u.Query().Get("key")) {
			t.Errorf("%s выдаёт ключ", p)
		}
	}
}
