package cli

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// dirLister 抽象列目录，远端用 sftp.Client，本地用 os.ReadDir 适配，
// 测试里可以注入假目录。
type dirLister interface {
	ReadDir(dir string) ([]os.FileInfo, error)
}

var sftpCommands = []string{
	"cd", "chmod", "exit", "get", "help", "lcd", "lls", "lpwd", "ls",
	"mkdir", "mv", "put", "pwd", "reget", "reput", "rm", "rmdir", "quit", "bye", "?",
}

// tokenAt 找出光标前的一个词（不含空格）及起点，供 Tab 补全替换。
func tokenAt(line []rune, pos int) (token string, start int) {
	if pos > len(line) {
		pos = len(line)
	}
	start = pos
	for start > 0 && !unicode.IsSpace(line[start-1]) {
		start--
	}
	return string(line[start:pos]), start
}

// commonPrefix 返回候选的公共前缀；按 rune 处理，避免截断中文。
func commonPrefix(items []string) string {
	if len(items) == 0 {
		return ""
	}
	p := []rune(items[0])
	for _, it := range items[1:] {
		rs := []rune(it)
		if len(rs) < len(p) {
			p = p[:len(rs)]
		}
		for i := range p {
			if p[i] != rs[i] {
				p = p[:i]
				break
			}
		}
	}
	return string(p)
}

func prefixMatches(items []string, prefix string) []string {
	var out []string
	for _, it := range items {
		if strings.HasPrefix(it, prefix) {
			out = append(out, it)
		}
	}
	return out
}

// completionKind 判断当前参数该按远端还是本地路径补全；空字符串表示不补全。
func completionKind(cmd string, argIndex int) string {
	switch cmd {
	case "cd", "ls", "mkdir", "rmdir", "rm", "mv":
		return "remote"
	case "lcd", "lls":
		return "local"
	case "chmod":
		if argIndex == 2 {
			return "remote"
		}
	case "get", "reget":
		switch argIndex {
		case 1:
			return "remote"
		case 2:
			return "local"
		}
	case "put", "reput":
		switch argIndex {
		case 1:
			return "local"
		case 2:
			return "remote"
		}
	}
	return ""
}

func (s *sftpShell) complete(line []rune, pos int) ([]string, int) {
	token, start := tokenAt(line, pos)
	words := strings.Fields(strings.TrimSpace(string(line[:start])))
	if len(words) == 0 {
		return prefixMatches(sftpCommands, token), start
	}

	cmd := strings.ToLower(words[0])
	argIndex := 1
	for _, w := range words[1:] {
		if w == "-" || !strings.HasPrefix(w, "-") {
			argIndex++
		}
	}
	switch completionKind(cmd, argIndex) {
	case "remote":
		return s.completeRemote(token, start)
	case "local":
		return s.completeLocal(token, start)
	}
	return nil, start
}

func (s *sftpShell) completeRemote(token string, start int) ([]string, int) {
	tok, quote := stripQuote(token)
	if s.remoteList == nil {
		return nil, start
	}
	cands := completePath(s.remoteList.ReadDir, tok, path.Dir, path.Base, path.Join, s.remotePath)
	return quoteCandidates(cands, quote), start
}

func (s *sftpShell) completeLocal(token string, start int) ([]string, int) {
	tok, quote := stripQuote(token)
	list := func(dir string) ([]os.FileInfo, error) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		out := make([]os.FileInfo, 0, len(entries))
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, info)
		}
		return out, nil
	}
	cands := completePath(list, tok, filepath.Dir, filepath.Base, filepath.Join, s.resolveLocalDir)
	return quoteCandidates(cands, quote), start
}

func (s *sftpShell) resolveLocalDir(dir string) string {
	switch {
	case dir == "" || dir == ".":
		return s.localDir
	case strings.HasPrefix(dir, "~"):
		return filepath.Join(homeDir(), strings.TrimPrefix(dir, "~"))
	case filepath.IsAbs(dir):
		return filepath.Clean(dir)
	default:
		return filepath.Join(s.localDir, dir)
	}
}

// completePath 按"目录 + 前缀"列出候选；目录补 "/"，隐藏文件只在显式输入 . 时出现。
func completePath(list func(string) ([]os.FileInfo, error), token string, dirOf, baseOf func(string) string, join func(...string) string, resolve func(string) string) []string {
	if token == "" {
		token = "."
	}
	var dir, base string
	if strings.HasSuffix(token, "/") || token == "." {
		dir = strings.TrimSuffix(token, "/")
		if dir == "" {
			dir = "/"
		}
		base = ""
	} else {
		dir, base = dirOf(token), baseOf(token)
	}
	entries, err := list(resolve(dir))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, base) {
			continue
		}
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(base, ".") {
			continue
		}
		cand := name
		if dir != "." {
			cand = join(dir, name)
		}
		if e.IsDir() && !strings.HasSuffix(cand, "/") {
			cand += "/"
		}
		out = append(out, cand)
	}
	sort.Strings(out)
	return out
}

func stripQuote(token string) (string, string) {
	switch {
	case strings.HasPrefix(token, "\""):
		return strings.TrimPrefix(token, "\""), "\""
	case strings.HasPrefix(token, "'"):
		return strings.TrimPrefix(token, "'"), "'"
	}
	return token, ""
}

func quoteCandidates(items []string, quote string) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		switch {
		case quote != "":
			out = append(out, quote+it+quote)
		case strings.ContainsAny(it, " "):
			out = append(out, "\""+it+"\"")
		default:
			out = append(out, it)
		}
	}
	return out
}
