#!/usr/bin/env bash
# 非交互最小验证集。交互 shell / 选择器 / su 请按提示手工验证。
set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091
source "$DIR/env.sh"

PASS=0
FAIL=0
OUT="$(mktemp)"
SF_LOCAL="$(mktemp)"
SF_DOWN="$(mktemp)"
SF_JUMP="$(mktemp)"
SF_DIR="$(mktemp -d)"
SF_OUT="$(mktemp -d)"
SF_BATCH="$(mktemp)"
SF_INT="$(mktemp)"
RES_FULL="$(mktemp)"
RES_PART="$(mktemp)"
RES_DOWN="$(mktemp)"
SYNC_DIR="$(mktemp -d)"
FWD_LOG="$(mktemp)"
trap 'rm -f "$OUT" "$SF_LOCAL" "$SF_DOWN" "$SF_JUMP" "$SF_BATCH" "$SF_INT" "$RES_FULL" "$RES_PART" "$RES_DOWN" "$FWD_LOG"; rm -rf "$SF_DIR" "$SF_OUT" "$SYNC_DIR"' EXIT

pass() { PASS=$((PASS + 1)); printf '  PASS  %s\n' "$1"; }
fail() {
  FAIL=$((FAIL + 1))
  printf '  FAIL  %s\n' "$1"
  [ -s "$OUT" ] && sed 's/^/        /' "$OUT" | tail -8
}

expect_ok() {
  local desc="$1"; shift
  if "$@" >"$OUT" 2>&1; then pass "$desc"; else fail "$desc"; fi
}
expect_out() {
  local desc="$1" want="$2"; shift 2
  if "$@" >"$OUT" 2>&1 && grep -qF -- "$want" "$OUT"; then pass "$desc"; else fail "$desc"; fi
}
expect_not_out() {
  local desc="$1" bad="$2"; shift 2
  if "$@" >"$OUT" 2>&1 && ! grep -qF -- "$bad" "$OUT"; then pass "$desc"; else fail "$desc"; fi
}
expect_code() {
  local desc="$1" want="$2"; shift 2
  "$@" >"$OUT" 2>&1
  local got=$?
  if [ "$got" -eq "$want" ]; then
    pass "$desc"
  else
    printf '        期望退出码 %s，实际 %s\n' "$want" "$got" >>"$OUT"
    fail "$desc"
  fi
}
expect_fail() {
  local desc="$1"; shift
  if "$@" >"$OUT" 2>&1; then fail "$desc"; else pass "$desc"; fi
}

echo "== 基础 =="
expect_out  "version 输出版本"                  "ssh-ecm v"      ssh-ecm version
expect_ok   "list 解析 servers.csv"                              ssh-ecm list
expect_out  "list 显示 CSV 标签/端口"            "test;direct"    ssh-ecm list
expect_out  "web1 -i 从 mock ECM 取到 IP"        "172.28.0.10"    ssh-ecm web1 -i
expect_out  "web1 -i 打印 ECM 返回的 root 密码"  "Root@Test123" ssh-ecm web1 -i
expect_not_out "web1 -v 不打印密码"              "Root@Test123" ssh-ecm -v web1 "hostname"

echo "== 直连 =="
expect_out  "web1 执行 hostname"                 "target"         ssh-ecm web1 "hostname"
expect_out  "web1 --no-jump 以 root 执行 whoami" "root"           ssh-ecm web1 --no-jump "whoami"
expect_code "远端退出码透传（exit 7）"           7                ssh-ecm web1 "exit 7"

echo "== 跳板 =="
expect_out  "db1 -j bastion 经跳板执行"          "target"         ssh-ecm db1 -j bastion "hostname"
expect_out  "web2 显式跳板"                     "target"         ssh-ecm web2 "hostname"
expect_out  "web3 空跳板列直连"                   "跳板：直连"      ssh-ecm -v web3 "hostname"
expect_out  "裸 IP 默认直连"                     "跳板：直连"      ssh-ecm -v 172.28.0.10 "hostname"

echo "== SFTP =="
printf 'sftp verify\n' >"$SF_LOCAL"
printf 'nested\n' >"$SF_DIR/nested.txt"
ssh-ecm rm -rf web1 /tmp/ecm-verify.txt /tmp/ecm-verify-jump.txt /tmp/ecm-verify-dir >/dev/null 2>&1 || true

expect_ok   "put 上传文件"                        ssh-ecm put web1 "$SF_LOCAL" /tmp/ecm-verify.txt
expect_out  "ls 列出远端文件"                      "ecm-verify.txt" ssh-ecm ls web1 /tmp
expect_ok   "get 下载文件"                        ssh-ecm get web1 /tmp/ecm-verify.txt "$SF_DOWN"
if cmp -s "$SF_LOCAL" "$SF_DOWN"; then
  pass "get 内容一致"
