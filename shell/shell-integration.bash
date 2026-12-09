#!/bin/bash
# KubeShellGate shell integration.
# The gateway strips these private markers before the browser sees them:
#   ESC ] 7633 ; C BEL
#   ESC ] 7633 ; T ; <base64-command> BEL
#   ESC ] 7633 ; D ; <exit> ; <base64-command> BEL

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

PS1='\[\033[32m\]\u@${CLUSTER_NAME:-cluster}\[\033[0m\]:\[\033[34m\]\w\[\033[0m\]\$ '
PS0='\[\033]7633;C\007\]'
trap 'ksg_debug' DEBUG
PROMPT_COMMAND='KSG_EC=$?; KSG_IN_PROMPT=1; ksg_prompt'

KSG_LAST_HIST=$(printf '%s\n' "$(ksg_hist_last)" | sed -n '1s/^[[:space:]]*\([0-9][0-9]*\).*/\1/p')
KSG_TEXTED=0
KSG_IN_PROMPT=0
