package sshx

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ecm/ssh-ecm/internal/config"
)

// Conn 是到目标的 SSH 连接；Close 会按逆序关闭整条跳板链路。
type Conn struct {
	*ssh.Client
	jumps []*ssh.Client
}

// Close 关闭目标连接与所有跳板连接；多次调用安全。
func (c *Conn) Close() error {
	var first error
	if c.Client != nil {
		if err := c.Client.Close(); err != nil {
			first = err
		}
	}
	for i := len(c.jumps) - 1; i >= 0; i-- {
		if err := c.jumps[i].Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// DialChain 依次经过 jumps（第一跳是入口）再连目标；jumps 为空表示直连。
// keepAlive > 0 时定期发送 keepalive 请求，失败即关闭连接。
func DialChain(target *Target, jumps []*Jump, timeout time.Duration, keepAlive time.Duration) (*Conn, error) {
	if target == nil || strings.TrimSpace(target.IP) == "" {
		return nil, fmt.Errorf("目标 IP 为空")
	}
	if target.Port <= 0 {
		target.Port = 22
	}
	if strings.TrimSpace(target.User) == "" {
		target.User = "root"
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	hostKeyCB, err := tofuCallback(config.KnownHostsPath())
	if err != nil {
		return nil, err
	}

	conn := &Conn{}
	closeAll := func() { _ = conn.Close() }

	var last *ssh.Client
	for _, j := range jumps {
		addr := net.JoinHostPort(j.Host, strconv.Itoa(jumpPort(j)))
		auths, err := jumpAuth(j)
		if err != nil {
			closeAll()
			return nil, err
		}
		cfg := &ssh.ClientConfig{
			User:            jumpUser(j),
			Auth:            auths,
			HostKeyCallback: hostKeyCB,
			Timeout:         timeout,
		}
		raw, err := openThrough(last, addr, timeout)
		if err != nil {
			closeAll()
			return nil, explainJumpDialError(addr, err)
		}
		cc, chans, reqs, err := ssh.NewClientConn(raw, addr, cfg)
		if err != nil {
			raw.Close()
			closeAll()
			return nil, explainJumpDialError(addr, err)
		}
		client := ssh.NewClient(cc, chans, reqs)
		conn.jumps = append(conn.jumps, client)
		last = client
	}

	addr := net.JoinHostPort(target.IP, strconv.Itoa(target.Port))
	targetCfg := &ssh.ClientConfig{
		User:            target.User,
		Auth:            []ssh.AuthMethod{ssh.Password(target.Password)},
		HostKeyCallback: hostKeyCB,
		Timeout:         timeout,
	}
	raw, err := openThrough(last, addr, timeout)
	if err != nil {
		closeAll()
		return nil, explainDialError(addr, err)
	}
	cc, chans, reqs, err := ssh.NewClientConn(raw, addr, targetCfg)
	if err != nil {
		raw.Close()
		closeAll()
		return nil, explainDialError(addr, err)
	}
	conn.Client = ssh.NewClient(cc, chans, reqs)
	if keepAlive > 0 {
		startKeepAlive(conn.Client, keepAlive)
	}
	return conn, nil
}

func jumpPort(j *Jump) int {
	if j.Port > 0 {
		return j.Port
	}
	return 22
}

func jumpUser(j *Jump) string {
	if u := strings.TrimSpace(j.User); u != "" {
		return u
	}
	return config.CurrentUser()
}

// openThrough 通过已建立的跳板连接拨号；via 为 nil 时直接连。
func openThrough(via *ssh.Client, addr string, timeout time.Duration) (net.Conn, error) {
	if via == nil {
		return net.DialTimeout("tcp", addr, timeout)
	}
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := via.Dial("tcp", addr)
		ch <- result{conn: c, err: err}
	}()
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("经跳板连接 %s 超时（%s）", addr, timeout)
	}
}

// startKeepAlive 定期发送 keepalive；会话断开后自然退出。
func startKeepAlive(c *ssh.Client, every time.Duration) {
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for range t.C {
			if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				_ = c.Close()
				return
			}
		}
	}()
}
