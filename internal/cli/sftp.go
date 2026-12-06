package cli

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
	"github.com/spf13/cobra"

	"github.com/ecm/ssh-ecm/internal/audit"
	"github.com/ecm/ssh-ecm/internal/progress"
	"github.com/ecm/ssh-ecm/internal/sshx"
)

func newLsCmd() *cobra.Command {
	var (
		long    bool
		human   bool
		sortBy  string
		reverse bool
	)
	cmd := &cobra.Command{
		Use:               "ls <目标> [远端路径或通配符]",
		Short:             "列出远端目录（支持通配符与排序）",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			remote := "."
			if len(args) == 2 {
				remote = args[1]
			}
			opt := lsOptions{long: long, human: human, sortBy: sortBy, reverse: reverse}
			return withSFTP(args[0], "ls", remote, func(c *sftp.Client, _ *sshx.Conn) error {
				return sftpLsTo(os.Stdout, c, remote, opt)
			})
		},
	}
	cmd.Flags().BoolVarP(&long, "long", "l", false, "长格式显示")
	cmd.Flags().BoolVar(&human, "human", false, "人类可读大小（KiB/MiB）")
	cmd.Flags().StringVar(&sortBy, "sort", "name", "排序字段：name/size/time")
	cmd.Flags().BoolVar(&reverse, "reverse", false, "反向排序")
	return cmd
}

func newGetCmd() *cobra.Command {
	var (
		recursive   bool
		resume      bool
		dryRun      bool
		retry       int
		limit       string
		preserve    bool
		checksum    bool
		concurrency int
	)
	cmd := &cobra.Command{
		Use:               "get <目标> <远端路径|通配符> [本地路径]",
		Short:             "从远端下载文件（-r 递归、-c 续传、-n 预演）",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			remote := args[1]
			local := ""
			if len(args) == 3 {
				local = args[2]
			}
			opt, err := transferOptsFromFlags(recursive, resume, dryRun, retry, limit, preserve, checksum, concurrency, false)
			if err != nil {
				return err
			}
			return withSFTP(args[0], "get", strings.TrimSpace(remote+" -> "+local), func(c *sftp.Client, conn *sshx.Conn) error {
				return sftpGet(c, conn, remote, local, opt)
			})
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归下载目录")
	cmd.Flags().BoolVarP(&resume, "resume", "c", false, "断点续传：从本地已有大小继续")
	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "只打印计划，不下载")
	cmd.Flags().IntVar(&retry, "retry", 0, "失败重试次数（重试时自动续传）")
	cmd.Flags().StringVar(&limit, "limit", "", "限速，例如 5M / 500K（读侧）")
	cmd.Flags().BoolVar(&preserve, "preserve", false, "保留远端文件的 mtime")
	cmd.Flags().BoolVar(&checksum, "checksum", false, "传输后比对 sha256")
	cmd.Flags().IntVar(&concurrency, "concurrency", 0, "并发分块数（0/1 为串行）")
	return cmd
}

func newPutCmd() *cobra.Command {
	var (
		recursive   bool
		resume      bool
		dryRun      bool
		retry       int
		limit       string
		preserve    bool
		checksum    bool
		concurrency int
		atomic      bool
	)
	cmd := &cobra.Command{
		Use:               "put <目标> <本地路径|通配符> [远端路径]",
		Short:             "上传文件到远端（-r 递归、-c 续传、-n 预演）",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			local := args[1]
			remote := ""
			if len(args) == 3 {
				remote = args[2]
			}
			opt, err := transferOptsFromFlags(recursive, resume, dryRun, retry, limit, preserve, checksum, concurrency, atomic)
			if err != nil {
				return err
			}
			return withSFTP(args[0], "put", strings.TrimSpace(local+" -> "+remote), func(c *sftp.Client, conn *sshx.Conn) error {
				return sftpPut(c, conn, local, remote, opt)
			})
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归上传目录")
	cmd.Flags().BoolVarP(&resume, "resume", "c", false, "断点续传：从远端已有大小继续")
	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "只打印计划，不上传")
	cmd.Flags().IntVar(&retry, "retry", 0, "失败重试次数（重试时自动续传）")
	cmd.Flags().StringVar(&limit, "limit", "", "限速，例如 5M / 500K（读侧）")
	cmd.Flags().BoolVar(&preserve, "preserve", false, "保留本地文件的 mtime")
	cmd.Flags().BoolVar(&checksum, "checksum", false, "传输后比对 sha256")
	cmd.Flags().IntVar(&concurrency, "concurrency", 0, "并发分块数（0/1 为串行）")
	cmd.Flags().BoolVar(&atomic, "atomic", true, "先写临时文件再重命名（--atomic=false 关闭）")
	return cmd
}

