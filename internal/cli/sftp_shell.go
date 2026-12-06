package cli

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/pkg/sftp"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/ecm/ssh-ecm/internal/sshx"
)

const sftpShellHelp = "可用命令：\n" +
	"  ls [-l] [-h] [-r] [--sort name|size|time] [路径]  列出远端目录\n" +
	"  cd <目录>               切换远端目录（.. 上级，~ 家目录）\n" +
	"  pwd                     显示远端当前目录\n" +
	"  lls [-l] [-h] [-r] [路径]  列出本地目录\n" +
	"  lcd <目录>              切换本地目录\n" +
	"  lpwd                    显示本地当前目录\n" +
	"  get [-r] [-c] [-n] <远端> [本地]   下载（-r 目录，-c 续传，-n 预演）\n" +
	"  put [-r] [-c] [-n] <本地> [远端]   上传（-r 目录，-c 续传，-n 预演）\n" +
	"  reget/reput <...>        同上，但总是断点续传\n" +
	"  mkdir <目录>            创建远端目录（自动建父目录）\n" +
	"  rmdir <目录>            删除空目录\n" +
	"  rm [-r] [-f] [-n] <路径>...   删除远端文件/目录\n" +
	"  mv <旧路径> <新路径>     重命名或移动\n" +
	"  chmod <模式> <路径>      修改权限（如 644、0755）\n" +
	"  help / ?                显示本帮助\n" +
	"  exit / quit / bye       退出会话\n"

func newSftpCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "sftp <目标>",
		Short:             "进入交互式 SFTP 会话（浏览、上传、下载，显示速率）",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSFTP(args[0], "sftp", "interactive", func(c *sftp.Client, _ *sshx.Conn) error {
				prompt := term.IsTerminal(int(os.Stdin.Fd()))
				return runSftpShell(c, os.Stdin, os.Stdout, os.Stderr, prompt)
			})
		},
	}
}

// sftpShell 是交互式会话的状态：远端/本地当前目录与输出目标。
type sftpShell struct {
	c          *sftp.Client
	remoteList dirLister
	home       string // 远端登录目录，供 ~ 展开
	remoteDir  string
	localDir   string
	out        io.Writer
	errOut     io.Writer
}

func (s *sftpShell) promptText() string { return "sftp:" + s.remoteDir + "> " }

// runSftpShell 读取命令直到 EOF 或 exit。prompt 为假时按批处理模式静默执行，
// 适合 printf 'put ...\nexit\n' | ssh-ecm sftp host。
func runSftpShell(c *sftp.Client, in io.Reader, out, errOut io.Writer, prompt bool) error {
	wd, err := c.Getwd()
	if err != nil || strings.TrimSpace(wd) == "" {
		return fmt.Errorf("读取远端当前目录失败（目标机可能未启用 sftp subsystem）：%w", err)
	}
	local, err := os.Getwd()
	if err != nil {
		local = "."
	}
	sh := &sftpShell{c: c, remoteList: c, home: wd, remoteDir: wd, localDir: local, out: out, errOut: errOut}

	reader := newBatchReader(in)
	if prompt {
		if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			reader = newRawReader(f, out, sh.complete)
		} else {
			prompt = false // 不是真终端就退回批处理，免得往管道里写提示符
		}
	}
	if prompt {
		fmt.Fprintf(out, "已连接 SFTP，远端目录 %s。输入 help 查看命令，exit 退出。\n", wd)
	}

	var lastErr error
	for {
		line, err := reader.ReadLine(sh.promptText())
		switch {
		case err == errInterrupted:
			continue
		case err == io.EOF:
			if !prompt {
				return lastErr
			}
			return nil
		case err != nil:
			return fmt.Errorf("读取命令失败：%w", err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		args, perr := splitArgs(line)
		if perr != nil {
			fmt.Fprintf(errOut, "%v\n", perr)
			lastErr = perr
			continue
		}
		if len(args) == 0 {
			continue
		}
		quit, err := sh.exec(args)
		if err != nil {
			fmt.Fprintf(errOut, "%v\n", err)
			lastErr = err
		} else {
			lastErr = nil
		}
		if quit {
			return nil
		}
	}
}

func (s *sftpShell) exec(args []string) (bool, error) {
	cmd := strings.ToLower(args[0])
	rest := args[1:]
	switch cmd {
	case "help", "?", "h":
		fmt.Fprint(s.out, sftpShellHelp)
		return false, nil
	case "exit", "quit", "bye":
		return true, nil
	case "pwd":
		fmt.Fprintln(s.out, s.remoteDir)
		return false, nil
	case "lpwd":
		fmt.Fprintln(s.out, s.localDir)
		return false, nil
	case "cd":
		return false, s.cd(rest)
	case "lcd":
		return false, s.lcd(rest)
	case "ls":
		return false, s.ls(rest)
	case "lls":
		return false, s.lls(rest)
	case "get":
		return false, s.get(rest, false)
	case "put":
		return false, s.put(rest, false)
	case "reget":
		return false, s.get(rest, true)
	case "reput":
		return false, s.put(rest, true)
	case "mkdir":
		return false, s.mkdir(rest)
	case "rmdir":
		return false, s.rmdir(rest)
	case "rm":
		return false, s.rm(rest)
	case "mv":
		return false, s.mv(rest)
	case "chmod":
		return false, s.chmod(rest)
	default:
		return false, fmt.Errorf("未知命令 %q，输入 help 查看可用命令", args[0])
	}
}

func (s *sftpShell) remotePath(p string) string {
	p = strings.TrimSpace(p)
	switch {
	case p == "" || p == ".":
		return s.remoteDir
	case p == "~":
		return s.home
	case strings.HasPrefix(p, "~/"):
		return path.Join(s.home, p[2:])
	case path.IsAbs(p):
		return path.Clean(p)
	default:
		return path.Join(s.remoteDir, p)
	}
}

func (s *sftpShell) localPath(p string) string {
	p = strings.TrimSpace(p)
	switch {
	case p == "" || p == ".":
		return s.localDir
	case p == "~":
		return homeDir()
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(homeDir(), p[2:])
	case filepath.IsAbs(p):
		return filepath.Clean(p)
	default:
		return filepath.Join(s.localDir, p)
	}
}

func homeDir() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "."
}