else
  printf '下载内容与上传内容不一致\n' >"$OUT"
  fail "get 内容一致"
fi

expect_ok   "跳板模式 put"                        ssh-ecm put db1 "$SF_LOCAL" /tmp/ecm-verify-jump.txt
expect_ok   "跳板模式 get"                        ssh-ecm get db1 /tmp/ecm-verify-jump.txt "$SF_JUMP"
if cmp -s "$SF_LOCAL" "$SF_JUMP"; then
  pass "跳板模式 get 内容一致"
else
  printf '跳板下载内容与上传内容不一致\n' >"$OUT"
  fail "跳板模式 get 内容一致"
fi

expect_ok   "put -r 上传目录"                     ssh-ecm put -r web1 "$SF_DIR" /tmp/ecm-verify-dir
expect_out  "ls 列出远端子文件"                    "nested.txt" ssh-ecm ls web1 /tmp/ecm-verify-dir
expect_ok   "get -r 下载目录"                     ssh-ecm get -r web1 /tmp/ecm-verify-dir "$SF_OUT"
if cmp -s "$SF_DIR/nested.txt" "$SF_OUT/nested.txt"; then
  pass "递归下载内容一致"
else
  printf '递归下载内容不一致\n' >"$OUT"
  fail "递归下载内容一致"
fi

echo "== 交互式 SFTP =="
expect_out  "交互式 sftp pwd 输出远端目录"        "/root"          bash -c "printf 'pwd\\nexit\\n' | ssh-ecm sftp web1"
printf 'put %s /tmp/ecm-int.txt\nget /tmp/ecm-int.txt %s\nls /tmp\nrm /tmp/ecm-int.txt\nexit\n' "$SF_LOCAL" "$SF_INT" >"$SF_BATCH"
if ssh-ecm sftp web1 <"$SF_BATCH" >"$OUT" 2>&1 && grep -qF "B/s" "$OUT" && grep -qF "ecm-int.txt" "$OUT"; then
  pass "交互式 put/get 带速率、ls 可见文件"
else
  fail "交互式 put/get 带速率、ls 可见文件"
fi
if cmp -s "$SF_LOCAL" "$SF_INT"; then
  pass "交互式 get 内容一致"
else
  printf '交互式下载内容不一致\n' >"$OUT"
  fail "交互式 get 内容一致"
fi
expect_not_out "交互式 rm 已删除远端文件"          "ecm-int.txt"    ssh-ecm ls web1 /tmp

echo "== 断点续传 =="
head -c 262144 /dev/urandom >"$RES_FULL"
head -c 100000 "$RES_FULL" >"$RES_PART"
ssh-ecm rm -f web1 /tmp/ecm-resume.bin >/dev/null 2>&1 || true
expect_ok   "续传上传：先传半个文件"                ssh-ecm put web1 "$RES_PART" /tmp/ecm-resume.bin
expect_out  "续传上传：补传并显示续传标识"          "续传上传"       ssh-ecm put -c web1 "$RES_FULL" /tmp/ecm-resume.bin
expect_ok   "续传后取回校验"                      ssh-ecm get web1 /tmp/ecm-resume.bin "$RES_DOWN"
if cmp -s "$RES_FULL" "$RES_DOWN"; then
  pass "续传上传内容一致"
else
  printf '续传上传后内容不一致\n' >"$OUT"
  fail "续传上传内容一致"
fi
head -c 100000 "$RES_FULL" >"$RES_DOWN"
expect_out  "续传下载：补全剩余部分"                "续传下载"       ssh-ecm get -c web1 /tmp/ecm-resume.bin "$RES_DOWN"
if cmp -s "$RES_FULL" "$RES_DOWN"; then
  pass "续传下载内容一致"
else
  printf '续传下载后内容不一致\n' >"$OUT"
  fail "续传下载内容一致"
fi
expect_out  "已完整时跳过"                        "跳过（本地已完整）" ssh-ecm get -c web1 /tmp/ecm-resume.bin "$RES_DOWN"
printf 'x' >>"$RES_DOWN"
expect_fail "本地比远端大应报错"                    ssh-ecm get -c web1 /tmp/ecm-resume.bin "$RES_DOWN"
expect_fail "远端比本地大应报错"                    ssh-ecm put -c web1 "$RES_PART" /tmp/ecm-resume.bin
head -c 50000 "$RES_FULL" >"$RES_DOWN"
printf 'reget /tmp/ecm-resume.bin %s\nexit\n' "$RES_DOWN" >"$SF_BATCH"
expect_ok   "交互式 reget 续传"                    ssh-ecm sftp web1 <"$SF_BATCH"
if cmp -s "$RES_FULL" "$RES_DOWN"; then
  pass "交互式 reget 内容一致"
