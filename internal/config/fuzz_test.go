package config

import (
	"testing"
)

func FuzzDecodeStrict(f *testing.F) {
	seeds := []string{
		"",
		"api:\n  url: http://x\n",
		"api:\n  tokken_env: x\n",
		"version: 2\n",
		"jumps:\n  a:\n    host: 1\n    jump: a\n",
		"defaults:\n  port: -1\n",
		"a: [1, 2\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, lines, err := decodeStrict("fuzz.yaml", data)
		if err == nil && cfg == nil {
			t.Fatalf("成功时不应返回 nil 配置")
		}
		if err == nil && lines != nil {
			_ = lines.at("api", "url", "x")
		}
	})
}

func FuzzParseServers(f *testing.F) {
	seeds := []string{
		"",
		"alias,target\nweb1,1.2.3.4\n",
		"\xef\xbb\xbf别名,目标\r\nweb1,1.2.3.4\r\n",
		"alias;target;port\nweb1;1.2.3.4;22\n",
		"alias,target\n\"unterminated\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := parseServers(data, "fuzz.csv")
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.Alias == "" || e.Target == "" {
				t.Fatalf("成功解析出的行必须有 alias/target：%+v", e)
			}
		}
	})
}
