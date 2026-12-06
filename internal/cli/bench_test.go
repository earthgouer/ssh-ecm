package cli

import "testing"

func BenchmarkSplitArgs(b *testing.B) {
	line := "put \"/tmp/a b.txt\" /var/log/app.log"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := splitArgs(line); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseLsArgs(b *testing.B) {
	args := []string{"-lh", "--sort=time", "--reverse", "/var/log"}
	for i := 0; i < b.N; i++ {
		if _, _, err := parseLsArgs(args); err != nil {
			b.Fatal(err)
		}
	}
}
