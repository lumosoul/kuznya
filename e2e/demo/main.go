// Команда demo показывает окно программы на вымышленном компьютере. Нужна для
// проверок и снимков экрана: go run ./e2e/demo -machine desktop
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"kuznya/internal/core"
	"kuznya/internal/demo"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/server"
	"kuznya/web"
)

func main() {
	name := flag.String("machine", "desktop", "компьютер: "+strings.Join(demo.Names(), ", "))
	fresh := flag.Bool("fresh", false, "как при первом запуске: без испытаний")
	flag.Parse()
	m, err := demo.New(*name)
	if err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "kuznya-demo-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	st, err := journal.Open(dir)
	if err != nil {
		log.Fatal(err)
	}
	if !*fresh {
		if err := m.Fill(st); err != nil {
			log.Fatal(err)
		}
	}
	k := core.New("проба", m, st, market.Default())
	s, err := server.New(k, web.Files())
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go k.Watch(ctx, 2*time.Second)
	go func() { _ = s.Serve() }()
	fmt.Println(s.URL())
	<-ctx.Done()
}
