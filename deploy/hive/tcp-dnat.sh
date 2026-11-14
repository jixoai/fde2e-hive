#!/usr/bin/env bash
# TCP 隧道宿主入口自愈：把 20000-20999/tcp DNAT 到当前 frps 容器 IP。
#
# 为什么不用 docker `ports:`：1000 个发布端口会让 userland-proxy 起上千进程，
# 小内存 SWAS 会被打满（2026-11-14 实证）。iptables 规则不随重启保留，且 frps
# 容器 recreate 后 IP 会变，所以由 systemd unit 在开机/部署时幂等重装。
#
# 用法：sudo /opt/fde2e/hive/bin/tcp-dnat.sh
# 失败语义：等不到容器 IP 或规则安装失败 → 非 0 退出，由 systemd 记录。
set -euo pipefail

ROOT=${HIVE_ROOT:-/opt/fde2e/hive}
ENV_FILE="$ROOT/.env"
CONTAINER=${HIVE_FRPS_CONTAINER:-fde2e-hive-frps}

TCP_MIN=$(grep -E '^TUNNEL_TCP_PORT_MIN=' "$ENV_FILE" | cut -d= -f2 | tr -d ' \r' || true)
TCP_MAX=$(grep -E '^TUNNEL_TCP_PORT_MAX=' "$ENV_FILE" | cut -d= -f2 | tr -d ' \r' || true)
TCP_MIN=${TCP_MIN:-20000}
TCP_MAX=${TCP_MAX:-20999}

FRPS_IP=""
for _ in $(seq 1 60); do
  FRPS_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$CONTAINER" 2>/dev/null | awk '{print $1}')
  [ -n "$FRPS_IP" ] && break
  sleep 2
done
if [ -z "$FRPS_IP" ]; then
  echo "tcp-dnat: container $CONTAINER not found / no IP after 120s" >&2
  exit 1
fi

# 幂等：先清掉同 dport 段的旧 DNAT（容器 IP 变化后旧规则必须消失），再装新规则。
# FORWARD 只清目标为当前 IP 的旧规则；若 IP 变了，旧 IP 的 ACCEPT 规则也一并清掉。
while iptables -t nat -D PREROUTING -p tcp --dport "$TCP_MIN:$TCP_MAX" -j DNAT --to-destination "$FRPS_IP" 2>/dev/null; do :; done
while iptables -D FORWARD -p tcp -d "$FRPS_IP" --dport "$TCP_MIN:$TCP_MAX" -j ACCEPT 2>/dev/null; do :; done
# 清掉同段指向其它旧容器 IP 的残留 DNAT（避免 frps recreate 后双规则）。
iptables -t nat -S PREROUTING | awk -v min="$TCP_MIN" -v max="$TCP_MAX" '
  index($0, "--dport " min ":" max) && /DNAT --to-destination/ { print $0 }
' | sed 's/^-A /-D /' | while read -r rule; do
  # shellcheck disable=SC2086
  iptables -t nat $rule 2>/dev/null || true
done

iptables -t nat -A PREROUTING -p tcp --dport "$TCP_MIN:$TCP_MAX" -j DNAT --to-destination "$FRPS_IP"
iptables -A FORWARD -p tcp -d "$FRPS_IP" --dport "$TCP_MIN:$TCP_MAX" -j ACCEPT
echo "tcp-dnat: $TCP_MIN-$TCP_MAX -> $FRPS_IP"
