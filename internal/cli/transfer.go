package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/term"

	"github.com/ecm/ssh-ecm/internal/progress"
	"github.com/ecm/ssh-ecm/internal/sshx"
)

// transferOpts 收敛 get/put/sync 的所有传输开关，避免参数列表继续膨胀。
type transferOpts struct {
	recursive   bool
	resume      bool
	dryRun      bool
	retry       int
	limit       int64
	preserve    bool
	atomic      bool
	checksum    bool
	concurrency int
}

// dirStats 用于递归结束后打印汇总。
type dirStats struct {
	files int
	bytes int64
}

func (s *dirStats) add(size int64) {
	s.files++
	s.bytes += size
}

// sftpGet 支持通配符：匹配多个远端文件时，本地路径必须是目录。
func sftpGet(c *sftp.Client, conn *sshx.Conn, remote, local string, opt transferOpts) error {
	matches, err := expandRemote(c, remote)
	if err != nil {
		return err
	}
	if len(matches) > 1 {
		if local == "" {
			local = "."
		}
		st, err := os.Stat(local)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("匹配到 %d 个远端文件，本地路径 %q 必须是已存在的目录", len(matches), local)
		}
		for _, m := range matches {
			base := filepath.Base(filepath.FromSlash(strings.TrimSuffix(m, "/")))
			if err := sftpGetOne(c, conn, m, filepath.Join(local, base), opt); err != nil {
				return err
			}
		}
		return nil
	}
	return sftpGetOne(c, conn, matches[0], local, opt)
}

func sftpGetOne(c *sftp.Client, conn *sshx.Conn, remote, local string, opt transferOpts) error {
	info, err := c.Stat(remote)
	if err != nil {
		return fmt.Errorf("读取远端 %s 失败：%w", remote, err)
	}

	cleanRemote := strings.TrimSuffix(remote, "/")
	if cleanRemote == "" {
		cleanRemote = "/"
	}
	if local == "" {
		local = filepath.Base(filepath.FromSlash(cleanRemote))
		if local == "." || local == string(filepath.Separator) || local == "" {
			return fmt.Errorf("无法从远端路径 %q 推断本地文件名", remote)
		}
	}

	if info.IsDir() {
		if !opt.recursive {
			return fmt.Errorf("%s 是目录，下载目录请加 -r", remote)
		}
		if opt.dryRun {
			return printRemoteTree(c, remote, local)
		}
		start := time.Now()
		stats, err := getDir(c, conn, cleanRemote, local, opt)
		if err != nil {
			return err
		}
		printDirSummary("下载", stats, time.Since(start))
		return nil
	}

	if st, err := os.Stat(local); err == nil && st.IsDir() {
		local = filepath.Join(local, filepath.Base(filepath.FromSlash(cleanRemote)))
	}
	if opt.dryRun {
		fmt.Fprintf(os.Stdout, "将下载 %s (%s) → %s\n", remote, progress.HumanBytes(info.Size()), local)
		return nil
	}
	return getFile(c, conn, remote, local, info, opt)
}

func getDir(c *sftp.Client, conn *sshx.Conn, remote, local string, opt transferOpts) (dirStats, error) {
	var stats dirStats
	err := walkRemote(c, remote, func(p string, info os.FileInfo) error {
		rel := strings.TrimPrefix(p, remote)
		rel = strings.TrimPrefix(rel, "/")
		dst := local
		if rel != "" {
			dst = filepath.Join(local, filepath.FromSlash(rel))
		}
		if info.IsDir() {
			mode := info.Mode().Perm()
			if mode == 0 {
				mode = 0o755
			}
			return os.MkdirAll(dst, mode)
		}
		if err := getFile(c, conn, p, dst, info, opt); err != nil {
			return err
		}
		stats.add(info.Size())
		return nil
	})
	return stats, err
}

// sftpPut 支持本地通配符：匹配多个文件时，远端路径必须是目录。
func sftpPut(c *sftp.Client, conn *sshx.Conn, local, remote string, opt transferOpts) error {
	matches, err := expandLocal(local)
	if err != nil {
		return err
	}
	if len(matches) > 1 {
		if remote == "" {
			remote = "."
		}
		if st, err := c.Stat(remote); err != nil || !st.IsDir() {
			if err := c.MkdirAll(remote); err != nil {
				return fmt.Errorf("创建远端目录 %s 失败：%w", remote, err)
			}
		}
		for _, m := range matches {
			if err := sftpPutOne(c, conn, m, path.Join(remote, filepath.Base(m)), opt); err != nil {
				return err
			}
		}
		return nil
	}
	return sftpPutOne(c, conn, matches[0], remote, opt)
}

