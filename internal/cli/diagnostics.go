package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"

	"github.com/ecm/ssh-ecm/internal/config"
	"github.com/ecm/ssh-ecm/internal/ecm"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "配置校验与查看",
	}
	var asJSON bool
	validate := &cobra.Command{
		Use:   "validate",
		Short: "校验 config.yaml 与 servers.csv，打印摘要",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return err
			}
			if err := cfg.LoadServersInto(); err != nil {
				return err
			}
			summary := map[string]any{
				"config_path":  config.ConfigPath(),
				"servers_path": config.ServersPath(),
				"version":      cfg.Version,
				"api_url":      cfg.API.URL,
				"token_env":    cfg.API.TokenEnv,
				"jumps":        len(cfg.Jumps),
				"aliases":      len(cfg.Aliases),
				"servers":      len(cfg.Servers),
			}
			if asJSON {
				b, err := json.MarshalIndent(summary, "", "  ")
				if err != nil {
					return err
				}
				fmt.Println(string(b))
				return nil
			}
			version := cfg.Version
			if version == 0 {
				version = 1
			}
			fmt.Printf("配置目录  %s\n", config.ConfigDir())
			fmt.Printf("配置文件  %s\n", config.ConfigPath())
			fmt.Printf("服务器表  %s\n", config.ServersPath())
			fmt.Printf("版本      %d\n", version)
			fmt.Printf("ECM       %s（token_env=%s）\n", cfg.API.URL, orDash(cfg.API.TokenEnv))
			fmt.Printf("跳板机    %d 个\n", len(cfg.Jumps))
			fmt.Printf("别名      %d 条\n", len(cfg.Aliases))
			fmt.Printf("服务器    %d 台\n", len(cfg.Servers))
			fmt.Println("校验通过")
			return nil
		},
	}
	validate.Flags().BoolVar(&asJSON, "json", false, "输出 JSON 摘要")
	cmd.AddCommand(validate)
	return cmd
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// doctorCheck 是自检的一行结果。status: ok / warn / fail。
type doctorCheck struct {
	name   string
	status string
	detail string
	hint   string
}

func (c doctorCheck) symbol() string {
	switch c.status {
	case "ok":
		return "✓"
	case "warn":
		return "!"
	default:
		return "✗"
	}
}

