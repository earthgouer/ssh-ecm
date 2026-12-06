package progress

import (
	"io"
	"testing"
)

func BenchmarkMeterWrite(b *testing.B) {
	m := New(io.Discard, "bench", 1<<30, false)
	buf := make([]byte, 32*1024)
	b.SetBytes(int64(len(buf)))
	for i := 0; i < b.N; i++ {
		if _, err := m.Write(buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHumanBytes(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = HumanBytes(int64(i) * 1024)
	}
}
