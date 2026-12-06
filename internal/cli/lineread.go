package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// errInterrupted 表示用户按下 Ctrl-C 取消了当前输入。
var errInterrupted = errors.New("输入已取消")

// lineReader 抽象"读一行"：终端用 raw 行编辑器，管道/文件用 bufio。
type lineReader interface {
	ReadLine(prompt string) (string, error)
}

type batchReader struct {
	sc *bufio.Scanner
}

func newBatchReader(in io.Reader) lineReader {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &batchReader{sc: sc}
}

func (b *batchReader) ReadLine(string) (string, error) {
	if !b.sc.Scan() {
		if err := b.sc.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return b.sc.Text(), nil
}

// completionFunc 根据当前行与光标位置返回候选，以及替换起点。
type completionFunc func(line []rune, pos int) (matches []string, start int)

// rawReader 提供行编辑：Tab 补全、上下键历史、左右移动、退格等。
type rawReader struct {
	f      *os.File
	out    io.Writer
	in     *bufio.Reader
	width  int
	compl  completionFunc
	prompt string

	buf     []rune
	pos     int
	history []string
	histIdx int
	saved   string
}

func newRawReader(f *os.File, out io.Writer, compl completionFunc) *rawReader {
	width := 80
	if of, ok := out.(*os.File); ok {
		if w, _, err := term.GetSize(int(of.Fd())); err == nil && w > 0 {
			width = w
		}
	}
	return &rawReader{f: f, out: out, in: bufio.NewReader(f), width: width, compl: compl}
}

func (r *rawReader) ReadLine(prompt string) (string, error) {
	state, err := term.MakeRaw(int(r.f.Fd()))
	if err != nil {
		return "", fmt.Errorf("切换终端原始模式失败：%w", err)
	}
	defer term.Restore(int(r.f.Fd()), state)

	r.prompt = prompt
	r.buf = nil
	r.pos = 0
	r.histIdx = len(r.history)
	r.saved = ""
	r.render()

	for {
		ch, _, err := r.in.ReadRune()
		if err != nil {
			if err == io.EOF {
				fmt.Fprint(r.out, "\r\n")
				return "", io.EOF
			}
			return "", err
		}
		switch ch {
		case '\r', '\n':
			fmt.Fprint(r.out, "\r\n")
			line := string(r.buf)
			r.addHistory(line)
			return line, nil
		case 0x03: // Ctrl-C
			fmt.Fprint(r.out, "^C\r\n")
			return "", errInterrupted
		case 0x04: // Ctrl-D
			if len(r.buf) == 0 {
				fmt.Fprint(r.out, "\r\n")
				return "", io.EOF
			}
			r.deleteAt()
		case 0x7f, 0x08: // Backspace
			r.backspace()
		case 0x09: // Tab
			r.complete()
		case 0x1b: // ESC 序列
			r.escape()
		case 0x01: // Ctrl-A
			r.pos = 0
			r.render()
		case 0x05: // Ctrl-E
			r.pos = len(r.buf)
			r.render()
		case 0x0b: // Ctrl-K
			r.buf = r.buf[:r.pos]
			r.render()
		case 0x15: // Ctrl-U
			r.buf = append([]rune{}, r.buf[r.pos:]...)
			r.pos = 0
			r.render()
		case 0x17: // Ctrl-W
			r.deleteWord()
		default:
			if ch >= 0x20 && ch != 0x7f {
				r.insert(ch)
			}
		}
	}
}

func (r *rawReader) render() {
	back := 0
	for _, ch := range r.buf[r.pos:] {
		back += runeWidth(ch)
	}
	fmt.Fprintf(r.out, "\r\x1b[K%s%s", r.prompt, string(r.buf))
	if back > 0 {
		fmt.Fprintf(r.out, "\x1b[%dD", back)
	}
}

func (r *rawReader) insert(ch rune) {
	r.buf = append(r.buf, 0)
	copy(r.buf[r.pos+1:], r.buf[r.pos:])
	r.buf[r.pos] = ch
	r.pos++
	r.render()
}

func (r *rawReader) backspace() {
	if r.pos == 0 {
		return
	}
	r.buf = append(r.buf[:r.pos-1], r.buf[r.pos:]...)
	r.pos--
	r.render()
}

func (r *rawReader) deleteAt() {
	if r.pos >= len(r.buf) {
		return
	}
	r.buf = append(r.buf[:r.pos], r.buf[r.pos+1:]...)
	r.render()
}

func (r *rawReader) deleteWord() {
	for r.pos > 0 && r.buf[r.pos-1] == ' ' {
		r.buf = append(r.buf[:r.pos-1], r.buf[r.pos:]...)
		r.pos--
	}
	for r.pos > 0 && r.buf[r.pos-1] != ' ' {
		r.buf = append(r.buf[:r.pos-1], r.buf[r.pos:]...)
		r.pos--
	}
	r.render()
}

func (r *rawReader) complete() {
	if r.compl == nil {
		return
	}
	matches, start := r.compl(r.buf, r.pos)
	if len(matches) == 0 {
		fmt.Fprint(r.out, "\a")
		return
	}
	common := commonPrefix(matches)
	tail := append([]rune{}, r.buf[r.pos:]...)
	repl := []rune(common)
	r.buf = append(append(append([]rune{}, r.buf[:start]...), repl...), tail...)
	r.pos = start + len(repl)
	if len(matches) > 1 {
		r.render()
		fmt.Fprint(r.out, "\r\n")
		r.printCandidates(matches)
	}
	r.render()
}

func (r *rawReader) printCandidates(items []string) {
	maxw := 0
	for _, it := range items {
		if w := stringWidth(it); w > maxw {
			maxw = w
		}
	}
	colw := maxw + 2
	cols := r.width / colw
	if cols < 1 {
		cols = 1
	}
	if cols > len(items) {
		cols = len(items)
	}
	rows := (len(items) + cols - 1) / cols
	for row := 0; row < rows; row++ {
		var b strings.Builder
		for col := 0; col < cols; col++ {
			idx := row*cols + col
			if idx >= len(items) {
				break
			}
			b.WriteString(items[idx])
			if col < cols-1 {
				b.WriteString(strings.Repeat(" ", colw-stringWidth(items[idx])))
			}
		}
		fmt.Fprintf(r.out, "%s\r\n", strings.TrimRight(b.String(), " "))
	}
}

func (r *rawReader) escape() {
	b1, err := r.in.ReadByte()
	if err != nil || (b1 != '[' && b1 != 'O') {
		return
	}
	b2, err := r.in.ReadByte()
	if err != nil {
		return
	}
	switch b2 {
	case 'A':
		r.historyPrev()
	case 'B':
		r.historyNext()
	case 'C':
		if r.pos < len(r.buf) {
			r.pos++
			r.render()
		}
	case 'D':
		if r.pos > 0 {
			r.pos--
			r.render()
		}
	case 'H':
		r.pos = 0
		r.render()
	case 'F':
		r.pos = len(r.buf)
		r.render()
	case '3':
		if b3, err := r.in.ReadByte(); err == nil && b3 == '~' {
			r.deleteAt()
		}
	}
}

func (r *rawReader) historyPrev() {
	if len(r.history) == 0 || r.histIdx == 0 {
		return
	}
	if r.histIdx == len(r.history) {
		r.saved = string(r.buf)
	}
	r.histIdx--
	r.setBuf(r.history[r.histIdx])
}

func (r *rawReader) historyNext() {
	if r.histIdx >= len(r.history) {
		return
	}
	r.histIdx++
	if r.histIdx == len(r.history) {
		r.setBuf(r.saved)
		return
	}
	r.setBuf(r.history[r.histIdx])
}

func (r *rawReader) setBuf(s string) {
	r.buf = []rune(s)
	r.pos = len(r.buf)
	r.render()
}

func (r *rawReader) addHistory(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	if n := len(r.history); n > 0 && r.history[n-1] == line {
		return
	}
	r.history = append(r.history, line)
	if len(r.history) > 200 {
		r.history = r.history[len(r.history)-200:]
	}
}

func stringWidth(s string) int {
	w := 0
	for _, ch := range s {
		w += runeWidth(ch)
	}
	return w
}