func sftpPutOne(c *sftp.Client, conn *sshx.Conn, local, remote string, opt transferOpts) error {
	info, err := os.Stat(local)
	if err != nil {
		return fmt.Errorf("读取本地 %s 失败：%w", local, err)
	}

	cleanLocal := filepath.Clean(local)
	if remote == "" {
		remote = filepath.Base(cleanLocal)
		if remote == "." || remote == string(filepath.Separator) || remote == "" {
			return fmt.Errorf("无法从本地路径 %q 推断远端文件名", local)
		}
	}
	remote = path.Clean(remote)

	if info.IsDir() {
		if !opt.recursive {
			return fmt.Errorf("%s 是目录，上传目录请加 -r", local)
		}
		if opt.dryRun {
			return printLocalTree(cleanLocal, remote)
		}
		start := time.Now()
		stats, err := putDir(c, conn, cleanLocal, remote, opt)
		if err != nil {
			return err
		}
		printDirSummary("上传", stats, time.Since(start))
		return nil
	}

	if st, err := c.Stat(remote); err == nil && st.IsDir() {
		remote = path.Join(remote, filepath.Base(cleanLocal))
	}
	if opt.dryRun {
		fmt.Fprintf(os.Stdout, "将上传 %s (%s) → %s\n", local, progress.HumanBytes(info.Size()), remote)
		return nil
	}
	return putFile(c, conn, local, remote, info, opt)
}

func putDir(c *sftp.Client, conn *sshx.Conn, local, remote string, opt transferOpts) (dirStats, error) {
	var stats dirStats
	err := filepath.Walk(local, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(local, p)
		if err != nil {
			return err
		}
		dst := remote
		if rel != "." {
			dst = path.Join(remote, filepath.ToSlash(rel))
		}
		if info.IsDir() {
			if err := c.MkdirAll(dst); err != nil {
				return fmt.Errorf("创建远端目录 %s 失败：%w", dst, err)
			}
			_ = c.Chmod(dst, info.Mode().Perm())
			return nil
		}
		if err := putFile(c, conn, p, dst, info, opt); err != nil {
			return err
		}
		stats.add(info.Size())
		return nil
	})
	return stats, err
}

func getFile(c *sftp.Client, conn *sshx.Conn, remote, local string, info os.FileInfo, opt transferOpts) error {
	attempts := opt.retry + 1
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			time.Sleep(retryBackoff(attempt - 1))
		}
		lastErr = getFileOnce(c, conn, remote, local, info, opt, opt.resume || attempt > 1)
		if lastErr == nil {
			return nil
		}
		if !retryable(lastErr) {
			return lastErr
		}
	}
	return lastErr
}

func getFileOnce(c *sftp.Client, conn *sshx.Conn, remote, local string, info os.FileInfo, opt transferOpts, resume bool) error {
	size := info.Size()
	offset := int64(0)
	if resume {
		var have int64
		if st, err := os.Stat(local); err == nil && !st.IsDir() {
			have = st.Size()
		}
		var done bool
		var err error
		offset, done, err = resumeOffset(have, size)
		if err != nil {
			return fmt.Errorf("续传下载 %s 失败：%w", remote, err)
		}
		if done {
			fmt.Fprintf(os.Stderr, "跳过（本地已完整）：%s\n", local)
			return nil
		}
	}

	rf, err := c.Open(remote)
	if err != nil {
		return fmt.Errorf("打开远端 %s 失败：%w", remote, err)
	}
	defer rf.Close()
	if offset > 0 {
		if _, err := rf.Seek(offset, io.SeekStart); err != nil {
			return fmt.Errorf("远端 %s 定位到第 %d 字节失败：%w", remote, offset, err)
		}
	}

	if dir := filepath.Dir(local); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建本地目录 %s 失败：%w", dir, err)
		}
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}

	label := "下载 " + remote
	if offset > 0 {
		label = "续传下载 " + remote
	}
	m := newMeter(label, size-offset)

	if opt.concurrency > 1 && offset == 0 && opt.limit <= 0 && size > 0 {
		if err := copyConcurrentDownload(rf, local, size, mode, opt.concurrency, m); err != nil {
			m.Abort()
			return err
		}
	} else {
		flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		if offset > 0 {
			flags = os.O_WRONLY | os.O_APPEND
		}
		w, err := os.OpenFile(local, flags, mode)
		if err != nil {
			return fmt.Errorf("创建本地文件 %s 失败：%w", local, err)
		}
		var src io.Reader = rf
		if opt.limit > 0 {
			src = progress.NewLimiter(src, opt.limit)
		}
		if _, err := io.Copy(w, io.TeeReader(src, m)); err != nil {
			m.Abort()
			w.Close()
			return fmt.Errorf("写入本地文件 %s 失败：%w", local, err)
		}
		if err := w.Close(); err != nil {
			m.Abort()
			return fmt.Errorf("关闭本地文件 %s 失败：%w", local, err)
		}
	}
	m.Finish()

	_ = os.Chmod(local, mode)
	if opt.preserve {
		_ = os.Chtimes(local, info.ModTime(), info.ModTime())
	}
	if opt.checksum {
		if err := verifyChecksum(conn, local, remote); err != nil {
			return err
		}
	}
	return nil
}

