#!/usr/bin/env bash
# Builds a private Linux/amd64 deployment archive without printing credentials.
set -euo pipefail
umask 077
repo_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
artifact_dir=${1:-}
if [[ -z "$artifact_dir" || "$artifact_dir" != /* || ! -d "$artifact_dir" ]]; then
  echo "用法：bash deploy/package.sh 已存在的绝对输出目录" >&2
  exit 1
fi
if [[ ! -f "$repo_dir/backend/.env" ]]; then
  echo "缺少 backend/.env，请先配置模型。" >&2
  exit 1
fi
if awk -F= '/^[[:space:]]*SHIELDAGENT_MYSQL_DSN[[:space:]]*=/ {v=substr($0,index($0,"=")+1);gsub(/[[:space:]"\047]/,"",v); if(length(v)>0) exit 1}' "$repo_dir/backend/.env"; then
  :
else
  echo "当前使用MySQL；请单独规划数据库迁移，不能按本地JSON方式打包。" >&2
  exit 1
fi
stage_dir=$(mktemp -d "$artifact_dir/stage.XXXXXX")
mkdir -p "$stage_dir/hergis/backend" "$stage_dir/hergis/private" "$stage_dir/hergis/deploy" "$stage_dir/hergis/docs"
(
  cd "$repo_dir/backend"
  GOTOOLCHAIN=go1.25.0 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$stage_dir/hergis/backend/hergis-server" ./cmd/server
)
cp -a "$repo_dir/frontend" "$repo_dir/knowledge_base" "$stage_dir/hergis/"
cp -p "$repo_dir/docs/CASE_MEMORY.md" "$stage_dir/hergis/docs/"
cp -p "$repo_dir/backend/.env" "$stage_dir/hergis/private/backend.env"
chmod 0600 "$stage_dir/hergis/private/backend.env"
for name in install.sh hergis.service server.env.template nginx.conf.template README.md install-memory.sh hergis-memory.service powercontext.env.template powercontext-requirements.txt; do
  cp -p "$repo_dir/deploy/$name" "$stage_dir/hergis/deploy/"
done
if [[ -d "$repo_dir/backend/data" ]]; then
  cp -a "$repo_dir/backend/data" "$stage_dir/hergis/private/"
fi
archive=$(mktemp "$artifact_dir/hergis-linux-amd64.XXXXXX.tar.gz")
tar -czf "$archive" -C "$stage_dir" hergis
chmod 0600 "$archive"
echo "私有部署包已生成：$archive"
echo "包含模型配置和案件快照，请只通过SSH传输，不要放到网站目录。"
