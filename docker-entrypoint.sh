#!/bin/sh
# 校验只读挂载的 config.yaml 可读后，降权运行服务。
# 配置路径由命令行传入（Dockerfile CMD: -config /app/config.yaml），不读环境变量。
set -eu

CONFIG="/app/config.yaml"
prev=""
for arg in "$@"; do
  case "$prev" in
    -config) CONFIG="$arg" ;;
  esac
  case "$arg" in
    -config=*) CONFIG="${arg#-config=}" ;;
  esac
  prev="$arg"
done

if [ "$(id -u)" = "0" ]; then
  mkdir -p /data
  chown -R llmgate:llmgate /data
  if ! su-exec llmgate test -r "$CONFIG"; then
    echo "llmgate: config file $CONFIG is missing or not readable by user llmgate (uid 10001)." >&2
    echo "llmgate: put config.yaml at $CONFIG (copy config.example.yaml) and ensure it is world-readable, e.g. chmod 644 config.yaml." >&2
    exit 1
  fi
  exec su-exec llmgate /app/llmgate "$@"
fi

if [ ! -r "$CONFIG" ]; then
  echo "llmgate: config file $CONFIG is missing or unreadable." >&2
  exit 1
fi
exec /app/llmgate "$@"
