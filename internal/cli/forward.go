package cli

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"

	"github.com/ecm/ssh-ecm/internal/audit"
)

// forwardRule 是一条 -L/-R/-D 规则。
type forwardRule struct {
	kind   byte   // L/R/D
	bind   string // 监听绑定地址
	listen int    // 监听端口
	host   string // 拨号目标（L 为远端主机，R 为本地主机，D 为空）
	port   int    // 拨号端口
}

func (r forwardRule) String() string {
	listen := net.JoinHostPort(r.bind, strconv.Itoa(r.listen))
	switch r.kind {
	case 'L':
		return fmt.Sprintf("L %s -> %s", listen, net.JoinHostPort(r.host, strconv.Itoa(r.port)))
	case 'R':
		return fmt.Sprintf("R %s -> %s", listen, net.JoinHostPort(r.host, strconv.Itoa(r.port)))
	default:
		return fmt.Sprintf("D %s（SOCKS5）", listen)
	}
}

func newForwardCmd() *cobra.Command {
	var (
		localSpecs  []string
		remoteSpecs []string
		socksSpecs  []string
	)
	cmd := &cobra.Command{
		Use:   "forward <目标>",
		Short: "端口转发：-L 本地 / -R 远端 / -D SOCKS5（可多个）",
		Long: "通过已解析的 SSH 链路做端口转发，链路与登录完全一致（支持跳板）。\n\n" +
			"  ssh-ecm forward web1 -L 127.0.0.1:10022:127.0.0.1:22\n" +
			"  ssh-ecm forward web1 -L 8080:db.internal:3306 -D 1080\n" +
			"  ssh-ecm forward web1 -R 0.0.0.0:9000:127.0.0.1:8080\n\n" +
			"按 Ctrl-C 停止全部转发。",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(localSpecs)+len(remoteSpecs)+len(socksSpecs) == 0 {
				return fmt.Errorf("至少需要一个 -L / -R / -D 规则")
			}
			var rules []forwardRule
			for _, s := range localSpecs {
				r, err := parseForwardSpec('L', s)
				if err != nil {
					return err
				}
				rules = append(rules, r)
			}
			for _, s := range remoteSpecs {
				r, err := parseForwardSpec('R', s)
				if err != nil {
					return err
				}
				rules = append(rules, r)
			}
			for _, s := range socksSpecs {
				r, err := parseForwardSpec('D', s)
				if err != nil {
					return err
				}
				rules = append(rules, r)
			}

			ci, err := resolveConn(args[0])
			if err != nil {
				return err
			}
			logger := audit.New(ci.cfg.Audit.Path)
			conn, err := ci.dial()
			if err != nil {
				if logger.Enabled() {
					_ = logger.Log(audit.Event{Action: "forward", Target: ci.target.Alias, IP: ci.ip,
						Port: ci.port, Jump: ci.jumpDesc, OK: false, Err: err.Error()})
				}
				return err
			}
			defer conn.Close()

			var closers []io.Closer
			var descs []string
			errCh := make(chan error, len(rules))
			stop := func() {
				for _, c := range closers {
					_ = c.Close()
				}
			}

			for _, r := range rules {
				ln, err := openForwardListener(conn.Client, r)
				if err != nil {
					stop()
					return fmt.Errorf("启动 %s 失败：%w", r, err)
				}
				closers = append(closers, ln)
				descs = append(descs, r.String())
				fmt.Printf("已启动 %s\n", r)
				switch r.kind {
				case 'L':
					go serveLocalForward(ln, conn.Client, r.host, r.port, errCh)
				case 'R':
					go serveRemoteForward(ln, r.host, r.port, errCh)
				default:
					go serveSocks(ln, conn.Client, errCh)
				}
			}

			if logger.Enabled() {
				_ = logger.Log(audit.Event{Action: "forward", Target: ci.target.Alias, IP: ci.ip,
					Port: ci.port, Jump: ci.jumpDesc, Detail: strings.Join(descs, "; "), OK: true})
			}

			sig := make(chan os.Signal, 1)
			signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
			defer signal.Stop(sig)

			select {
			case <-sig:
				stop()
				fmt.Println("已停止全部转发")
				return nil
			case err := <-errCh:
				stop()
				return err
			}
		},
	}
	cmd.Flags().StringArrayVarP(&localSpecs, "local", "L", nil, "本地转发 [bind:]端口:目标主机:目标端口")
	cmd.Flags().StringArrayVarP(&remoteSpecs, "remote", "R", nil, "远端转发 [bind:]端口:本地主机:本地端口")
	cmd.Flags().StringArrayVarP(&socksSpecs, "socks", "D", nil, "本地 SOCKS5 代理 [bind:]端口")
	return cmd
}

func parsePort(s string) (int, error) {
	p, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("端口非法 %q（应为 1-65535）", s)
	}
	return p, nil
}