else
  printf '交互式续传内容不一致\n' >"$OUT"
  fail "交互式 reget 内容一致"
fi
ssh-ecm rm -f web1 /tmp/ecm-resume.bin >/dev/null 2>&1 || true

echo "== 配置与诊断 =="
rm -f /tmp/ssh-ecm-audit.jsonl
expect_out  "config validate 通过"                "校验通过"        ssh-ecm config validate
expect_out  "config validate JSON"                "\"servers\""     ssh-ecm config validate --json
expect_out  "doctor 自检通过"                     "doctor 通过"    ssh-ecm doctor web1
expect_out  "doctor --connect 验证登录链路"        "SSH 连通性"      ssh-ecm doctor web1 --connect
expect_out  "list --json"                        "\"alias\""       ssh-ecm list --json
expect_out  "known-hosts 列出目标指纹"             "172.28.0.10"     ssh-ecm known-hosts list
printf '10.99.99.99 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOWkZ0kZ0kZ0kZ0kZ0kZ0kZ0kZ0kZ0kZ0kZ0kZ0\n' >>"$SSH_ECM_CONFIG_DIR/known_hosts"
expect_out  "known-hosts rm"                      "已删除"          ssh-ecm known-hosts rm 10.99.99.99
expect_not_out "known-hosts 已移除"                "10.99.99.99"     ssh-ecm known-hosts list

echo "== 通配符与预演 =="
printf 'g1\n' >"$SF_DIR/ecm-g1.txt"
printf 'g2\n' >"$SF_DIR/ecm-g2.txt"
ssh-ecm put web1 "$SF_DIR/ecm-g1.txt" /tmp/ecm-g1.txt >/dev/null 2>&1
ssh-ecm put web1 "$SF_DIR/ecm-g2.txt" /tmp/ecm-g2.txt >/dev/null 2>&1
expect_out  "ls 通配符"                           "ecm-g2.txt"      ssh-ecm ls web1 '/tmp/ecm-g*.txt'
expect_out  "get --dry-run 只打印计划"             "将下载"          ssh-ecm get -n web1 '/tmp/ecm-g*.txt' "$SF_OUT"
expect_ok   "get 通配符批量下载"                   ssh-ecm get web1 '/tmp/ecm-g*.txt' "$SF_OUT"
if cmp -s "$SF_DIR/ecm-g1.txt" "$SF_OUT/ecm-g1.txt"; then
  pass "通配符下载内容一致"
else
  printf '通配符下载内容不一致\n' >"$OUT"
  fail "通配符下载内容一致"
fi
expect_out  "rm --dry-run 只打印计划"              "将删除"          ssh-ecm rm -n web1 '/tmp/ecm-g*.txt'
expect_ok   "rm 通配符删除"                        ssh-ecm rm -f web1 '/tmp/ecm-g*.txt'
expect_not_out "通配符文件已删除"                  "ecm-g1.txt"      ssh-ecm ls web1 /tmp

echo "== 原子/校验/并发/限速 =="
head -c 524288 /dev/urandom >"$RES_FULL"
ssh-ecm rm -f web1 /tmp/ecm-fast.bin >/dev/null 2>&1 || true
expect_ok   "原子上传 + 校验 + 并发"                ssh-ecm put --checksum --concurrency 4 web1 "$RES_FULL" /tmp/ecm-fast.bin
expect_ok   "并发下载 + 校验 + 保留 mtime"          ssh-ecm get --checksum --concurrency 4 --preserve web1 /tmp/ecm-fast.bin "$RES_PART"
if cmp -s "$RES_FULL" "$RES_PART"; then
  pass "并发传输内容一致"
else
  printf '并发传输内容不一致\n' >"$OUT"
  fail "并发传输内容一致"
fi
expect_ok   "限速下载"                             ssh-ecm get --limit 2M web1 /tmp/ecm-fast.bin "$RES_DOWN"

echo "== 增量同步 =="
mkdir -p "$SYNC_DIR/sub"
printf 'one\n' >"$SYNC_DIR/a.txt"
printf 'two\n' >"$SYNC_DIR/sub/b.txt"
expect_out  "sync 首次上传 2 个"                    "上传/更新 2"     ssh-ecm sync web1 "$SYNC_DIR" /tmp/ecm-sync
expect_out  "sync 二次全部跳过"                     "跳过 2"          ssh-ecm sync web1 "$SYNC_DIR" /tmp/ecm-sync
printf 'changed\n' >"$SYNC_DIR/a.txt"
expect_out  "sync 增量上传 1 个"                    "上传/更新 1"     ssh-ecm sync web1 "$SYNC_DIR" /tmp/ecm-sync
ssh-ecm put web1 "$SF_LOCAL" /tmp/ecm-sync/extra.txt >/dev/null 2>&1
expect_out  "sync --delete 删除多余文件"            "删除 1"          ssh-ecm sync --delete web1 "$SYNC_DIR" /tmp/ecm-sync
expect_not_out "sync 已删除多余文件"                "extra.txt"       ssh-ecm ls web1 /tmp/ecm-sync