func newRmCmd() *cobra.Command {
	var (
		recursive bool
		force     bool
		dryRun    bool
	)
	cmd := &cobra.Command{
		Use:               "rm <目标> <远端路径|通配符>...",
		Short:             "删除远端文件（-r 递归目录、-n 预演）",
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withSFTP(args[0], "rm", strings.Join(args[1:], " "), func(c *sftp.Client, _ *sshx.Conn) error {
				for _, pattern := range args[1:] {
					matches, err := expandRemote(c, pattern)
					if err != nil {
						if force {
							continue
						}
						return err
					}
					for _, remote := range matches {
						if err := sftpRemove(c, remote, recursive, force, dryRun); err != nil {
							return err
						}
					}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "递归删除目录")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "忽略不存在的路径")
	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "只打印将删除的路径")
	return cmd
}

// transferOptsFromFlags 把命令 flag 收敛成 transferOpts，并解析限速值。
func transferOptsFromFlags(recursive, resume, dryRun bool, retry int, limit string,
	preserve, checksum bool, concurrency int, atomic bool) (transferOpts, error) {

	bps, err := progress.ParseSize(limit)
	if err != nil {
		return transferOpts{}, fmt.Errorf("--limit 无效：%w", err)
	}
	if retry < 0 {
		return transferOpts{}, fmt.Errorf("--retry 不能为负数")
	}
	return transferOpts{
		recursive:   recursive,
		resume:      resume,
		dryRun:      dryRun,
		retry:       retry,
		limit:       bps,
		preserve:    preserve,
		atomic:      atomic,
		checksum:    checksum,
		concurrency: concurrency,
	}, nil
}

// withSFTP 复用 shell 的解析/ECM 查询/拨号流程，再在目标 SSH 连接上开 SFTP 子系统。
// 跳板机不需要额外处理：Dial 返回的已经是到目标机的 ssh.Client。
func withSFTP(target, action, detail string, fn func(*sftp.Client, *sshx.Conn) error) (err error) {
	if flagInfo {
		return fmt.Errorf("SFTP 命令不支持 -i/--info")
	}
	if strings.TrimSpace(flagSuUser) != "" {
		return fmt.Errorf("SFTP 命令不支持 -u/--su-user：SFTP 会话始终以 root 身份运行")
	}

	ci, err := resolveConn(target)
	if err != nil {
		return err
	}
	logger := audit.New(ci.cfg.Audit.Path)
	if logger.Enabled() {
		defer func() {
			ev := audit.Event{Action: action, Target: ci.target.Alias, IP: ci.ip, Port: ci.port,
				Jump: ci.jumpDesc, Detail: detail, OK: err == nil}
			if err != nil {
				ev.Err = err.Error()
			}
			_ = logger.Log(ev)
		}()
	}
	sshClient, err := ci.dial()
	if err != nil {
		return err
	}
	defer sshClient.Close()

	client, err := sftp.NewClient(sshClient.Client)
	if err != nil {
		return fmt.Errorf("建立 SFTP 会话失败（目标机可能未启用 sftp subsystem）：%w", err)
	}
	defer client.Close()
	return fn(client, sshClient)
}

// lsOptions 控制列出远端目录的显示与排序。
type lsOptions struct {
	long    bool
	human   bool
	sortBy  string
	reverse bool
}

func sftpLsTo(w io.Writer, c *sftp.Client, pattern string, opt lsOptions) error {
	if opt.sortBy == "" {
		opt.sortBy = "name"
	}
	switch opt.sortBy {
	case "name", "size", "time":
	default:
		return fmt.Errorf("未知排序字段 %q（可用：name/size/time）", opt.sortBy)
	}

	matches, err := expandRemote(c, pattern)
	if err != nil {
		return err
	}
	if len(matches) == 1 && !hasGlob(pattern) {
		info, err := c.Stat(matches[0])
		if err != nil {
			return fmt.Errorf("读取远端 %s 失败：%w", matches[0], err)
		}
		if !info.IsDir() {
			printFileInfo(w, info, opt)
			return nil
		}
		entries, err := c.ReadDir(matches[0])
		if err != nil {
			return fmt.Errorf("读取远端目录 %s 失败：%w", matches[0], err)
		}
		sortEntries(entries, opt)
		for _, e := range entries {
			printFileInfo(w, e, opt)
		}
		return nil
	}

	infos := make([]os.FileInfo, 0, len(matches))
	for _, m := range matches {
		info, err := c.Stat(m)
		if err != nil {
			return fmt.Errorf("读取远端 %s 失败：%w", m, err)
		}
		infos = append(infos, info)
	}
	sortEntries(infos, opt)
	for _, info := range infos {
		printFileInfo(w, info, opt)
	}
	return nil
}

func sortEntries(entries []os.FileInfo, opt lsOptions) {
	sort.Slice(entries, func(i, j int) bool {
		var less bool
		switch opt.sortBy {
		case "size":
			less = entries[i].Size() < entries[j].Size()
		case "time":
			less = entries[i].ModTime().Before(entries[j].ModTime())
		default:
			less = entries[i].Name() < entries[j].Name()
		}
		if opt.reverse {
			return !less
		}
		return less
	})
}

func printFileInfo(w io.Writer, info os.FileInfo, opt lsOptions) {
	name := info.Name()
	if !opt.long {
		if info.IsDir() {
			name += "/"
		}
		fmt.Fprintln(w, name)
		return
	}
	size := strconv.FormatInt(info.Size(), 10)
	if opt.human {
		size = progress.HumanBytes(info.Size())
	}
	fmt.Fprintf(w, "%s %10s %s %s\n",
		info.Mode().String(), size, info.ModTime().Format("2006-01-02 15:04"), name)
}

func hasGlob(s string) bool { return strings.ContainsAny(s, "*?[") }

// expandRemote 把通配符展开成排序后的远端路径列表；普通路径原样返回。
func expandRemote(c *sftp.Client, pattern string) ([]string, error) {
	if !hasGlob(pattern) {
		return []string{pattern}, nil
	}
	matches, err := c.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("匹配远端 %s 失败：%w", pattern, err)
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("远端没有匹配 %q 的文件", pattern)
	}
	sort.Strings(matches)
	return matches, nil
}

