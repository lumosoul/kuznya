// Кузня показывает компьютер как снаряжение героя: класс и редкость деталей
// по месту на рынке, состояние — по отличию от заводского эталона.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"kuznya/internal/autostart"
	"kuznya/internal/core"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/probe"
	"kuznya/internal/trial"
)

// version подставляется при сборке.
var version = "разработка"

const help = `Кузня показывает компьютер как снаряжение героя.

Запуск без команды открывает окно программы.

Команды:
  scan                  показать детали: класс, редкость и состояние
  trial <что>           испытать: cpu, ram, disk, full (всё сразу) или all
                        (по очереди); видеоядро испытывается только в окне
  collect               собирать статистику в фоне, пока не остановят
  version               версия программы

Параметры:
  --json                вывести данные в формате JSON (scan, trial)
  --seconds <число>     длительность нагрузки (trial)
  --disk <код>          какой накопитель испытать (trial disk)

Команда trial завершается с кодом 1, если испытание прервалось или нашло
ошибки.
`

// errTrial — испытание не пройдено. Подробности к этому времени уже напечатаны,
// остаётся вернуть код выхода.
var errTrial = errors.New("испытание не пройдено")

func main() {
	prepareConsole()
	if relaunch() {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, errTrial) {
			fmt.Fprintln(os.Stderr, "Ошибка: "+err.Error())
			showError(err)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, errs io.Writer) error {
	cmd := ""
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	fl := flag.NewFlagSet("kuznya", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	asJSON := fl.Bool("json", false, "")
	seconds := fl.Int("seconds", 0, "")
	disk := fl.String("disk", "", "")
	what := ""
	if cmd == "trial" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		what, args = args[0], args[1:]
	}
	switch cmd {
	case "help", "-h", "--help", "-help":
		fmt.Fprint(out, help)
		return nil
	case "version", "--version", "-version":
		fmt.Fprintf(out, "Кузня %s, %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	}
	if err := fl.Parse(args); err != nil || fl.NArg() > 0 {
		return errors.New("непонятные параметры. Список команд: kuznya help")
	}
	dir, err := journal.Dir()
	if err != nil {
		return err
	}
	store, err := journal.Open(dir)
	if err != nil {
		return err
	}
	k := core.New(version, probe.New(), store, market.Default())
	switch cmd {
	case "":
		return openWindow(ctx, k, dir)
	case "scan":
		st, err := k.State(ctx)
		if ctx.Err() != nil {
			return errors.New("осмотр прерван")
		}
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(out, st)
		}
		printForge(out, st)
		return nil
	case "trial":
		return runTrials(ctx, k, what, *seconds, *disk, *asJSON, out, errs)
	case "collect":
		return collect(ctx, k, store)
	}
	return fmt.Errorf("нет команды %q. Список команд: kuznya help", cmd)
}

func printJSON(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

// collect собирает статистику в фоне. Если его запустила система при входе, а
// владелец потом выключил сбор, программа завершается сама.
func collect(ctx context.Context, k *core.Core, store *journal.Store) error {
	free, ok := store.Lock("collector")
	if !ok {
		return nil // сборщик уже работает
	}
	defer free()
	lowPriority()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if autostart.Enabled() {
		go func() {
			for autostart.Enabled() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
			cancel()
		}()
	}
	k.Watch(ctx, 15*time.Second)
	return nil
}

var defaultSeconds = map[trial.Kind]int{trial.CPU: 60, trial.RAM: 30, trial.Disk: 10, trial.Full: 120}

func runTrials(ctx context.Context, k *core.Core, what string, seconds int, disk string, asJSON bool, out, errs io.Writer) error {
	var list []trial.Options
	switch kind := trial.Kind(what); kind {
	case trial.CPU, trial.RAM, trial.Disk, trial.Full:
		list = []trial.Options{{Kind: kind, Target: disk}}
	case "all":
		list = []trial.Options{{Kind: trial.CPU}, {Kind: trial.RAM}, {Kind: trial.Disk}}
	case trial.GPU:
		return trial.ErrWindow
	default:
		return errors.New("что испытать? Возможны cpu, ram, disk, full и all")
	}
	var done []trial.Result
	var verdict error
	for _, o := range list {
		o.Seconds = seconds
		if o.Seconds <= 0 {
			o.Seconds = defaultSeconds[o.Kind]
		}
		msgs, stop := k.Subscribe(false)
		progress := newProgress(errs)
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			for m := range msgs {
				e, ok := m.Data.(trial.Event)
				if !ok {
					continue
				}
				progress.show(e)
				if e.Result != nil {
					return
				}
			}
		}()
		r, err := k.Run(ctx, o)
		if err != nil {
			stop()
			return err
		}
		<-finished
		stop()
		done = append(done, r)
		if r.Status != trial.Done || r.Faults() > 0 {
			verdict = errTrial
		}
		// Остановил владелец или сработала защита: остальное не испытываем.
		// Сбой одного испытания другим не мешает.
		if r.Status == trial.Stopped || r.Status == trial.Overheat {
			break
		}
	}
	if asJSON {
		return errors.Join(printJSON(out, done), verdict)
	}
	st, err := k.State(context.WithoutCancel(ctx))
	if err != nil {
		return err
	}
	printTrials(out, st, done)
	return verdict
}