func (s *sftpShell) cd(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("用法：cd <目录>")
	}
	target := s.remotePath(args[0])
	info, err := s.c.Stat(target)
	if err != nil {
		return fmt.Errorf("切换远端目录 %s 失败：%w", target, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", target)
	}
	s.remoteDir = path.Clean(target)
	return nil
}

func (s *sftpShell) lcd(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("用法：lcd <目录>")
	}
	target := s.localPath(args[0])
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("切换本地目录 %s 失败：%w", target, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", target)
	}
	s.localDir = target
	return nil
}

func (s *sftpShell) ls(args []string) error {
	opt, pos, err := parseLsArgs(args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return fmt.Errorf("用法：ls [-l] [-h] [-r] [--sort name|size|time] [路径]")
	}
	target := s.remoteDir
	if len(pos) == 1 {
		target = s.remotePath(pos[0])
	}
	return sftpLsTo(s.out, s.c, target, opt)
}

func (s *sftpShell) lls(args []string) error {
	opt, pos, err := parseLsArgs(args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return fmt.Errorf("用法：lls [-l] [-h] [-r] [--sort name|size|time] [路径]")
	}
	target := s.localDir
	if len(pos) == 1 {
		target = s.localPath(pos[0])
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return fmt.Errorf("读取本地目录 %s 失败：%w", target, err)
	}
	infos := make([]os.FileInfo, 0, len(entries))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			infos = append(infos, info)
		}
	}
	sortEntries(infos, opt)
	for _, info := range infos {
		printFileInfo(s.out, info, opt)
	}
	return nil
}

func (s *sftpShell) get(args []string, alwaysResume bool) error {
	flags, pos, err := splitFlags(args, map[string]bool{"-r": true, "-c": true, "-n": true})
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return fmt.Errorf("用法：get [-r] [-c] [-n] <远端> [本地]")
	}
	remote := s.remotePath(pos[0])
	local := ""
	if len(pos) == 2 {
		local = s.localPath(pos[1])
	} else {
		base := filepath.Base(filepath.FromSlash(strings.TrimSuffix(remote, "/")))
		if base == "." || base == string(filepath.Separator) || base == "" {
			return fmt.Errorf("无法从远端路径 %q 推断本地文件名，请显式指定本地路径", remote)
		}
		local = filepath.Join(s.localDir, base)
	}
	opt := transferOpts{
		recursive: flags["-r"],
		resume:    flags["-c"] || alwaysResume,
		dryRun:    flags["-n"],
		atomic:    true,
	}
	return sftpGet(s.c, nil, remote, local, opt)
}

func (s *sftpShell) put(args []string, alwaysResume bool) error {
	flags, pos, err := splitFlags(args, map[string]bool{"-r": true, "-c": true, "-n": true})
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return fmt.Errorf("用法：put [-r] [-c] [-n] <本地> [远端]")
	}
	local := s.localPath(pos[0])
	remote := ""
	if len(pos) == 2 {
		remote = s.remotePath(pos[1])
	} else {
		remote = path.Join(s.remoteDir, filepath.Base(filepath.Clean(local)))
	}
	opt := transferOpts{
		recursive: flags["-r"],
		resume:    flags["-c"] || alwaysResume,
		dryRun:    flags["-n"],
		atomic:    true,
	}
	return sftpPut(s.c, nil, local, remote, opt)
}

