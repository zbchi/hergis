#!/usr/bin/env bash
# Installs the optional local memory service without changing backend settings.
set -euo pipefail
umask 077
deploy_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [[ $(id -u) != 0 ]]; then
  echo "请使用 sudo bash deploy/install-memory.sh" >&2
  exit 1
fi
id hergis >/dev/null
python3 -m pip --version >/dev/null
# The runtime packages must be readable by the unprivileged service account.
umask 022
python3 -m venv --without-pip /opt/hergis/powercontext-venv
python3 -m pip --python /opt/hergis/powercontext-venv/bin/python install \
  --requirement "$deploy_dir/powercontext-requirements.txt"
chmod 0755 /opt/hergis/powercontext-venv
umask 077
install -d -m 0755 /etc/hergis
if [[ ! -e /etc/hergis/powercontext.env ]]; then
  install -m 0600 "$deploy_dir/powercontext.env.template" /etc/hergis/powercontext.env
fi
install -m 0644 "$deploy_dir/hergis-memory.service" /etc/systemd/system/hergis-memory.service
systemctl daemon-reload
systemctl enable --now hergis-memory.service
curl --noproxy '*' --fail --silent --show-error --retry 12 --retry-connrefused --retry-delay 1 \
  http://127.0.0.1:18083/health/live
echo "本地记忆服务已安装；在后端配置中启用 SHIELDAGENT_MEMORY_URL 后生效。"
