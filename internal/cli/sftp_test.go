package cli

import (
	"strings"
	"testing"
)

func TestResumeOffset(t *testing.T) {
	cases := []struct {
		name    string
		have    int64
		total   int64
		offset  int64
		done    bool
		wantErr bool
	}{
		{"没有已有内容", 0, 100, 0, false, false},
		{"已有负数按零处理", -5, 100, 0, false, false},
		{"已有部分", 40, 100, 40, false, false},
		{"已完整", 100, 100, 0, true, false},
		{"已有比完整大", 120, 100, 0, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			offset, done, err := resumeOffset(tc.have, tc.total)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "还大") {
					t.Fatalf("应报越界错误，实际 %v", err)
				}
				return
			}
			if err != nil || offset != tc.offset || done != tc.done {
				t.Fatalf("resumeOffset(%d,%d) = %d,%v,%v，期望 %d,%v", tc.have, tc.total, offset, done, err, tc.offset, tc.done)
			}
		})
	}
}
