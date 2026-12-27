package cli

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/ecm/ssh-ecm/internal/config"
)

// render 在非终端下会退化为 100x24 的默认尺寸，输出是确定的，可以直接断言。
func newTestPicker(buf *bytes.Buffer, entries ...config.ServerEntry) *serverPicker {
	p := &serverPicker{
		all: entries,
		out: bufio.NewWriter(buf),
	}
	p.applyFilter()
	return p
}

func TestRenderNormal(t *testing.T) {
	var buf bytes.Buffer
	p := newTestPicker(&buf,
		config.ServerEntry{Alias: "web1", Target: "10.20.30.40", SuUser: "app", Note: "生产 web 前端"},
		config.ServerEntry{Alias: "db1", Target: "db-01", Note: "数据库"},
	)
	p.width, p.height = 80, 12
	p.cursor = 1
	p.render()
	p.out.Flush()

	got := buf.String()
	for _, want := range []string{"选择服务器", "共 2 台", "别名", "目标", "跳板", "标签", "备注", "> db1", "第 2/2 台", "/ 过滤"} {
		if !strings.Contains(got, want) {
			t.Errorf("输出缺少 %q：\n%s", want, got)
		}
	}
	if strings.Contains(got, "过滤: ") {
		t.Errorf("没有过滤词时不应显示过滤行：\n%s", got)
	}
}

func TestRenderFiltered(t *testing.T) {
	var buf bytes.Buffer
	p := newTestPicker(&buf,
		config.ServerEntry{Alias: "web1", Target: "10.20.30.40", Note: "生产 web 前端"},
		config.ServerEntry{Alias: "db1", Target: "db-01", Note: "数据库"},
	)
	p.width, p.height = 80, 12
	p.filter = []rune("db")
	p.filtering = true
	p.applyFilter()
	p.render()
	p.out.Flush()

	got := buf.String()
	for _, want := range []string{"过滤: db", "匹配 1 台", "> db1", "输入关键字过滤", "空格分隔"} {
		if !strings.Contains(got, want) {
			t.Errorf("输出缺少 %q：\n%s", want, got)
		}
	}
	if strings.Contains(got, "web1") {
		t.Errorf("过滤后不应显示 web1：\n%s", got)
	}
}

func TestRenderNoMatch(t *testing.T) {
	var buf bytes.Buffer
	p := newTestPicker(&buf, config.ServerEntry{Alias: "web1", Target: "10.20.30.40"})
	p.width, p.height = 80, 12
	p.filter = []rune("zzz")
	p.filtering = true
	p.applyFilter()
	p.render()
	p.out.Flush()

	got := buf.String()
	for _, want := range []string{"匹配 0 台", "过滤: zzz", "（无匹配", "Esc 清除"} {
		if !strings.Contains(got, want) {
			t.Errorf("输出缺少 %q：\n%s", want, got)
		}
	}
}

// 每帧的输出行数不能超过终端高度，否则会在终端里滚动错位。
func TestRenderLineCountFitsHeight(t *testing.T) {
	var buf bytes.Buffer
	p := newTestPicker(&buf,
		config.ServerEntry{Alias: "a1", Target: "1.1.1.1"},
		config.ServerEntry{Alias: "a2", Target: "1.1.1.2"},
	)
	p.width, p.height = 80, 12
	p.render()
	p.out.Flush()

	lines := strings.Count(buf.String(), "\r\n") + 1
	if lines > p.height {
		t.Fatalf("输出了 %d 行，超过终端高度 %d", lines, p.height)
	}
}

// 选择器要按终端宽度自适应：铺满整行，长别名不被固定宽度截断，窄屏隐藏次要列。
func TestPickerLayoutAdaptsToTerminalWidth(t *testing.T) {
	entries := []config.ServerEntry{
		{Alias: "a-very-long-alias", Target: "10.20.30.40", SuUser: "deploy", Jump: "bastion-1",
			Note: "生产环境 web 前端", Tags: []string{"prod", "web"}},
		{Alias: "db1", Target: "db-01", Note: "数据库", Tags: []string{"mysql"}},
	}

	for _, width := range []int{30, 60, 80, 120, 160} {
		p := &serverPicker{all: entries, width: width}
		p.applyFilter()
		p.buildLayout()
		p.width = width
		// 表头和行都必须正好占用 width 列（fitWidth 补空格，不会溢出）。
		if got := displayWidth(p.formatHeader()); got != width {
			t.Errorf("宽 %d：表头占 %d 列", width, got)
		}
		if got := displayWidth(p.formatRow(0)); got != width {
			t.Errorf("宽 %d：行占 %d 列", width, got)
		}
		if width >= 80 {
			header := p.formatHeader()
			for _, want := range []string{"别名", "目标", "su", "跳板", "标签", "备注"} {
				if !strings.Contains(header, want) {
					t.Errorf("宽 %d：表头缺少列 %q：%q", width, want, header)
				}
			}
			// 宽度足够时长别名完整显示，而不是被固定列宽截断。
			for _, want := range []string{"a-very-long-alias", "bastion-1", "prod;web", "生产环境 web 前端"} {
				if row := p.formatRow(0); !strings.Contains(row, want) {
					t.Errorf("宽 %d：行内容缺少 %q：%q", width, want, row)
				}
			}
		}
	}

	// 窄屏按优先级隐藏备注、标签等次要列，但核心列仍在。
	p := &serverPicker{all: entries, width: 22}
	p.applyFilter()
	p.buildLayout()
	header := p.formatHeader()
	if !strings.Contains(header, "别名") || !strings.Contains(header, "目标") {
		t.Errorf("窄屏仍应显示别名和目标：%q", header)
	}
	if strings.Contains(header, "备注") && strings.Contains(header, "标签") {
		t.Errorf("宽 22 时应隐藏部分次要列：%q", header)
	}
}

// 宽度富余时应尽量把空间分给备注列，让长备注完整展示。
func TestPickerLayoutGivesExtraWidthToNote(t *testing.T) {
	entries := []config.ServerEntry{
		{Alias: "web1", Target: "10.0.0.1", Note: strings.Repeat("备", 80), Tags: []string{"prod"}},
	}
	p := &serverPicker{all: entries, width: 100}
	p.applyFilter()
	p.buildLayout()
	if got := displayWidth(p.formatRow(0)); got != 100 {
		t.Fatalf("行应铺满 100 列，实际 %d", got)
	}
	noteWidth := 0
	for i, col := range p.cols {
		if col.key == "note" {
			noteWidth = p.widths[i]
		}
	}
	if noteWidth < 60 {
		t.Errorf("备注列应拿到富余空间，实际宽度 %d", noteWidth)
	}
}
