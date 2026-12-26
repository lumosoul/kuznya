package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"kuznya/internal/demo"
	"kuznya/internal/hw"
	"kuznya/internal/journal"
	"kuznya/internal/market"
	"kuznya/internal/trial"
)

func open(t *testing.T, machine, dir string) (*Core, *demo.Machine, *journal.Store) {
	t.Helper()
	m, err := demo.New(machine)
	if err != nil {
		t.Fatal(err)
	}
	st, err := journal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New("проба", m, st, market.Default()), m, st
}

// Любой компьютер превращается в предметы: и до испытаний, и после.
func TestStateOfEveryMachine(t *testing.T) {
	for _, name := range demo.Names() {
		k, m, st := open(t, name, t.TempDir())
		for _, tested := range []bool{false, true} {
			if tested {
				for _, r := range m.Trials {
					if err := st.AddTrial(r); err != nil {
						t.Fatal(err)
					}
				}
			}
			s, err := k.State(context.Background())
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if x := string(b); strings.Contains(x, "NaN") || strings.Contains(x, "Inf") {
				t.Errorf("%s: в данных нечисло", name)
			}
			want := 2 + len(m.Inv.GPUs) + len(m.Inv.Disks) + len(m.Inv.Batteries)
			if len(s.Forge.Items) != want || s.Forge.System.Name == "" {
				t.Errorf("%s: предметов %d, ожидалось %d", name, len(s.Forge.Items), want)
			}
			for _, i := range append(s.Forge.Items, s.Forge.System) {
				if i.Rating == nil && i.RatingGap == "" {
					t.Errorf("%s, %s: место на рынке неизвестно, и не сказано почему", name, i.Slot)
				}
				if !i.Condition.Known && i.ConditionGap == "" {
					t.Errorf("%s, %s: состояние неизвестно, и не сказано почему", name, i.Slot)
				}
				if i.Condition.Known && (i.Condition.Percent < 0 || i.Condition.Percent > 100 || i.Condition.GradeName == "") {
					t.Errorf("%s, %s: состояние %+v", name, i.Slot, i.Condition)
				}
			}
			if len(s.Rules.Class) != 7 || len(s.Rules.Rarity) != 6 || len(s.Rules.Grade) != 6 {
				t.Errorf("%s: правила неполны: %+v", name, s.Rules)
			}
		}
	}
}

// Новые испытания впереди, а окну их отдаётся не больше, чем оно показывает.
func TestTrialsNewestFirst(t *testing.T) {
	k, _, st := open(t, "vm", t.TempDir())
	for i := range trialsShown + 5 {
		_ = st.AddTrial(trial.Result{ID: string(rune('а' + i%30)), Kind: trial.Full, Status: trial.Done, Seconds: float64(i), Time: time.Now()})
	}
	s, err := k.State(context.Background())
	if err != nil || len(s.Trials) != trialsShown || s.Trials[0].Seconds != trialsShown+4 {
		t.Errorf("%v: %d испытаний, первое %v", err, len(s.Trials), s.Trials[0].Seconds)
	}
}

// Статистику пишет только одна копия программы, иначе часы удвоятся.
func TestOnlyOneCollector(t *testing.T) {
	dir := t.TempDir()
	a, _, sa := open(t, "desktop", dir)
	b, _, sb := open(t, "desktop", dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	go func() { a.Watch(ctx, 450*time.Millisecond); done <- true }()
	time.Sleep(300 * time.Millisecond)
	go func() { b.Watch(ctx, 450*time.Millisecond); done <- true }()
	time.Sleep(2500 * time.Millisecond)
	cancel()
	<-done
	<-done
	if len(sa.Hours()) == 0 {
		t.Error("первая копия ничего не записала")
	}
	if n := len(sb.Hours()); n != 0 {
		t.Errorf("вторая копия тоже пишет: %d", n)
	}
	if again, err := journal.Open(dir); err != nil || len(again.Hours()) == 0 {
		t.Errorf("после перезапуска статистики нет: %v", err)
	}
}

// Сбой повторного опроса не стирает уже известное железо.
func TestCacheKeepsLastGoodValue(t *testing.T) {
	n := 0
	c := cached[hw.Inventory]{life: time.Millisecond, load: func(context.Context) (hw.Inventory, error) {
		if n++; n > 1 {
			return hw.Inventory{}, errors.New("датчики молчат")
		}
		return hw.Inventory{CPU: hw.CPU{Name: "первый"}}, nil
	}}
	for range 3 {
		v, err := c.get(context.Background())
		if err != nil || v.CPU.Name != "первый" {
			t.Fatalf("%v, %q", err, v.CPU.Name)
		}
		time.Sleep(3 * time.Millisecond)
	}
	if n != 3 {
		t.Errorf("опросов %d вместо 3", n)
	}
	bad := cached[int]{load: func(context.Context) (int, error) { return 0, errors.New("нет") }}
	if _, err := bad.get(context.Background()); err == nil {
		t.Error("ошибка первого опроса скрыта")
	}
}

// Окно не ждёт журнал включений: показывает остальное, а об истории узнаёт,
// когда она прочитана.
func TestHistoryDoesNotHoldWindow(t *testing.T) {
	gate, late := make(chan struct{}), make(chan bool, 4)
	reads := 0
	var fail error
	h := history{late: func() { late <- true }, load: func(context.Context) ([]hw.Session, error) {
		reads++
		<-gate
		return []hw.Session{{Wake: true}}, fail
	}}
	if ss, read, err := h.get(t.Context(), time.Millisecond); read || err != nil || ss != nil {
		t.Fatalf("журнала ещё нет: %v, %v, %v", ss, read, err)
	}
	close(gate)
	select {
	case <-late:
	case <-time.After(5 * time.Second):
		t.Fatal("о готовом журнале никто не сообщил")
	}
	if ss, read, err := h.get(t.Context(), 0); !read || err != nil || len(ss) != 1 || reads != 1 {
		t.Fatalf("%v, %v, %v, чтений %d", ss, read, err, reads)
	}
	// Прежний журнал отдаётся сразу, а сбой перечитывания его не стирает.
	gate, fail = make(chan struct{}), errors.New("журнал занят")
	h.drop()
	if ss, read, err := h.get(t.Context(), 0); !read || err != nil || len(ss) != 1 {
		t.Fatalf("прежний журнал: %v, %v, %v", ss, read, err)
	}
	close(gate)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		h.mu.Lock()
		busy := h.busy != nil
		h.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("журнал не перечитан")
		}
	}
	if ss, _, err := h.get(t.Context(), 0); err != nil || len(ss) != 1 || reads != 2 {
		t.Errorf("после сбоя: %v, %v, чтений %d", ss, err, reads)
	}
	if len(late) > 0 {
		t.Error("окно зря перерисовано: журнал у него уже был")
	}
}

// Получатель, который перестал читать события, не останавливает испытание.
func TestStuckSubscriber(t *testing.T) {
	k, _, _ := open(t, "vm", t.TempDir())
	_, stop := k.Subscribe(true)
	defer stop()
	ended := make(chan bool)
	go func() {
		for range 1000 {
			k.publish(Message{"sample", 1})
		}
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("рассылка остановилась")
	}
}
