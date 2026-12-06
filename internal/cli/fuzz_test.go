package cli

import (
	"testing"
)

func FuzzSplitArgs(f *testing.F) {
	for _, s := range []string{"", "ls -l /tmp", "get \"a b\" c", "get 'a", "a\\ b", "  "} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		args, err := splitArgs(line)
		if err != nil {
			return
		}
		for _, a := range args {
			if a == "" && len(line) > 0 {
				// 允许显式空字符串参数，不做强断言
			}
		}
	})
}

func FuzzParseForwardSpec(f *testing.F) {
	for _, s := range []string{"10022:127.0.0.1:22", "1080", "127.0.0.1:1080", "::", "0:0:0"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, spec string) {
		for _, kind := range []byte{'L', 'R', 'D'} {
			if r, err := parseForwardSpec(kind, spec); err == nil {
				if r.listen <= 0 || r.listen > 65535 {
					t.Fatalf("成功解析的规则端口必须合法：%+v", r)
				}
			}
		}
	})
}

func FuzzParseLsArgs(f *testing.F) {
	for _, s := range []string{"-l", "-lh", "--sort=size", "--sort", "x", "--", "-r"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, arg string) {
		opt, _, err := parseLsArgs([]string{arg})
		if err != nil {
			return
		}
		_ = opt
	})
}
