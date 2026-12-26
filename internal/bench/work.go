package bench

import (
	"bytes"
	"compress/flate"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/binary"
	"io"
)

// Work — вид нагрузки на процессор.
type Work int

const (
	Render Work = iota // трассировка лучей
	Vector             // векторная арифметика, самая горячая нагрузка
	Crypto             // шифрование и отпечатки
	Pack               // сжатие
	numWorks
)

// Works описывает нагрузки для показа владельцу.
var Works = [numWorks]struct{ ID, Name, Unit string }{
	Render: {"render", "Трассировка лучей", "млн лучей/с"},
	Vector: {"vector", "Векторная арифметика", "млрд операций/с"},
	Crypto: {"crypto", "Шифрование", "ГБ/с"},
	Pack:   {"pack", "Сжатие", "МБ/с"},
}

const (
	cryptoSize = 1 << 20
	packSize   = 192 << 10
	fmaRounds  = 1 << 18
)

// block — рабочее место одного потока: буферы выделены заранее, чтобы во
// время замера не включался сборщик мусора.
type block struct {
	sc       *scene
	gcm      cipher.AEAD
	plain    []byte
	sealed   []byte
	text     []byte
	packed   bytes.Buffer
	unpacked []byte
	fw       *flate.Writer
	fr       io.ReadCloser
}

func newBlock() *block {
	c, err := aes.NewCipher([]byte("kuznya: проверка"[:16]))
	if err != nil {
		panic(err)
	}
	b := &block{sc: traceScene(), plain: make([]byte, cryptoSize), sealed: make([]byte, 0, cryptoSize+16), text: packText(), unpacked: make([]byte, packSize+1)}
	b.gcm, _ = cipher.NewGCM(c)
	for i := range b.plain {
		b.plain[i] = byte(hash32(uint32(i / 7)))
	}
	b.packed.Grow(packSize)
	b.fw, _ = flate.NewWriter(&b.packed, 6)
	b.fr = flate.NewReader(&b.packed)
	return b
}

// packText строит текст, похожий на настоящий: слова повторяются, но не
// подряд.
func packText() []byte {
	words := []string{"сталь ", "горн ", "молот ", "закалка ", "клинок ", "эталон ", "допуск ", "износ ", "чертёж ", "металл ", "0x7f, ", "return ", "{\n", "}\n"}
	b := make([]byte, 0, packSize+32)
	for i := uint32(0); len(b) < packSize; i++ {
		h := hash32(i)
		b = append(b, words[h%uint32(len(words))]...)
		if h&0x700 == 0 {
			b = binary.LittleEndian.AppendUint32(b, h)
		}
	}
	return b[:packSize]
}

// run выполняет один блок (несколько миллисекунд) и сообщает объём работы в
// единицах Works и верность ответа.
func (b *block) run(w Work, i uint32) (float64, bool) {
	switch w {
	case Render:
		tile := i % uint32(len(traceAnswers))
		h, rays := traceBlock(b.sc, tile)
		return float64(rays) / 1e6, h == traceAnswers[tile]
	case Vector:
		s := fmaInit()
		n := uint64(fmaRounds)
		if !hasFMA {
			n >>= 5 // без аппаратной поддержки операция эмулируется
			fmaGeneric(&s, fmaStep, n)
			return float64(n) * 112 / 1e9, fold(&s) == fmaShortAnswer
		}
		fmaAsm(&s, fmaStep, n)
		return float64(n) * 112 / 1e9, fold(&s) == fmaAnswer
	case Crypto:
		var nonce [12]byte
		out := b.gcm.Seal(b.sealed[:0], nonce[:], b.plain, nil)
		sum := sha256.Sum256(out[:cryptoSize/4])
		tag := binary.LittleEndian.Uint64(out[cryptoSize:])
		return float64(cryptoSize) / 1e9, binary.LittleEndian.Uint64(sum[:]) == cryptoAnswer && tag == cryptoTag
	default:
		b.packed.Reset()
		b.fw.Reset(&b.packed)
		if _, err := b.fw.Write(b.text); err != nil || b.fw.Close() != nil {
			return 0, false
		}
		if b.fr.(flate.Resetter).Reset(&b.packed, nil) != nil {
			return 0, false
		}
		n, err := io.ReadFull(b.fr, b.unpacked)
		return float64(packSize) / 1e6, err == io.ErrUnexpectedEOF && bytes.Equal(b.unpacked[:n], b.text)
	}
}
