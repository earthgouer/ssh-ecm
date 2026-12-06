package term

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCastWriter(t *testing.T) {
	var buf bytes.Buffer
	cw := newCastWriter(&buf, 120, 40)
	if _, err := cw.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}

	sc := bufio.NewScanner(strings.NewReader(buf.String()))
	if !sc.Scan() {
		t.Fatalf("缺少 header")
	}
	var header map[string]any
	if err := json.Unmarshal(sc.Bytes(), &header); err != nil {
		t.Fatalf("header 不是 JSON：%v", err)
	}
	if header["version"].(float64) != 2 || header["width"].(float64) != 120 {
		t.Errorf("header 字段错误：%v", header)
	}

	if !sc.Scan() {
		t.Fatalf("缺少事件行")
	}
	var ev []any
	if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
		t.Fatalf("事件不是 JSON：%v", err)
	}
	if len(ev) != 3 || ev[0] != "o" || ev[2] != "hello" {
		t.Errorf("事件格式错误：%v", ev)
	}
}