func putFile(c *sftp.Client, conn *sshx.Conn, local, remote string, info os.FileInfo, opt transferOpts) error {
	attempts := opt.retry + 1
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			time.Sleep(retryBackoff(attempt - 1))
		}
		lastErr = putFileOnce(c, conn, local, remote, info, opt, opt.resume || attempt > 1)
		if lastErr == nil {
			return nil
		}
		if !retryable(lastErr) {
			return lastErr
		}
	}
	return lastErr
}

func putFileOnce(c *sftp.Client, conn *sshx.Conn, local, remote string, info os.FileInfo, opt transferOpts, resume bool) error {
	size := info.Size()
	offset := int64(0)
	if resume {
		var have int64
		if st, err := c.Stat(remote); err == nil && !st.IsDir() {
			have = st.Size()
		}
		var done bool
		var err error
		offset, done, err = resumeOffset(have, size)
		if err != nil {
			return fmt.Errorf("续传上传 %s 失败：%w", remote, err)
		}
		if done {
			fmt.Fprintf(os.Stderr, "跳过（远端已完整）：%s\n", remote)
			return nil
		}
	}

	rf, err := os.Open(local)
	if err != nil {
		return fmt.Errorf("打开本地 %s 失败：%w", local, err)
	}
	defer rf.Close()
	if offset > 0 {
		if _, err := rf.Seek(offset, io.SeekStart); err != nil {
			return fmt.Errorf("本地 %s 定位到第 %d 字节失败：%w", local, offset, err)
		}
	}

	if dir := path.Dir(remote); dir != "." && dir != "/" {
		if err := c.MkdirAll(dir); err != nil {
			return fmt.Errorf("创建远端目录 %s 失败：%w", dir, err)
		}
	}

	target := remote
	useTemp := opt.atomic && offset == 0
	if useTemp {
		target = fmt.Sprintf("%s.ssh-ecm-%d.part", remote, os.Getpid())
	}

	var wf *sftp.File
	if offset > 0 {
		wf, err = c.OpenFile(remote, os.O_WRONLY|os.O_APPEND)
	} else {
		wf, err = c.Create(target)
	}
	if err != nil {
		return fmt.Errorf("创建远端文件 %s 失败：%w", target, err)
	}
	cleanup := func() {
		if useTemp {
			_ = c.Remove(target)
		}
	}

	label := "上传 " + local
	if offset > 0 {
		label = "续传上传 " + local
	}
	m := newMeter(label, size-offset)

	var src io.Reader = rf
	if opt.limit > 0 {
		src = progress.NewLimiter(src, opt.limit)
	}
	var copyErr error
	if opt.concurrency > 1 && offset == 0 {
		_, copyErr = wf.ReadFromWithConcurrency(io.TeeReader(src, m), opt.concurrency)
	} else {
		_, copyErr = io.Copy(wf, io.TeeReader(src, m))
	}
	if copyErr != nil {
		m.Abort()
		wf.Close()
		cleanup()
		return fmt.Errorf("上传 %s 失败：%w", remote, copyErr)
	}
	if err := wf.Close(); err != nil {
		m.Abort()
		cleanup()
		return fmt.Errorf("关闭远端文件 %s 失败：%w", remote, err)
	}
	m.Finish()

	if useTemp {
		if err := renameOverwrite(c, target, remote); err != nil {
			cleanup()
			return fmt.Errorf("重命名远端文件 %s → %s 失败：%w", target, remote, err)
		}
	}
	if mode := info.Mode().Perm(); mode != 0 {
		_ = c.Chmod(remote, mode)
	}
	if opt.preserve {
		_ = c.Chtimes(remote, info.ModTime(), info.ModTime())
	}
	if opt.checksum {
		if err := verifyChecksum(conn, local, remote); err != nil {
			return err
		}
	}
	return nil
}

