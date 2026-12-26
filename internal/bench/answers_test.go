package bench

import (
	"crypto/sha256"
	"encoding/binary"
	"flag"
	"fmt"
	"go/format"
	"os"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "записать известные ответы заново")

// TestAnswers сверяет каждую нагрузку с записанным ответом.
func TestAnswers(t *testing.T) {
	b := newBlock()
	long, short := fmaInit(), fmaInit()
	fmaGeneric(&long, fmaStep, fmaRounds)
	fmaGeneric(&short, fmaStep, fmaRounds>>5)
	var nonce [12]byte
	out := b.gcm.Seal(nil, nonce[:], b.plain, nil)
	sum := sha256.Sum256(out[:cryptoSize/4])
	if *update {
		var s strings.Builder
		s.WriteString("package bench\n\n// Заранее известные ответы. Получены командой\n// go test ./internal/bench -run Answers -update\n// и одинаковы на всех процессорах.\n\nconst (\n")
		fmt.Fprintf(&s, "fmaAnswer uint64 = %#x\nfmaShortAnswer uint64 = %#x\ncryptoAnswer uint64 = %#x\ncryptoTag uint64 = %#x\n)\n\nvar traceAnswers = [64]uint64{\n",
			fold(&long), fold(&short), binary.LittleEndian.Uint64(sum[:]), binary.LittleEndian.Uint64(out[cryptoSize:]))
		for i := range uint32(64) {
			h, _ := traceBlock(b.sc, i)
			fmt.Fprintf(&s, "%#016x,", h)
			if i%4 == 3 {
				s.WriteString("\n")
			}
		}
		s.WriteString("}\n")
		src, err := format.Source([]byte(s.String()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("answers.go", src, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Skip("ответы записаны")
	}
	for w := range numWorks {
		n := uint32(3)
		if w == Render {
			n = 64
		}
		for i := range n {
			start := clock()
			amount, ok := b.run(w, i)
			if !ok {
				t.Errorf("%s, блок %d: ответ не совпал", Works[w].Name, i)
			}
			if i < 2 {
				d := (clock() - start)
				t.Logf("%s: блок за %v, %.1f %s на поток", Works[w].Name, d.Round(10*time.Microsecond), amount/d.Seconds(), Works[w].Unit)
			}
		}
	}
}

// Одна неверная операция обязана изменить ответ.
func TestErrorIsVisible(t *testing.T) {
	good, bad := fmaInit(), fmaInit()
	fmaGeneric(&good, fmaStep, 1000)
	fmaGeneric(&bad, fmaStep, 400)
	bad[17] *= 1 + 1.0/(1<<52) // последний разряд одного числа
	fmaGeneric(&bad, fmaStep, 600)
	if fold(&good) == fold(&bad) {
		t.Error("ошибка в одном разряде осталась незамеченной")
	}
	b := newBlock()
	b.text = append([]byte(nil), b.text...)
	b.plain[12345] ^= 1
	if _, ok := b.run(Crypto, 0); ok {
		t.Error("ошибка в одном бите осталась незамеченной")
	}
}
