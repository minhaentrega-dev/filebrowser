#!/bin/bash
# Watchdog do cofre MinhaNuvem: se o mount rclone cair mas a config ainda
# existir em /run/drive (cofre desbloqueado), remonta automaticamente.
# Se a config não existir (cofre trancado), não faz nada — nunca desbloqueia
# sozinho. Instalado em /opt/drive/watchdog.sh, rodado de minuto em minuto
# pelo drive-watchdog.timer.
set -u

CONFIG=/run/drive/rclone.conf
MOUNT=/mnt/drive

# Trancado: sem config na memória, nada a fazer.
[ -f "$CONFIG" ] || exit 0

# Uma execução por vez.
exec 9>/run/drive/watchdog.lock
flock -n 9 || exit 0

# Saudável? mountpoint presente e listagem responde (timeout evita travar
# num mount morto, "transport endpoint is not connected").
if mountpoint -q "$MOUNT" && timeout 10 ls "$MOUNT" >/dev/null 2>&1; then
  exit 0
fi

logger -t drive-watchdog "mount do cofre caiu com config presente; remontando"
fusermount3 -uz "$MOUNT" 2>/dev/null || umount -l "$MOUNT" 2>/dev/null || true
mkdir -p "$MOUNT"

# Reconfere a config logo antes de montar (auto-lock pode ter trancado
# no meio do caminho; nesse caso, não remonta).
[ -f "$CONFIG" ] || exit 0

rclone --config "$CONFIG" mount vault: "$MOUNT" --daemon \
  --vfs-cache-mode writes --dir-cache-time 10s --poll-interval 0 \
  --umask 077 --allow-other --uid 995 --gid 981
sleep 3

# Se o auto-lock trancou durante a remontagem (config sumiu), desmonta de
# novo para não deixar o cofre aberto além do prazo.
if [ ! -f "$CONFIG" ]; then
  logger -t drive-watchdog "config sumiu durante a remontagem (auto-lock); desmontando"
  fusermount3 -uz "$MOUNT" 2>/dev/null || umount -l "$MOUNT" 2>/dev/null || true
  exit 0
fi

if mountpoint -q "$MOUNT"; then
  logger -t drive-watchdog "cofre remontado com sucesso"
  systemctl start filebrowser caddy 2>/dev/null || true
else
  logger -t drive-watchdog "falha ao remontar o cofre"
  exit 1
fi
