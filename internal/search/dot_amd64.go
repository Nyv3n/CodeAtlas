package search

import "unsafe"

//go:noescape
func dotAVX2(a, b *int8, n int) int32

func cpuid(leaf, sub uint32) (eax, ebx, ecx, edx uint32)

func xgetbv() (eax, edx uint32)

// hasAVX2: the processor has AVX2 and the operating system keeps its registers.
var hasAVX2 = func() bool {
	if top, _, _, _ := cpuid(0, 0); top < 7 {
		return false
	}
	_, _, c, _ := cpuid(1, 0)
	if c&(1<<27) == 0 || c&(1<<28) == 0 { // OSXSAVE, AVX
		return false
	}
	if lo, _ := xgetbv(); lo&6 != 6 { // the system saves the XMM and YMM registers
		return false
	}
	_, b, _, _ := cpuid(7, 0)
	return b&(1<<5) != 0
}()

// dotInt8 is the sum of a[i]*b[i]; b is at least as long as a. Rows are scanned by the hundred thousand for every
// search, and the compiler does not vectorise: with AVX2 the processor takes 32 values a step.
func dotInt8(a, b []int8) int32 {
	n := len(a) &^ 31
	if !hasAVX2 || n == 0 {
		return dotPlain(a, b)
	}
	b = b[:len(a)]
	// both slices hold at least n values (b was cut to a's length above), and dotAVX2 reads exactly n of each
	return dotAVX2(unsafe.SliceData(a), unsafe.SliceData(b), n) + dotPlain(a[n:], b[n:]) //nolint:gosec // G103: see above
}
