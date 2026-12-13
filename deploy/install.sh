#!/usr/bin/env bash
# First installation only. Existing application configuration/data is never
# replaced; inspect the existing deployment before planning an upgrade.
set -euo pipefail
umask 077

if [[ $EUID -ne 0 ]]; then
  echo "请使用 sudo bash deploy/install.sh http://服务器地址 执行。" >&2
  exit 1
fi
origin=${1:-}
if [[ ! "$origin" =~ ^http://[A-Za-z0-9][A-Za-z0-9.-]*$ ]]; then
  echo "请传入演示访问地址，例如 http://10.10.1.219，地址末尾不带斜杠。" >&2
  exit 1
fi
host=${origin#http://}
bundle_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
for item in /opt/hergis/current /etc/hergis/.env /etc/hergis/server.env /var/lib/hergis /etc/nginx/sites-available/hergis /etc/nginx/sites-enabled/hergis /etc/systemd/system/hergis.service; do
  if [[ -e "$item" || -L "$item" ]]; then
    echo "发现已有部署，已停止以保留原配置和数据：$item" >&2
    exit 1
  fi
done
if [[ $(uname -s) != Linux || $(uname -m) != x86_64 ]]; then
  echo "当前部署包适用于 Linux x86_64；请按目标架构重新编译。" >&2
  exit 1
fi
if [[ ! -x "$bundle_dir/backend/hergis-server" || ! -f "$bundle_dir/private/backend.env" || ! -f "$bundle_dir/frontend/index.html" ]]; then
  echo "部署包不完整，请使用 package.sh 生成的完整部署包。" >&2
  exit 1
fi
if [[ ! -d /run/systemd/system ]]; then
  echo "安装脚本需要使用 systemd 的 Ubuntu 云服务器。" >&2
  exit 1
fi
while IFS= read -r listener; do
  if [[ -n "$listener" && "$listener" != *nginx* ]]; then
    echo "80端口存在其他服务，请先检查端口安排。" >&2
    exit 1
  fi
done < <(ss -ltnp 'sport = :80' | tail -n +2)
while IFS= read -r listener; do
  if [[ -n "$listener" ]]; then
    echo "8082端口已被占用，请先检查后端端口安排。" >&2
    exit 1
  fi
done < <(ss -ltn 'sport = :8082' | tail -n +2)

apt-get update
DEBIAN_FRONTEND=noninteractive apt-get install -y nginx curl ca-certificates tesseract-ocr tesseract-ocr-chi-sim tesseract-ocr-eng poppler-utils antiword
if ! id hergis >/dev/null 2>&1; then
  useradd --system --home-dir /var/lib/hergis --shell /usr/sbin/nologin hergis
fi
install -d -m 0755 /opt/hergis /opt/hergis/releases
install -d -m 0750 -o root -g hergis /etc/hergis
install -d -m 0700 -o hergis -g hergis /var/lib/hergis
release_dir=$(mktemp -d /opt/hergis/releases/release.XXXXXX)
chmod 0755 "$release_dir"
install -d -m 0755 "$release_dir/backend"
install -m 0755 "$bundle_dir/backend/hergis-server" "$release_dir/backend/hergis-server"
cp -a "$bundle_dir/frontend" "$bundle_dir/knowledge_base" "$release_dir/"
find "$release_dir/frontend" "$release_dir/knowledge_base" -type d -exec chmod 0755 {} +
find "$release_dir/frontend" "$release_dir/knowledge_base" -type f -exec chmod 0644 {} +
ln -s "$release_dir" /opt/hergis/current
install -m 0640 -o root -g hergis "$bundle_dir/private/backend.env" /etc/hergis/.env
sed "s|__HERGIS_ORIGIN__|$origin|g" "$bundle_dir/deploy/server.env.template" > /etc/hergis/server.env
chmod 0600 /etc/hergis/server.env
if [[ -d "$bundle_dir/private/data" ]]; then
  cp -a "$bundle_dir/private/data/." /var/lib/hergis/
fi
chown -R hergis:hergis /var/lib/hergis
install -m 0644 "$bundle_dir/deploy/hergis.service" /etc/systemd/system/hergis.service
sed "s|__HERGIS_HOST__|$host|g" "$bundle_dir/deploy/nginx.conf.template" > /etc/nginx/sites-available/hergis
chmod 0644 /etc/nginx/sites-available/hergis
nginx -t
ln -s /etc/nginx/sites-available/hergis /etc/nginx/sites-enabled/hergis
nginx -t
systemctl daemon-reload
systemctl enable --now hergis.service
if ! curl --noproxy '*' -fsS --retry 8 --retry-connrefused --retry-delay 1 http://127.0.0.1:8082/healthz; then
  echo "后端启动失败，请执行 systemctl status hergis.service 检查。" >&2
  exit 1
fi
systemctl enable nginx
if systemctl is-active --quiet nginx; then
  systemctl reload nginx
else
  systemctl start nginx
fi
# A reload returns before Nginx has finished starting the new workers.
curl --noproxy '*' -fsS --retry 5 --retry-all-errors --retry-delay 1 -H "Host: $host" http://127.0.0.1/healthz
echo
echo "部署完成：$origin；仅需向演示访问者开放80端口，后端8082仅监听本机。"
echo "原浏览器身份不会随域名变化自动迁移；迁移的旧案件仍保留原归属。"
