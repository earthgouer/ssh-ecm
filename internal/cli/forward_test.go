package cli

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestParseForwardSpec(t *testing.T) {
	cases := []struct {
		kind byte
		spec string
		want forwardRule
		err  bool
	}{
		{'L', "10022:10.0.0.1:22", forwardRule{'L', "127.0.0.1", 10022, "10.0.0.1", 22}, false},
		{'L', "0.0.0.0:8080:db:3306", forwardRule{'L', "0.0.0.0", 8080, "db", 3306}, false},
		{'L', "10022:10.0.0.1", forwardRule{}, true},
		{'L', "0:host:22", forwardRule{}, true},
		{'L', "10022::22", forwardRule{}, true},
		{'R', "9000:127.0.0.1:8080", forwardRule{'R', "0.0.0.0", 9000, "127.0.0.1", 8080}, false},
		{'D', "1080", forwardRule{'D', "127.0.0.1", 1080, "", 0}, false},
		{'D', "127.0.0.1:1080", forwardRule{'D', "127.0.0.1", 1080, "", 0}, false},
		{'D', "1:2:3", forwardRule{}, true},
	}
	for _, tc := range cases {
		got, err := parseForwardSpec(tc.kind, tc.spec)
		if tc.err {
			if err == nil {
				t.Errorf("%c %q 应报错", tc.kind, tc.spec)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%c %q = %+v, %v，期望 %+v", tc.kind, tc.spec, got, err, tc.want)
		}
	}
}

func TestSOCKS5Negotiate(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	type result struct {
		target string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		target, err := socksNegotiate(server)
		done <- result{target, err}
	}()

	if _, err := client.Write([]byte{5, 2, 0, 2}); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(client, reply); err != nil {
		t.Fatal(err)
	}
	if reply[0] != 5 || reply[1] != 0 {
		t.Fatalf("方法协商返回 %v", reply)
	}
	req := append([]byte{5, 1, 0, 3, 11}, []byte("example.com")...)
	req = append(req, 0x01, 0xbb)
	if _, err := client.Write(req); err != nil {
		t.Fatal(err)
	}

	select {
	case r := <-done:
		if r.err != nil || r.target != "example.com:443" {
			t.Fatalf("协商结果 %q, %v", r.target, r.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("协商超时")
	}
}

func TestSOCKS5RejectsBadVersionAndMethod(t *testing.T) {
	c1, s1 := net.Pipe()
	defer c1.Close()
	defer s1.Close()
	go func() { _, _ = c1.Write([]byte{4, 1, 0}) }()
	if _, err := socksNegotiate(s1); err == nil {
		t.Errorf("非 5 版本应报错")
	}

	c2, s2 := net.Pipe()
	defer c2.Close()
	defer s2.Close()
	go func() {
		_, _ = c2.Write([]byte{5, 1, 2})
		_, _ = c2.Read(make([]byte, 2))
	}()
	if _, err := socksNegotiate(s2); err == nil {
		t.Errorf("不支持的方法应报错")
	}
}

func TestForwardRuleString(t *testing.T) {
	r := forwardRule{kind: 'L', bind: "127.0.0.1", listen: 10022, host: "10.0.0.1", port: 22}
	if got := r.String(); got != "L 127.0.0.1:10022 -> 10.0.0.1:22" {
		t.Errorf("String = %q", got)
	}
}
