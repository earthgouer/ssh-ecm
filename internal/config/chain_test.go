package config

import (
	"strings"
	"testing"
	"time"
)

func TestResolveJumpChain(t *testing.T) {
	t.Setenv("USER", "tester")
	c := &Config{
		Jumps: map[string]JumpConfig{
			"edge": {Host: "1.1.1.1", Jump: "mid"},
			"mid":  {Host: "2.2.2.2", Port: 2222, User: "ops", Jump: "core"},
			"core": {Host: "3.3.3.3"},
		},
	}
	chain, err := c.ResolveJumpChain("edge")
	if err != nil {
		t.Fatalf("解析链路失败：%v", err)
	}
	if len(chain) != 3 {
		t.Fatalf("期望 3 跳，实际 %d：%+v", len(chain), chain)
	}
	if chain[0].Name != "edge" || chain[1].Name != "mid" || chain[2].Name != "core" {
		t.Errorf("链路顺序错误：%+v", chain)
	}
	if chain[2].Port != 22 || chain[2].User != "tester" {
		t.Errorf("末跳默认值错误：%+v", chain[2])
	}
	if chain[1].Port != 2222 || chain[1].User != "ops" {
		t.Errorf("中间跳配置错误：%+v", chain[1])
	}

	if chain, err := c.ResolveJumpChain("  "); err != nil || chain != nil {
		t.Errorf("空别名应返回空链路，实际 %v, %v", chain, err)
	}
	if _, err := c.ResolveJumpChain("missing"); err == nil || !strings.Contains(err.Error(), "找不到跳板机") {
		t.Errorf("未定义跳板应报错，实际 %v", err)
	}

	// 直接构造环（绕过 Load 校验）
	c.Jumps["core"] = JumpConfig{Host: "3.3.3.3", Jump: "edge"}
	if _, err := c.ResolveJumpChain("edge"); err == nil || !strings.Contains(err.Error(), "形成环") {
		t.Errorf("环应报错，实际 %v", err)
	}
}

func TestLoadConfigVersionAndKeepAlive(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"版本过高", "version: 2\napi:\n  url: http://x\n", []string{"配置版本 2", "请升级"}},
		{"版本为负", "version: -1\napi:\n  url: http://x\n", []string{"version 非法"}},
		{"保活为负", "ssh:\n  keepalive: -1s\n", []string{"keepalive 不能为负数"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeTempConfig(t, tc.body)
			_, err := Load("")
			if err == nil {
				t.Fatalf("应当报错")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("错误应含 %q，实际 %v", want, err)
				}
			}
		})
	}

	writeTempConfig(t, "version: 1\nssh:\n  keepalive: 15s\naudit:\n  path: /tmp/audit.jsonl\napi:\n  url: http://x\n")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("合法配置应加载成功：%v", err)
	}
	if cfg.SSH.KeepAlive != Duration(15*time.Second) {
		t.Errorf("keepalive 解析错误：%v", time.Duration(cfg.SSH.KeepAlive))
	}
	if cfg.Audit.Path != "/tmp/audit.jsonl" {
		t.Errorf("audit.path 解析错误：%q", cfg.Audit.Path)
	}

	writeTempConfig(t, "version: 0\napi:\n  url: http://x\n")
	if _, err := Load(""); err != nil {
		t.Errorf("version 0 应按 1 处理并允许加载：%v", err)
	}
}

func TestLoadJumpChainValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "指向自己",
			body: "jumps:\n  a:\n    host: 1.1.1.1\n    jump: a\n",
			want: "不能指向自己",
		},
		{
			name: "指向未定义",
			body: "jumps:\n  a:\n    host: 1.1.1.1\n    jump: nope\n",
			want: "指向未定义的跳板机",
		},
		{
			name: "形成环",
			body: "jumps:\n  a:\n    host: 1.1.1.1\n    jump: b\n  b:\n    host: 2.2.2.2\n    jump: a\n",
			want: "形成环",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeTempConfig(t, tc.body)
			_, err := Load("")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望错误含 %q，实际 %v", tc.want, err)
			}
		})
	}

	writeTempConfig(t, "jumps:\n  a:\n    host: 1.1.1.1\n    jump: b\n  b:\n    host: 2.2.2.2\n")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("合法多级跳板应加载成功：%v", err)
	}
	chain, err := cfg.ResolveJumpChain("a")
	if err != nil || len(chain) != 2 || chain[1].Name != "b" {
		t.Fatalf("链路解析错误：%+v, %v", chain, err)
	}
}