func (s *sftpShell) mkdir(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("用法：mkdir <目录>")
	}
	target := s.remotePath(args[0])
	if err := s.c.MkdirAll(target); err != nil {
		return fmt.Errorf("创建远端目录 %s 失败：%w", target, err)
	}
	return nil
}

func (s *sftpShell) rmdir(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("用法：rmdir <目录>")
	}
	target := s.remotePath(args[0])
	if err := s.c.RemoveDirectory(target); err != nil {
		return fmt.Errorf("删除远端空目录 %s 失败：%w", target, err)
	}
	return nil
}

func (s *sftpShell) rm(args []string) error {
	flags, pos, err := splitFlags(args, map[string]bool{"-r": true, "-f": true, "-n": true})
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return fmt.Errorf("用法：rm [-r] [-f] [-n] <路径>...")
	}
	for _, p := range pos {
		matches, err := expandRemote(s.c, s.remotePath(p))
		if err != nil {
			if flags["-f"] {
				continue
			}
			return err
		}
		for _, m := range matches {
			if err := sftpRemove(s.c, m, flags["-r"], flags["-f"], flags["-n"]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *sftpShell) mv(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("用法：mv <旧路径> <新路径>")
	}
	oldPath := s.remotePath(args[0])
	newPath := s.remotePath(args[1])
	if err := s.c.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("移动/重命名 %s 失败：%w", oldPath, err)
	}
	return nil
}

func (s *sftpShell) chmod(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("用法：chmod <模式> <路径>")
	}
	mode, err := parseFileMode(args[0])
	if err != nil {
		return err
	}
	target := s.remotePath(args[1])
	if err := s.c.Chmod(target, mode); err != nil {
		return fmt.Errorf("修改权限 %s 失败：%w", target, err)
	}
	return nil
}

func parseFileMode(s string) (os.FileMode, error) {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(s), "0"), 8, 32)
	if err != nil || v == 0 || v > 0o7777 {
		return 0, fmt.Errorf("权限 %q 非法（示例：644、0755）", s)
	}
	return os.FileMode(v), nil
}

// splitFlags 把 -x 形式的开关与位置参数分开；"--" 之后的参数一律按位置参数处理。
func splitFlags(args []string, allowed map[string]bool) (map[string]bool, []string, error) {
	got := map[string]bool{}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			if !allowed[a] {
				return nil, nil, fmt.Errorf("不支持的选项 %q", a)
			}
			got[a] = true
			continue
		}
		pos = append(pos, a)
	}
	return got, pos, nil
}

// splitArgs 按 shell 习惯切分命令：支持单双引号与反斜杠转义。
func splitArgs(line string) ([]string, error) {
	var (
		args    []string
		cur     strings.Builder
		quote   rune
		escaped bool
		started bool
	)
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
			started = true
		case r == '\\' && quote != '\'':
			escaped = true
			started = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			started = true
		case r == '\'' || r == '"':
			quote = r
			started = true
		case unicode.IsSpace(r):
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	if quote != 0 {
		return nil, fmt.Errorf("引号没有闭合：%s", line)
	}
	if started {
		args = append(args, cur.String())
	}
	return args, nil
}

// parseLsArgs 解析 ls/lls 的显示开关，交互模式没有 pflag，这里手写。
func parseLsArgs(args []string) (lsOptions, []string, error) {
	opt := lsOptions{sortBy: "name"}
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			pos = append(pos, args[i+1:]...)
			return opt, pos, nil
		case a == "-l":
			opt.long = true
		case a == "-h":
			opt.human = true
		case a == "-r" || a == "--reverse":
			opt.reverse = true
		case a == "--sort":
			if i+1 >= len(args) {
				return opt, nil, fmt.Errorf("--sort 需要参数（name/size/time）")
			}
			i++
			opt.sortBy = strings.ToLower(args[i])
		case strings.HasPrefix(a, "--sort="):
			opt.sortBy = strings.ToLower(strings.TrimPrefix(a, "--sort="))
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--"):
			for _, ch := range a[1:] {
				switch ch {
				case 'l':
					opt.long = true
				case 'h':
					opt.human = true
				case 'r':
					opt.reverse = true
				default:
					return opt, nil, fmt.Errorf("不支持的选项 -%c", ch)
				}
			}
		default:
			pos = append(pos, a)
		}
	}
	return opt, pos, nil
}
