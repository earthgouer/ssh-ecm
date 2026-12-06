package cli

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func newTestEditor(out *bytes.Buffer) *rawReader {
	return &rawReader{out: out, in: bufio.NewReader(strings.NewReader("")), width: 40, prompt: "> "}
}

func TestRawReaderEditing(t *testing.T) {
	var out bytes.Buffer
	r := newTestEditor(&out)

	for _, ch := range "abc" {
		r.insert(ch)
	}
	if got := string(r.buf); got != "abc" || r.pos != 3 {
		t.Fatalf("插入后应为 abc，实际 %q pos=%d", got, r.pos)
	}

	r.backspace()
	if got := string(r.buf); got != "ab" || r.pos != 2 {
		t.Fatalf("退格后应为 ab，实际 %q pos=%d", got, r.pos)
	}

	r.pos = 1
	r.deleteAt()
	if got := string(r.buf); got != "a" || r.pos != 1 {
		t.Fatalf("删除光标处应得 a，实际 %q pos=%d", got, r.pos)
	}
	r.deleteAt() // 光标已在末尾，不应 panic
	if got := string(r.buf); got != "a" {
		t.Fatalf("末尾删除应为 no-op，实际 %q", got)
	}

	r.pos = 0
	r.backspace() // 行首退格 no-op
	if got := string(r.buf); got != "a" {
		t.Fatalf("行首退格不应改内容，实际 %q", got)
	}

	r.buf = []rune("foo bar")
	r.pos = len(r.buf)
	r.deleteWord()
	if got := string(r.buf); got != "foo " {
		t.Fatalf("Ctrl-W 应删掉一个词，实际 %q", got)
	}

	if !strings.Contains(out.String(), "\x1b[K") {
		t.Errorf("每次改动都应重绘并清行，实际 %q", out.String())
	}
}

func TestRawReaderComplete(t *testing.T) {
	var out bytes.Buffer
	r := newTestEditor(&out)
	r.compl = func(line []rune, pos int) ([]string, int) { return []string{"abc/"}, 0 }
	r.buf = []rune("a")
	r.pos = 1
	r.complete()
	if got := string(r.buf); got != "abc/" || r.pos != 4 {
		t.Fatalf("唯一候选应直接补全，实际 %q pos=%d", got, r.pos)
	}

	out.Reset()
	r2 := newTestEditor(&out)
	r2.compl = func(line []rune, pos int) ([]string, int) {
		return []string{"x1", "x2"}, 0
	}
	r2.buf = []rune("x")
	r2.pos = 1
	r2.complete()
	if got := string(r2.buf); got != "x" {
		t.Fatalf("多候选应只补公共前缀，实际 %q", got)
	}
	if !strings.Contains(out.String(), "x1") || !strings.Contains(out.String(), "x2") {
		t.Errorf("多候选应列出全部，实际 %q", out.String())
	}

	out.Reset()
	r3 := newTestEditor(&out)
	r3.compl = func(line []rune, pos int) ([]string, int) { return nil, 0 }
	r3.complete()
	if !strings.Contains(out.String(), "\a") {
		t.Errorf("无候选应响铃，实际 %q", out.String())
	}
}

func TestPrintCandidatesColumns(t *testing.T) {
	var out bytes.Buffer
	r := newTestEditor(&out)
	r.width = 10
	r.printCandidates([]string{"aaaaaaaaaa", "bbbbbbbbbb", "c", "d"})
	lines := strings.Split(strings.TrimRight(out.String(), "\r\n"), "\r\n")
	if len(lines) < 2 {
		t.Fatalf("窄终端应折成多列，实际 %q", out.String())
	}
	for _, it := range []string{"aaaaaaaaaa", "bbbbbbbbbb", "c", "d"} {
		if !strings.Contains(out.String(), it) {
			t.Errorf("候选 %q 未输出，实际 %q", it, out.String())
		}
	}
}

func TestRawReaderHistory(t *testing.T) {
	var out bytes.Buffer
	r := newTestEditor(&out)
	r.addHistory("one")
	r.addHistory("two")
	r.addHistory("two")
	r.addHistory("   ")
	if len(r.history) != 2 {
		t.Fatalf("历史应去重并忽略空行，实际 %v", r.history)
	}

	r.buf = []rune("draft")
	r.pos = len(r.buf)
	r.histIdx = len(r.history)
	r.historyPrev()
	if got := string(r.buf); got != "two" {
		t.Fatalf("上翻应到 two，实际 %q", got)
	}
	r.historyPrev()
	if got := string(r.buf); got != "one" {
		t.Fatalf("再上翻应到 one，实际 %q", got)
	}
	r.historyPrev() // 到顶不再动
	if got := string(r.buf); got != "one" {
		t.Fatalf("到顶应保持 one，实际 %q", got)
	}
	r.historyNext()
	r.historyNext()
	if got := string(r.buf); got != "draft" {
		t.Fatalf("翻回底应恢复草稿，实际 %q", got)
	}
	r.historyNext() // 到底不再动
	if got := string(r.buf); got != "draft" {
		t.Fatalf("到底应保持草稿，实际 %q", got)
	}

	for i := 0; i < 250; i++ {
		r.addHistory(strings.Repeat("x", i+1))
	}
	if len(r.history) != 200 {
		t.Fatalf("历史最多保留 200 条，实际 %d", len(r.history))
	}
}

func TestRawReaderEscapeSequences(t *testing.T) {
	var out bytes.Buffer
	r := newTestEditor(&out)
	r.in = bufio.NewReader(strings.NewReader("[A"))
	r.history = []string{"prev"}
	r.histIdx = 1
	r.escape()
	if got := string(r.buf); got != "prev" {
		t.Fatalf("↑ 应翻出历史，实际 %q", got)
	}

	r2 := newTestEditor(&out)
	r2.in = bufio.NewReader(strings.NewReader("[3~"))
	r2.buf = []rune("ab")
	r2.pos = 0
	r2.escape()
	if got := string(r2.buf); got != "b" {
		t.Fatalf("Delete 键应删光标处，实际 %q", got)
	}

	r3 := newTestEditor(&out)
	r3.in = bufio.NewReader(strings.NewReader("x"))
	r3.escape() // 非法序列应安全忽略
}

func TestStringWidth(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"abc", 3},
		{"中文a", 5},
		{"", 0},
	}
	for _, tc := range cases {
		if got := stringWidth(tc.in); got != tc.want {
			t.Errorf("stringWidth(%q) = %d，期望 %d", tc.in, got, tc.want)
		}
	}
}

func TestBatchReader(t *testing.T) {
	r := newBatchReader(strings.NewReader("a\nb\n"))
	for _, want := range []string{"a", "b"} {
		got, err := r.ReadLine("> ")
		if err != nil || got != want {
			t.Fatalf("ReadLine = %q,%v，期望 %q", got, err, want)
		}
	}
	if _, err := r.ReadLine("> "); err != io.EOF {
		t.Fatalf("读完后应返回 EOF，实际 %v", err)
	}
}
