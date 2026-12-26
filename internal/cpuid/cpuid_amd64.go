// Package cpuid читает сведения, которые процессор x86 сообщает о себе сам.
package cpuid

import (
	"encoding/binary"
	"strings"
)

func query(eax, ecx uint32) (a, b, c, d uint32)

// Clocks возвращает базовую и предельную частоты в МГц из листа 0x16. Их
// заполняет Intel начиная со Skylake; у AMD и в виртуальных машинах — нули.
func Clocks() (base, boost int) {
	n, _, _, _ := query(0, 0)
	if n < 0x16 {
		return 0, 0
	}
	a, b, _, _ := query(0x16, 0)
	return int(a & 0xffff), int(b & 0xffff)
}

// Brand возвращает торговое имя процессора.
func Brand() string {
	n, _, _, _ := query(0x80000000, 0)
	if n < 0x80000004 {
		return ""
	}
	var s []byte
	for i := uint32(0x80000002); i <= 0x80000004; i++ {
		a, b, c, d := query(i, 0)
		for _, v := range []uint32{a, b, c, d} {
			s = binary.LittleEndian.AppendUint32(s, v)
		}
	}
	return strings.TrimSpace(strings.TrimRight(string(s), "\x00"))
}
