package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// 严格的 YAML 解码：字段名写错、类型不对、重复键都会在加载阶段报错，
// 并尽量给出行号与"是不是想写 xxx"的提示，避免配置静默失效。

var envNameRe = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

// yamlTypeSections 把 Go 类型名映射到配置里的段落名，用于组织报错文字。
var yamlTypeSections = map[string]string{
	"Config":         "顶层",
	"APIConfig":      "api 段",
	"RequestConfig":  "api.request 段",
	"SuccessConfig":  "api.success 段",
	"ExtractConfig":  "api.extract 段",
	"InfoConfig":     "api.info 段",
	"InfoRowConfig":  "api.info.rows 里的一行",
	"DefaultsConfig": "defaults 段",
	"JumpConfig":     "jumps 段里的一台跳板机",
	"AliasConfig":    "aliases 段里的一个别名",
}

var yamlStructTypes = map[string]reflect.Type{
	"Config":         reflect.TypeOf(Config{}),
	"APIConfig":      reflect.TypeOf(APIConfig{}),
	"RequestConfig":  reflect.TypeOf(RequestConfig{}),
	"SuccessConfig":  reflect.TypeOf(SuccessConfig{}),
	"ExtractConfig":  reflect.TypeOf(ExtractConfig{}),
	"InfoConfig":     reflect.TypeOf(InfoConfig{}),
	"InfoRowConfig":  reflect.TypeOf(InfoRowConfig{}),
	"DefaultsConfig": reflect.TypeOf(DefaultsConfig{}),
	"JumpConfig":     reflect.TypeOf(JumpConfig{}),
	"AliasConfig":    reflect.TypeOf(AliasConfig{}),
}

// decodeStrict 严格解码 config.yaml：未知字段、类型错误、重复键都会报错。
// 返回的 yamlLineIndex 用于给语义校验错误补充行号。
func decodeStrict(path string, data []byte) (*Config, *yamlLineIndex, error) {
	var doc yaml.Node
	decDoc := yaml.NewDecoder(bytes.NewReader(data))
	if err := decDoc.Decode(&doc); err != nil {
		if err == io.EOF { // 空文件按"全部使用默认值"处理
			return &Config{}, nil, nil
		}
		return nil, nil, formatDecodeError(path, err)
	}
	// Decode 成功时 doc 一定至少有一个内容节点（空文件在上面按 EOF 处理）。
	cfg := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return nil, nil, formatDecodeError(path, err)
	}

	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, nil, fmt.Errorf("解析配置 %s 失败：只允许一个 YAML 文档，检测到多余内容", path)
	}
	return cfg, &yamlLineIndex{root: resolveNode(&doc)}, nil
}

// formatDecodeError 把 yaml.v3 的英文报错整理成中文，并保留行号。
func formatDecodeError(path string, err error) error {
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msgs := make([]string, 0, len(te.Errors))
		for _, raw := range te.Errors {
			msgs = append(msgs, describeYAMLError(raw))
		}
		return fmt.Errorf("解析配置 %s 失败：\n  %s", path, strings.Join(msgs, "\n  "))
	}
	return fmt.Errorf("解析配置 %s 失败：%w", path, err)
}

var (
	yamlLineRe    = regexp.MustCompile("^line (\\d+): (.*)$")
	yamlUnknownRe = regexp.MustCompile("^field (\\S+) not found in (?:type|struct) (\\S+)$")
	yamlDupKeyRe  = regexp.MustCompile("^mapping key \"?([^\"]+)\"? already defined at line (\\d+)$")
)

func describeYAMLError(raw string) string {
	line, msg := 0, raw
	if m := yamlLineRe.FindStringSubmatch(raw); m != nil {
		line, _ = strconv.Atoi(m[1])
		msg = m[2]
	}
	prefix := ""
	if line > 0 {
		prefix = fmt.Sprintf("第 %d 行：", line)
	}
	if m := yamlUnknownRe.FindStringSubmatch(msg); m != nil {
		return prefix + unknownFieldHint(m[1], m[2])
	}
	if m := yamlDupKeyRe.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("%s重复的键 %q（第 %s 行已经定义过）", prefix, m[1], m[2])
	}
	return prefix + msg
}

func unknownFieldHint(field, fullType string) string {
	typeName := strings.TrimPrefix(fullType, "config.")
	section := yamlTypeSections[typeName]
	if section == "" {
		section = typeName + " 段"
	}
	fields := yamlFieldNames(typeName)
	avail := strings.Join(fields, ", ")
	hint := ""
	if s := closestField(field, fields); s != "" {
		hint = fmt.Sprintf("；是不是想写 %q？", s)
	}
	if avail == "" {
		return fmt.Sprintf("%s不认识的字段 %q%s", section, field, hint)
	}
	return fmt.Sprintf("%s不认识的字段 %q（可用：%s）%s", section, field, avail, hint)
}

// yamlFieldNames 返回结构体在 YAML 里允许出现的字段名（来自 yaml tag）。
func yamlFieldNames(typeName string) []string {
	t, ok := yamlStructTypes[typeName]
	if !ok {
		return nil
	}
	names := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("yaml")
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// closestField 在允许的字段里找拼写最接近的一个；差得太远就不猜，避免误导。
func closestField(bad string, allowed []string) string {
	bad = strings.ToLower(bad)
	best, bestDist := "", -1
	for _, a := range allowed {
		low := strings.ToLower(a)
		if low == bad {
			continue
		}
		d := levenshtein(bad, low)
		prefix := strings.HasPrefix(low, bad) || strings.HasPrefix(bad, low)
		if !(d <= 2 || (prefix && d <= 3)) {
			continue
		}
		if bestDist < 0 || d < bestDist {
			best, bestDist = a, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = minInt(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func minInt(vals ...int) int {
	m := vals[0]
	for _, v := range vals[1:] {
		if v < m {
			m = v
		}
	}
	return m
}

// yamlLineIndex 按路径（如 jumps/bastion/host）查配置里出现的行号，查不到返回 0。
type yamlLineIndex struct {
	root *yaml.Node
}

func (li *yamlLineIndex) at(path ...string) int {
	if li == nil || li.root == nil || len(path) == 0 {
		return 0
	}
	return findLine(li.root, path)
}

func findLine(n *yaml.Node, path []string) int {
	n = resolveNode(n)
	if n == nil || n.Kind != yaml.MappingNode || len(path) == 0 {
		return 0
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Value != path[0] {
			continue
		}
		if len(path) == 1 {
			return k.Line
		}
		return findLine(v, path[1:])
	}
	return 0
}

func resolveNode(n *yaml.Node) *yaml.Node {
	for n != nil {
		switch {
		case n.Kind == yaml.AliasNode:
			n = n.Alias
		case n.Kind == yaml.DocumentNode && len(n.Content) == 1:
			n = n.Content[0]
		default:
			return n
		}
	}
	return nil
}
