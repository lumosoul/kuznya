package bench

import "unsafe"

// alignedWords выделяет n слов по адресу, кратному 4096: это нужно и записи
// мимо кэша, и прямому вводу-выводу.
func alignedWords(n int) []uint64 {
	b := make([]uint64, n+512)
	off := int(-uintptr(unsafe.Pointer(&b[0]))&4095) / 8
	return b[off : off+n : off+n]
}

func alignedBytes(n int) []byte {
	w := alignedWords((n + 7) / 8)
	return unsafe.Slice((*byte)(unsafe.Pointer(&w[0])), n)
}
