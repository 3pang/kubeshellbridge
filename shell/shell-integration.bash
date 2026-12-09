#!/bin/bash
# KubeShellGate 会话启动脚本。
# 网关在把输出发给浏览器之前删除下面的私有标记：
#   ESC ] 7633 ; C BEL                         命令开始
#   ESC ] 7633 ; T ; <base64 命令文本> BEL     命令文本
#   ESC ] 7633 ; D ; <退出码> ; <base64> BEL   命令结束

export TERM="${TERM:-xterm-256color}"
export PATH="/usr/local/bin:${PATH}"
export SHELL=/bin/bash

HISTCONTROL=
unset HISTIGNORE
HISTSIZE=-1
HISTFILESIZE=-1
HISTFILE="${HOME}/.bash_history"
shopt -s cmdhist lithist histappend
set +H
set +e
set -o pipefail

KSG_LAST_HIST=""
KSG_TEXTED=0
KSG_IN_PROMPT=0
KSG_IN_DEBUG=0
KSG_EC=0

ksg_b64() {
  printf '%s' "$1" | base64 -w 0 2>/dev/null || printf '%s' "$1" | base64 | tr -d '\n'
}

ksg_hist_last() {
  HISTTIMEFORMAT= builtin history 1 2>/dev/null || true
}

# 在父 shell 中、每条用户命令的第一个简单命令之前，输出命令文本。
ksg_debug() {
  [[ "$KSG_IN_PROMPT" == 1 || "$KSG_IN_DEBUG" == 1 || "$KSG_TEXTED" == 1 ]] && return 0
  [[ -n "${COMP_LINE-}" ]] && return 0
  (( BASH_SUBSHELL != 0 )) && return 0
  case "$BASH_COMMAND" in
    KSG_*=*|ksg_*|local\ *|builtin\ *|history\ *)
      return 0
      ;;
  esac
  KSG_IN_DEBUG=1
  local line num cmd=""
  line=$(ksg_hist_last)
  num=$(printf '%s\n' "$line" | sed -n '1s/^[[:space:]]*\([0-9][0-9]*\).*/\1/p')
  if [[ -n "$num" && "$num" != "$KSG_LAST_HIST" ]]; then
    cmd=$(printf '%s\n' "$line" | sed '1s/^[[:space:]]*[0-9][0-9]*[[:space:]]*//')
    cmd=${cmd%$'\n'}
  else
    cmd=$BASH_COMMAND
  fi
  case "$cmd" in
    KSG_*=*|ksg_*|local\ *|"")
      KSG_IN_DEBUG=0
      return 0
      ;;
  esac
  KSG_TEXTED=1
  local b64
  b64=$(ksg_b64 "$cmd")
  printf '\033]7633;T;%s\007' "$b64"
  KSG_IN_DEBUG=0
  return 0
}

# 命令结束后输出退出码和 history 中的完整命令。history 序号未变化时不重复输出。
ksg_prompt() {
  local status=$KSG_EC
  local line num cmd="" b64
  line=$(ksg_hist_last)
  num=$(printf '%s\n' "$line" | sed -n '1s/^[[:space:]]*\([0-9][0-9]*\).*/\1/p')
  if [[ -n "$num" && "$num" != "$KSG_LAST_HIST" ]]; then
    KSG_LAST_HIST=$num
    cmd=$(printf '%s\n' "$line" | sed '1s/^[[:space:]]*[0-9][0-9]*[[:space:]]*//')
    cmd=${cmd%$'\n'}
    b64=$(ksg_b64 "$cmd")
    printf '\033]7633;D;%s;%s\007' "$status" "$b64"
  elif [[ "$KSG_TEXTED" == 1 ]]; then
    printf '\033]7633;D;%s;\007' "$status"
  fi
  KSG_TEXTED=0
  KSG_IN_PROMPT=0
  builtin history -a 2>/dev/null || true
}

if command -v kubectl >/dev/null 2>&1; then
  source <(kubectl completion bash 2>/dev/null) || true
fi
if command -v helm >/dev/null 2>&1; then
  source <(helm completion bash 2>/dev/null) || true
fi

# PS0 在命令执行前输出开始标记。\[ \] 表示这些字节不占光标宽度。
PS1='\[\033[32m\]\u@${CLUSTER_NAME:-cluster}\[\033[0m\]:\[\033[34m\]\w\[\033[0m\]\$ '
PS0='\[\033]7633;C\007\]'
trap 'ksg_debug' DEBUG
PROMPT_COMMAND='KSG_EC=$?; KSG_IN_PROMPT=1; ksg_prompt'

# 记录启动时的 history 序号，避免把上一次会话的最后一条命令记入本次审计。
KSG_LAST_HIST=$(printf '%s\n' "$(ksg_hist_last)" | sed -n '1s/^[[:space:]]*\([0-9][0-9]*\).*/\1/p')
KSG_TEXTED=0
KSG_IN_PROMPT=0
