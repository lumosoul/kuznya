package core

import (
	"context"
	"sync"
	"time"

	"kuznya/internal/hw"
)

const (
	historyLife = 10 * time.Minute // потом журнал перечитывается
	historyTime = 2 * time.Minute  // дольше его ждать нет смысла
)

// history — журнал включений. Он читается в стороне: остальное готово намного
// раньше, и показать его можно сразу.
type history struct {
	load func(context.Context) ([]hw.Session, error)
	late func() // вызывается, если кто-то не дождался журнала, а теперь он готов

	mu     sync.Mutex
	val    []hw.Session
	err    error
	at     time.Time     // когда прочитан
	stale  bool          // нужно перечитать
	busy   chan struct{} // закроется, когда чтение закончится
	missed bool          // кто-то ушёл без журнала
}

func (h *history) drop() {
	h.mu.Lock()
	h.stale = true
	h.mu.Unlock()
}

// get возвращает журнал и сообщает, прочитан ли он. Ждёт только первого
// чтения и не дольше wait (ноль — сколько понадобится): устаревший журнал
// отдаётся сразу, а новый тем временем читается.
func (h *history) get(ctx context.Context, wait time.Duration) ([]hw.Session, bool, error) {
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busy == nil && (h.at.IsZero() || h.stale || time.Since(h.at) > historyLife) {
		h.busy, h.stale = make(chan struct{}), false
		go h.read(h.busy)
	}
	if busy := h.busy; busy != nil && h.at.IsZero() {
		h.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
		}
		h.mu.Lock()
	}
	h.missed = h.missed || h.at.IsZero()
	return h.val, !h.at.IsZero(), h.err
}

func (h *history) read(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), historyTime)
	defer cancel()
	v, err := h.load(ctx)
	h.mu.Lock()
	if err == nil || h.at.IsZero() || h.err != nil { // лучше чуть устаревший журнал, чем никакого
		h.val, h.err = v, err
	}
	h.at, h.busy = time.Now(), nil
	missed := h.missed
	h.missed = false
	h.mu.Unlock()
	close(done)
	if missed {
		h.late()
	}
}