// expandLocal 把本地通配符展开成排序后的路径列表。
func expandLocal(pattern string) ([]string, error) {
	if !hasGlob(pattern) {
		return []string{pattern}, nil
	}
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("匹配本地 %s 失败：%w", pattern, err)
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("本地没有匹配 %q 的文件", pattern)
	}
	sort.Strings(matches)
	return matches, nil
}

func sftpRemove(c *sftp.Client, remote string, recursive, force, dryRun bool) error {
	info, err := c.Lstat(remote)
	if err != nil {
		if force {
			return nil
		}
		return fmt.Errorf("读取远端 %s 失败：%w", remote, err)
	}
	if info.IsDir() {
		if !recursive {
			return fmt.Errorf("%s 是目录，删除目录请加 -r", remote)
		}
		if path.Clean(remote) == "/" {
			return fmt.Errorf("拒绝递归删除根目录 %q", remote)
		}
		if dryRun {
			return walkRemote(c, remote, func(p string, _ os.FileInfo) error {
				fmt.Fprintf(os.Stdout, "将删除 %s\n", p)
				return nil
			})
		}
		return removeTree(c, remote)
	}
	if dryRun {
		fmt.Fprintf(os.Stdout, "将删除 %s\n", remote)
		return nil
	}
	if err := c.Remove(remote); err != nil {
		return fmt.Errorf("删除 %s 失败：%w", remote, err)
	}
	return nil
}

func removeTree(c *sftp.Client, root string) error {
	var paths []string
	w := c.Walk(root)
	for w.Step() {
		if err := w.Err(); err != nil {
			return fmt.Errorf("遍历远端 %s 失败：%w", root, err)
		}
		paths = append(paths, w.Path())
	}
	for i := len(paths) - 1; i >= 0; i-- {
		p := paths[i]
		info, err := c.Lstat(p)
		if err != nil {
			return fmt.Errorf("读取远端 %s 失败：%w", p, err)
		}
		if info.IsDir() {
			if err := c.RemoveDirectory(p); err != nil {
				return fmt.Errorf("删除目录 %s 失败：%w", p, err)
			}
			continue
		}
		if err := c.Remove(p); err != nil {
			return fmt.Errorf("删除 %s 失败：%w", p, err)
		}
	}
	return nil
}

func walkRemote(c *sftp.Client, root string, fn func(string, os.FileInfo) error) error {
	w := c.Walk(root)
	for w.Step() {
		if err := w.Err(); err != nil {
			return fmt.Errorf("遍历远端 %s 失败：%w", root, err)
		}
		if err := fn(w.Path(), w.Stat()); err != nil {
			return err
		}
	}
	return nil
}