// copyConcurrentDownload 分块并发读远端、写本地；进度用 Meter（已加锁）。
func copyConcurrentDownload(rf *sftp.File, local string, size int64, mode os.FileMode, conc int, m *progress.Meter) error {
	w, err := os.OpenFile(local, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return fmt.Errorf("创建本地文件 %s 失败：%w", local, err)
	}
	if err := w.Truncate(size); err != nil {
		w.Close()
		return fmt.Errorf("预分配本地文件 %s 失败：%w", local, err)
	}

	if conc < 1 {
		conc = 1
	}
	if conc > 16 {
		conc = 16
	}
	const chunk = 1 << 20

	var (
		mu       sync.Mutex
		next     int64
		firstErr error
		wg       sync.WaitGroup
	)
	setErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
	}

	for i := 0; i < conc; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, chunk)
			for {
				mu.Lock()
				off := next
				next += chunk
				failed := firstErr != nil
				mu.Unlock()
				if failed || off >= size {
					return
				}
				n := chunk
				if off+int64(n) > size {
					n = int(size - off)
				}
				read, rerr := rf.ReadAt(buf[:n], off)
				if read > 0 {
					if _, werr := w.WriteAt(buf[:read], off); werr != nil {
						setErr(fmt.Errorf("写入本地文件 %s 失败：%w", local, werr))
						return
					}
					_, _ = m.Write(buf[:read])
				}
				if rerr != nil && rerr != io.EOF {
					setErr(fmt.Errorf("读取远端数据失败：%w", rerr))
					return
				}
				if read < n {
					return
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		w.Close()
		return firstErr
	}
	return w.Close()
}

func resumeOffset(have, total int64) (offset int64, done bool, err error) {
	if have < 0 {
		have = 0
	}
	switch {
	case have == 0:
		return 0, false, nil
	case have == total:
		return 0, true, nil
	case have > total:
		return 0, false, fmt.Errorf("已有 %d 字节，比完整文件 %d 字节还大", have, total)
	default:
		return have, false, nil
	}
}

func retryBackoff(attempt int) time.Duration {
	d := time.Second << uint(attempt-1)
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d
}

func retryable(err error) bool {
	return err != nil && !errors.Is(err, os.ErrPermission) && !errors.Is(err, os.ErrNotExist)
}

func verifyChecksum(conn *sshx.Conn, local, remote string) error {
	if conn == nil {
		return fmt.Errorf("--checksum 需要可用的 SSH 会话")
	}
	localSum, err := fileSHA256(local)
	if err != nil {
		return err
	}
	remoteSum, err := remoteSHA256(conn, remote)
	if err != nil {
		return err
	}
	if localSum != remoteSum {
		return fmt.Errorf("校验失败：%s 的 sha256 为 %s，%s 为 %s", local, localSum, remote, remoteSum)
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", fmt.Errorf("打开 %s 计算校验失败：%w", p, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("计算 %s 校验失败：%w", p, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func remoteSHA256(conn *sshx.Conn, remote string) (string, error) {
	sess, err := conn.Client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建远端校验会话失败：%w", err)
	}
	defer sess.Close()
	out, err := sess.Output("sha256sum -- " + shellQuote(remote))
	if err != nil {
		return "", fmt.Errorf("远端执行 sha256sum 失败（目标机可能没有 sha256sum）：%w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", fmt.Errorf("远端 sha256sum 输出为空")
	}
	return fields[0], nil
}

// shellQuote 用单引号转义任意远端路径，避免命令注入。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// renameOverwrite 处理部分 sftp-server 在目标已存在时拒绝 SSH_FXP_RENAME 的情况：
// 先尝试直接 rename，失败再删目标后重试（退化为非原子覆盖）。
func renameOverwrite(c *sftp.Client, oldPath, newPath string) error {
	if err := c.Rename(oldPath, newPath); err == nil {
		return nil
	}
	if err := c.Remove(newPath); err != nil {
		return err
	}
	return c.Rename(oldPath, newPath)
}

func printDirSummary(action string, stats dirStats, d time.Duration) {
	if stats.files == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "%s完成：%d 个文件，%s，用时 %s（%s/s）\n",
		action, stats.files, progress.HumanBytes(stats.bytes), progress.HumanDuration(d),
		progress.HumanBytes(int64(float64(stats.bytes)/d.Seconds())))
}

func printRemoteTree(c *sftp.Client, remote, local string) error {
	return walkRemote(c, remote, func(p string, info os.FileInfo) error {
		if info.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, remote), "/")
		dst := local
		if rel != "" {
			dst = filepath.Join(local, filepath.FromSlash(rel))
		}
		fmt.Fprintf(os.Stdout, "将下载 %s (%s) → %s\n", p, progress.HumanBytes(info.Size()), dst)
		return nil
	})
}

func printLocalTree(local, remote string) error {
	return filepath.Walk(local, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(local, p)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stdout, "将上传 %s (%s) → %s\n", p, progress.HumanBytes(info.Size()), path.Join(remote, filepath.ToSlash(rel)))
		return nil
	})
}

// newMeter 把传输进度写到 stderr：不干扰 ls 结果和管道输出。
func newMeter(label string, total int64) *progress.Meter {
	return progress.New(os.Stderr, label, total, term.IsTerminal(int(os.Stderr.Fd())))
}
