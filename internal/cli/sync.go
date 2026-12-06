package cli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"github.com/spf13/cobra"

	"github.com/ecm/ssh-ecm/internal/progress"
	"github.com/ecm/ssh-ecm/internal/sshx"
)

func newSyncCmd() *cobra.Command {
	var (
		deleteExtra bool
		dryRun      bool
		checksum    bool
		retry       int
		limit       string
		concurrency int
	)
	cmd := &cobra.Command{
		Use:               "sync <目标> <本地目录> <远端目录>",
		Short:             "增量同步本地目录到远端（按 size+mtime，--delete 清理多余文件）",
		Args:              cobra.ExactArgs(3),
		ValidArgsFunction: completeTargets,
		RunE: func(cmd *cobra.Command, args []string) error {
			opt, err := transferOptsFromFlags(false, false, dryRun, retry, limit, true, checksum, concurrency, true)
			if err != nil {
				return err
			}
			return withSFTP(args[0], "sync", args[1]+" -> "+args[2], func(c *sftp.Client, conn *sshx.Conn) error {
				return sftpSync(c, conn, args[1], args[2], opt, deleteExtra)
			})
		},
	}
	cmd.Flags().BoolVar(&deleteExtra, "delete", false, "删除远端多出来的文件")
	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "只打印计划")
	cmd.Flags().BoolVar(&checksum, "checksum", false, "每个传输完成后比对 sha256")
	cmd.Flags().IntVar(&retry, "retry", 0, "失败重试次数")
	cmd.Flags().StringVar(&limit, "limit", "", "限速，例如 5M")
	cmd.Flags().IntVar(&concurrency, "concurrency", 0, "并发分块数")
	return cmd
}

// sftpSync 把本地目录增量推到远端。mtime 容差 1s，sync 会顺便保留 mtime，
// 否则下一次比较会认为所有文件都变了。
func sftpSync(c *sftp.Client, conn *sshx.Conn, localRoot, remoteRoot string, opt transferOpts, deleteExtra bool) error {
	localRoot, err := filepath.Abs(localRoot)
	if err != nil {
		return err
	}
	st, err := os.Stat(localRoot)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("本地目录 %s 不存在或不是目录", localRoot)
	}
	remoteRoot = path.Clean(remoteRoot)

	start := time.Now()
	var (
		uploaded, skipped, removed int
		bytes                      int64
		localFiles                 = map[string]bool{}
		localDirs                  = map[string]bool{}
	)
	err = filepath.Walk(localRoot, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(localRoot, p)
		if err != nil {
			return err
		}
		remote := remoteRoot
		if rel != "." {
			remote = path.Join(remoteRoot, filepath.ToSlash(rel))
		}
		if info.IsDir() {
			localDirs[remote] = true
			if opt.dryRun {
				if _, err := c.Stat(remote); err != nil {
					fmt.Fprintf(os.Stdout, "将创建目录 %s\n", remote)
				}
				return nil
			}
			if err := c.MkdirAll(remote); err != nil {
				return fmt.Errorf("创建远端目录 %s 失败：%w", remote, err)
			}
			return nil
		}
		localFiles[remote] = true
		want := info.Size()
		if rst, err := c.Stat(remote); err == nil && !rst.IsDir() &&
			rst.Size() == want && absDuration(rst.ModTime().Sub(info.ModTime())) <= time.Second {
			skipped++
			return nil
		}
		if opt.dryRun {
			fmt.Fprintf(os.Stdout, "将上传 %s (%s) → %s\n", p, progress.HumanBytes(want), remote)
			uploaded++
			bytes += want
			return nil
		}
		if err := putFile(c, conn, p, remote, info, opt); err != nil {
			return err
		}
		uploaded++
		bytes += want
		return nil
	})
	if err != nil {
		return err
	}

	if deleteExtra {
		n, err := syncDelete(c, remoteRoot, localFiles, localDirs, opt.dryRun)
		if err != nil {
			return err
		}
		removed = n
	}

	if opt.dryRun {
		fmt.Fprintf(os.Stdout, "同步预演：上传/更新 %d 个文件（%s），跳过 %d 个，删除 %d 个\n",
			uploaded, progress.HumanBytes(bytes), skipped, removed)
		return nil
	}
	fmt.Fprintf(os.Stderr, "同步完成：上传/更新 %d 个文件（%s），跳过 %d 个，删除 %d 个，用时 %s（%s/s）\n",
		uploaded, progress.HumanBytes(bytes), skipped, removed,
		progress.HumanDuration(time.Since(start)),
		progress.HumanBytes(int64(float64(bytes)/time.Since(start).Seconds())))
	return nil
}

// syncDelete 删除远端多余文件与空目录（--delete）。
func syncDelete(c *sftp.Client, root string, keepFiles, keepDirs map[string]bool, dryRun bool) (int, error) {
	var files, dirs []string
	w := c.Walk(root)
	for w.Step() {
		if err := w.Err(); err != nil {
			return 0, fmt.Errorf("遍历远端 %s 失败：%w", root, err)
		}
		p := w.Path()
		if p == root {
			continue
		}
		if w.Stat().IsDir() {
			dirs = append(dirs, p)
		} else if !keepFiles[p] {
			files = append(files, p)
		}
	}
	count := 0
	for _, p := range files {
		if dryRun {
			fmt.Fprintf(os.Stdout, "将删除 %s\n", p)
			count++
			continue
		}
		if err := c.Remove(p); err != nil {
			return count, fmt.Errorf("删除远端 %s 失败：%w", p, err)
		}
		count++
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, p := range dirs {
		if keepDirs[p] {
			continue
		}
		if dryRun {
			fmt.Fprintf(os.Stdout, "将删除空目录 %s\n", p)
			continue
		}
		if err := c.RemoveDirectory(p); err != nil && !strings.Contains(err.Error(), "not empty") {
			return count, fmt.Errorf("删除远端目录 %s 失败：%w", p, err)
		}
	}
	return count, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