echo "== 多级跳板 =="
expect_out  "多级跳板 edge 到 target"               "target"          ssh-ecm web1 -j edge "hostname"
expect_out  "多级跳板 -v 显示完整链路"              "→"               ssh-ecm -v web1 -j edge "hostname"

echo "== 端口转发 =="
FWD_PORT=22222
ssh-ecm forward web1 -L 127.0.0.1:$FWD_PORT:172.28.0.10:22 >"$FWD_LOG" 2>&1 &
FWD_PID=$!
FWD_READY=""
for _ in $(seq 1 50); do
  if (echo >/dev/tcp/127.0.0.1/$FWD_PORT) 2>/dev/null; then FWD_READY=1; break; fi
  sleep 0.1
done
FWD_BANNER="$(timeout 2 bash -c "exec 3<>/dev/tcp/127.0.0.1/$FWD_PORT; head -c 4 <&3" 2>/dev/null || true)"
if [ -n "$FWD_READY" ] && [ "$FWD_BANNER" = "SSH-" ]; then
  pass "forward -L 转发到目标 22"
else
  printf 'banner=%q ready=%q\n%s\n' "$FWD_BANNER" "$FWD_READY" "$(cat "$FWD_LOG" 2>/dev/null)" >"$OUT"
  fail "forward -L 转发到目标 22"
fi
kill -INT "$FWD_PID" 2>/dev/null || true
wait "$FWD_PID" 2>/dev/null || true

echo "== 审计与录制 =="
if [ -s /tmp/ssh-ecm-audit.jsonl ] && grep -q '"action":"put"' /tmp/ssh-ecm-audit.jsonl; then
  pass "审计日志记录登录事件"
else
  printf '审计日志内容异常：%s\n' "$(head -3 /tmp/ssh-ecm-audit.jsonl 2>/dev/null)" >"$OUT"
  fail "审计日志记录登录事件"
fi
if stat -c '%a' /tmp/ssh-ecm-audit.jsonl 2>/dev/null | grep -qx '600'; then
  pass "审计日志权限 0600"
else
  fail "审计日志权限 0600"
fi
REC="$(mktemp)"
if command -v script >/dev/null 2>&1; then
  printf 'exit\n' | script -qec "ssh-ecm web1 --record $REC" /dev/null >/dev/null 2>&1 || true
  if head -1 "$REC" 2>/dev/null | grep -q '\"version\":2'; then
    pass "会话录制生成 cast 文件"
  else
    printf '录制文件内容：%s\n' "$(head -2 "$REC" 2>/dev/null)" >"$OUT"
    fail "会话录制生成 cast 文件"
  fi
  if printf 'ls /tm\t\nexit\n' | script -qec "ssh-ecm sftp web1" /dev/null 2>&1 | grep -q '/tmp/'; then
    pass "pty 下 Tab 补全"
  else
    fail "pty 下 Tab 补全"
  fi
else
  echo "  SKIP  录制与 pty 补全（缺少 script 命令）"
fi
rm -f "$REC"
ssh-ecm rm -rf web1 /tmp/ecm-sync /tmp/ecm-fast.bin >/dev/null 2>&1 || true

expect_fail "get 目录未加 -r 应报错"              ssh-ecm get web1 /tmp/ecm-verify-dir
expect_fail "SFTP 命令不支持 -i"                  ssh-ecm ls web1 /tmp -i
expect_fail "SFTP 命令不支持 -u"                  ssh-ecm ls web1 /tmp -u app

expect_ok   "rm 删除文件"                        ssh-ecm rm web1 /tmp/ecm-verify.txt /tmp/ecm-verify-jump.txt
expect_ok   "rm -r 删除目录"                     ssh-ecm rm -r web1 /tmp/ecm-verify-dir

echo "== 安全与错误路径 =="
expect_out  "TOFU 已记录目标机指纹"              "172.28.0.10"    grep -F "172.28.0.10" "$SSH_ECM_CONFIG_DIR/known_hosts"
expect_out  "TOFU 已记录跳板机指纹"              "12223"          grep -F "12223" "$SSH_ECM_CONFIG_DIR/known_hosts"
expect_fail "未知目标查询失败"                                    ssh-ecm nope -i
expect_fail "-j 未指定别名应报错"                                ssh-ecm web1 -j

echo
echo "结果：$PASS 通过，$FAIL 失败"
[ "$FAIL" -eq 0 ]