// parseForwardSpec 解析 -L/-R/-D 的参数；IPv6 暂不支持。
func parseForwardSpec(kind byte, spec string) (forwardRule, error) {
	parts := strings.Split(strings.TrimSpace(spec), ":")
	switch kind {
	case 'L', 'R':
		var bind, p1, host, p2 string
		switch len(parts) {
		case 3:
			if kind == 'L' {
				bind = "127.0.0.1"
			} else {
				bind = "0.0.0.0"
			}
			p1, host, p2 = parts[0], parts[1], parts[2]
		case 4:
			bind, p1, host, p2 = parts[0], parts[1], parts[2], parts[3]
		default:
			return forwardRule{}, fmt.Errorf("%c 规则格式错误 %q（示例：10022:127.0.0.1:22 或 127.0.0.1:10022:127.0.0.1:22）", kind, spec)
		}
		if strings.TrimSpace(bind) == "" || strings.TrimSpace(host) == "" {
			return forwardRule{}, fmt.Errorf("%c 规则 %q 缺少绑定地址或目标主机", kind, spec)
		}
		lp, err := parsePort(p1)
		if err != nil {
			return forwardRule{}, err
		}
		rp, err := parsePort(p2)
		if err != nil {
			return forwardRule{}, err
		}
		return forwardRule{kind: kind, bind: bind, listen: lp, host: host, port: rp}, nil
	case 'D':
		switch len(parts) {
		case 1:
			p, err := parsePort(parts[0])
			if err != nil {
				return forwardRule{}, err
			}
			return forwardRule{kind: 'D', bind: "127.0.0.1", listen: p}, nil
		case 2:
			p, err := parsePort(parts[1])
			if err != nil {
				return forwardRule{}, err
			}
			if strings.TrimSpace(parts[0]) == "" {
				return forwardRule{}, fmt.Errorf("D 规则 %q 缺少绑定地址", spec)
			}
			return forwardRule{kind: 'D', bind: parts[0], listen: p}, nil
		default:
			return forwardRule{}, fmt.Errorf("D 规则格式错误 %q（示例：1080 或 127.0.0.1:1080）", spec)
		}
	}
	return forwardRule{}, fmt.Errorf("未知转发类型 %c", kind)
}

// openForwardListener 建立本地监听；-R 则在远端 sshd 上监听。
func openForwardListener(client *ssh.Client, r forwardRule) (net.Listener, error) {
	addr := net.JoinHostPort(r.bind, strconv.Itoa(r.listen))
	if r.kind == 'R' {
		return client.Listen("tcp", addr)
	}
	return net.Listen("tcp", addr)
}

func serveLocalForward(ln net.Listener, client *ssh.Client, host string, port int, errCh chan<- error) {
	for {
		local, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			errCh <- fmt.Errorf("本地转发接受连接失败：%w", err)
			return
		}
		go func(local net.Conn) {
			defer local.Close()
			remote, err := client.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err != nil {
				return
			}
			pipeConns(local, remote)
		}(local)
	}
}

func serveRemoteForward(ln net.Listener, host string, port int, errCh chan<- error) {
	for {
		remote, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			errCh <- fmt.Errorf("远端转发接受连接失败：%w", err)
			return
		}
		go func(remote net.Conn) {
			defer remote.Close()
			local, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
			if err != nil {
				return
			}
			pipeConns(local, remote)
		}(remote)
	}
}

func serveSocks(ln net.Listener, client *ssh.Client, errCh chan<- error) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			errCh <- fmt.Errorf("SOCKS 接受连接失败：%w", err)
			return
		}
		go handleSocks(c, client)
	}
}

// socksNegotiate 完成 SOCKS5 问候与 CONNECT 请求，返回 host:port。
func socksNegotiate(c net.Conn) (string, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil {
		return "", err
	}
	if head[0] != 5 {
		return "", fmt.Errorf("不是 SOCKS5 请求")
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(c, methods); err != nil {
		return "", err
	}
	hasNoAuth := false
	for _, m := range methods {
		if m == 0 {
			hasNoAuth = true
		}
	}
	if !hasNoAuth {
		_, _ = c.Write([]byte{5, 0xff})
		return "", fmt.Errorf("客户端不支持无认证方式")
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return "", err
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil {
		return "", err
	}
	if req[0] != 5 || req[1] != 1 {
		return "", fmt.Errorf("只支持 SOCKS5 CONNECT")
	}
	var host string
	switch req[3] {
	case 1:
		b := make([]byte, 4)
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		host = net.IP(b).String()
	case 3:
		l := make([]byte, 1)
		if _, err := io.ReadFull(c, l); err != nil {
			return "", err
		}
		b := make([]byte, int(l[0]))
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		host = string(b)
	case 4:
		b := make([]byte, 16)
		if _, err := io.ReadFull(c, b); err != nil {
			return "", err
		}
		host = net.IP(b).String()
	default:
		return "", fmt.Errorf("不支持的地址类型 %d", req[3])
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(pb)))), nil
}

func socksReply(c net.Conn, status byte) error {
	_, err := c.Write([]byte{5, status, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

func handleSocks(c net.Conn, client *ssh.Client) {
	defer c.Close()
	target, err := socksNegotiate(c)
	if err != nil {
		_, _ = c.Write([]byte{5, 8, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	remote, err := client.Dial("tcp", target)
	if err != nil {
		_ = socksReply(c, 5)
		return
	}
	if err := socksReply(c, 0); err != nil {
		remote.Close()
		return
	}
	pipeConns(c, remote)
}

// pipeConns 双向拷贝，任一方向结束后关闭两端。
func pipeConns(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(a, b)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(b, a)
		done <- struct{}{}
	}()
	<-done
	_ = a.Close()
	_ = b.Close()
}