func newDoctorCmd() *cobra.Command {
	var connect bool
	cmd := &cobra.Command{
		Use:   "doctor [目标]",
		Short: "环境自检：配置、权限、token、ECM、跳板与连通性",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var checks []doctorCheck
			add := func(name, status, detail, hint string) {
				checks = append(checks, doctorCheck{name: name, status: status, detail: detail, hint: hint})
			}

			dir := config.ConfigDir()
			if st, err := os.Stat(dir); err != nil {
				add("配置目录", "fail", dir+" 不存在（运行登录类命令会自动创建）", "ssh-ecm list")
			} else if perm := st.Mode().Perm(); perm&0o077 != 0 {
				add("配置目录", "warn", fmt.Sprintf("%s 权限 %04o", dir, perm), "chmod 700 "+dir)
			} else {
				add("配置目录", "ok", fmt.Sprintf("%s（%04o）", dir, st.Mode().Perm()), "")
			}

			cfg, cfgErr := config.Load("")
			if cfgErr != nil {
				add("配置解析", "fail", cfgErr.Error(), "ssh-ecm config validate")
			} else {
				add("配置解析", "ok", "config.yaml 通过严格校验", "")
			}

			var (
				serversLoaded bool
				target        string
			)
			if cfgErr == nil {
				for _, p := range []struct{ name, path string }{
					{"config.yaml", config.ConfigPath()},
					{"servers.csv", config.ServersPath()},
				} {
					st, err := os.Stat(p.path)
					if err != nil {
						add(p.name+" 权限", "warn", "无法读取："+err.Error(), "")
						continue
					}
					if st.Mode().Perm()&0o077 != 0 {
						add(p.name+" 权限", "warn", fmt.Sprintf("%04o", st.Mode().Perm()), "chmod 600 "+p.path)
					}
				}

				if err := cfg.LoadServersInto(); err != nil {
					add("服务器清单", "fail", err.Error(), "检查 servers.csv 表头与行")
				} else {
					serversLoaded = true
					detail := fmt.Sprintf("%d 台服务器", len(cfg.Servers))
					status := "ok"
					if len(cfg.Servers) == 0 {
						status, detail, _ = "warn", "清单为空", ""
					}
					add("服务器清单", status, detail, "ssh-ecm edit")
				}

				switch {
				case cfg.API.TokenEnv == "":
					add("ECM token", "warn", "未配置 api.token_env", "如需鉴权请设置 token_env")
				case os.Getenv(cfg.API.TokenEnv) == "":
					add("ECM token", "fail", "环境变量 "+cfg.API.TokenEnv+" 未设置", "export "+cfg.API.TokenEnv+"=...")
				default:
					add("ECM token", "ok", "环境变量 "+cfg.API.TokenEnv+" 已设置", "")
				}

				if len(args) == 1 {
					target = args[0]
				} else if len(cfg.Servers) > 0 {
					// 用别名查询：ECM 通常按别名/ID 索引，直接拿 IP 不一定能查到。
					target = cfg.Servers[0].Alias
				}
				if target == "" {
					add("ECM 查询", "warn", "没有可用于测试的目标", "ssh-ecm doctor <别名或IP>")
				} else if client, err := ecm.NewClient(cfg.API); err != nil {
					add("ECM 查询", "fail", err.Error(), "检查 api.url 与 request 配置")
				} else {
					var candidates []string
					if len(args) == 1 {
						// 别名要按 ECM 的查询键（ID/IP）去查，mock 与真实 ECM 都不认别名。
						if tg, _, err := cfg.ResolveTarget(args[0]); err == nil {
							candidates = []string{tg.IDOrIP}
						} else {
							candidates = []string{args[0]}
						}
					} else {
						for _, s := range cfg.Servers {
							candidates = append(candidates, s.Target)
						}
					}
					var lastErr error
					ok := false
					for _, cand := range candidates {
						info, err := client.GetServer(cand)
						if err != nil {
							lastErr = err
							continue
						}
						add("ECM 查询", "ok", fmt.Sprintf("查询 %s 成功（IP %s，端口 %d）", cand, info.IP, info.Port), "")
						ok = true
						break
					}
					if !ok {
						name := strings.Join(candidates, ", ")
						add("ECM 查询", "fail", fmt.Sprintf("查询 %s 失败：%v", name, lastErr), "检查 API 地址、token 与返回格式")
					}
				}
			}

			if connect {
				if target == "" {
					add("SSH 连通性", "warn", "缺少目标，跳过", "")
				} else if ci, err := resolveConn(target); err != nil {
					add("SSH 连通性", "fail", err.Error(), "")
				} else if conn, err := ci.dial(); err != nil {
					add("SSH 连通性", "fail", err.Error(), "检查网络、跳板与主机指纹")
				} else {
					_ = conn.Close()
					add("SSH 连通性", "ok", "登录与跳板链路正常", "")
				}
			}

			fails, warns := 0, 0
			for _, ck := range checks {
				fmt.Printf("%s %-14s %s\n", ck.symbol(), ck.name, ck.detail)
				if ck.hint != "" && ck.status != "ok" {
					fmt.Printf("   修复：%s\n", ck.hint)
				}
				switch ck.status {
				case "fail":
					fails++
				case "warn":
					warns++
				}
			}
			_ = serversLoaded
			fmt.Println()
			switch {
			case fails > 0:
				fmt.Printf("doctor：%d 个问题，%d 条提示\n", fails, warns)
				return fmt.Errorf("doctor 发现 %d 个问题", fails)
			case warns > 0:
				fmt.Printf("doctor 通过，%d 条提示\n", warns)
			default:
				fmt.Println("doctor 全部通过")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&connect, "connect", false, "额外验证 SSH 登录链路")
	return cmd
}

// knownHostEntry 是 known_hosts 的一行。
type knownHostEntry struct {
	Hosts       string
	KeyType     string
	Fingerprint string
}

func newKnownHostsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "known-hosts",
		Short: "查看或删除 TOFU 主机指纹",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出已记录的主机指纹",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			entries, err := readKnownHosts()
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				fmt.Printf("还没有记录（首次连接时会自动写入 %s）\n", config.KnownHostsPath())
				return nil
			}
			for _, e := range entries {
				fmt.Printf("%s\t%s\t%s\n", e.Hosts, e.KeyType, e.Fingerprint)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "rm <host>",
		Short: "删除指定主机的指纹记录",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := removeKnownHost(args[0])
			if err != nil {
				return err
			}
			if n == 0 {
				fmt.Fprintf(os.Stderr, "没有找到主机 %q 的记录（哈希过的条目需手工编辑 %s）\n", args[0], config.KnownHostsPath())
				return nil
			}
			fmt.Printf("已删除 %d 条 %s 的记录\n", n, args[0])
			return nil
		},
	})
	return cmd
}

func readKnownHosts() ([]knownHostEntry, error) {
	data, err := os.ReadFile(config.KnownHostsPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", config.KnownHostsPath(), err)
	}
	var out []knownHostEntry
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		fp := "?"
		if pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fields[1] + " " + fields[2])); err == nil {
			fp = ssh.FingerprintSHA256(pub)
		}
		out = append(out, knownHostEntry{Hosts: fields[0], KeyType: fields[1], Fingerprint: fp})
	}
	return out, nil
}

func removeKnownHost(host string) (int, error) {
	path := config.KnownHostsPath()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("读取 %s 失败：%w", path, err)
	}
	host = strings.TrimSpace(host)
	removed := 0
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if trimmed != "" {
				out = append(out, line)
			}
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 {
			out = append(out, line)
			continue
		}
		hosts := strings.Split(fields[0], ",")
		var kept []string
		for _, h := range hosts {
			if h == host {
				removed++
				continue
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 {
			continue
		}
		if len(kept) != len(hosts) {
			out = append(out, strings.Join(kept, ",")+" "+strings.Join(fields[1:], " "))
			continue
		}
		out = append(out, line)
	}
	if removed == 0 {
		return 0, nil
	}
	content := strings.Join(out, "\n")
	if content != "" {
		content += "\n"
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return removed, fmt.Errorf("写入 %s 失败：%w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return removed, fmt.Errorf("替换 %s 失败：%w", path, err)
	}
	return removed, nil
}
