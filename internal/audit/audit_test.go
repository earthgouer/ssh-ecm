package audit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoggerWritesJSONL(t *testing.T) {
	dir := t.TempDir()
	log := New(filepath.Join(dir, "sub", "audit.jsonl"))
	if !log.Enabled() {
		t.Fatalf("应启用")
	}
	if err := log.Log(Event{Action: "login", Target: "web1", IP: "10.0.0.1", Port: 22, Jump: "bastion", OK: true}); err != nil {
		t.Fatal(err)
	}
	if err := log.Log(Event{Action: "get", Target: "web1", Detail: "/var/log/a.log", Bytes: 1024, OK: false, Err: "timeout"}); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(filepath.Join(dir, "sub", "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	lines := 0
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatalf("非法 JSON：%v", err)
		}
		if rec["time"] == "" || rec["action"] == "" {
			t.Errorf("缺少基础字段：%v", rec)
		}
		for _, bad := range []string{"password", "token", "root_password"} {
			if _, ok := rec[bad]; ok {
				t.Errorf("审计记录不应包含 %s", bad)
			}
		}
		lines++
	}
	if lines != 2 {
		t.Fatalf("期望 2 行，实际 %d", lines)
	}

	st, err := os.Stat(filepath.Join(dir, "sub", "audit.jsonl"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("审计文件应为 0600，实际 %v, %v", st, err)
	}
}

func TestLoggerDisabled(t *testing.T) {
	log := New("")
	if log.Enabled() {
		t.Fatalf("空路径不应启用")
	}
	if err := log.Log(Event{Action: "x"}); err != nil {
		t.Fatalf("禁用时应静默成功：%v", err)
	}
}
