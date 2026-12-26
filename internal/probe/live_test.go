package probe

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// TestLive опрашивает настоящий компьютер. Запуск: KUZNYA_LIVE=1 go test -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("KUZNYA_LIVE") == "" {
		t.Skip("нужен KUZNYA_LIVE=1")
	}
	p := New()
	start := time.Now()
	inv, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(inv, "", " ")
	t.Logf("%s\nза %v", b, time.Since(start))
	p.Sample(context.Background())
	time.Sleep(time.Second)
	start = time.Now()
	s := p.Sample(context.Background())
	b, _ = json.Marshal(s)
	t.Logf("%s\nза %v", b, time.Since(start))
	ss, err := p.Sessions(context.Background())
	t.Logf("сеансов %d, %v", len(ss), err)
	for i, x := range ss {
		if i > len(ss)-4 {
			t.Logf("%v — %v (%v)", x.Start.Format(time.DateTime), x.End.Format(time.DateTime), x.Duration().Round(time.Minute))
		}
	}
}
