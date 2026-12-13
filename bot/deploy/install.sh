#!/usr/bin/env bash
# Установка или обновление бота на сервере (Debian/Ubuntu). Запуск: sudo bash bot/deploy/install.sh
set -euo pipefail
GO_VERSION=1.22.12
cd "$(dirname "$0")/.."

if ! command -v go >/dev/null || ! go version | grep -qE 'go1\.(2[2-9]|[3-9][0-9])'; then
  echo "Устанавливаю Go ${GO_VERSION}…"
  curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz
  rm -rf /usr/local/go && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz
fi
export PATH=/usr/local/go/bin:$PATH

echo "Проверяю код тестами…"
go test -short ./...  # полный прогон с «годом хаоса» — на машине разработчика: go test ./...
echo "Собираю…"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /usr/local/bin/lessonbot .

id lessonbot >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin lessonbot
install -d -m 700 /etc/lessonbot
if [ ! -f /etc/lessonbot/lessonbot.env ]; then
  install -m 600 deploy/lessonbot.env.example /etc/lessonbot/lessonbot.env
  echo "Заполни /etc/lessonbot/lessonbot.env (nano /etc/lessonbot/lessonbot.env) и запусти скрипт ещё раз."
  exit 0
fi
# Секреты: файл читает только root (systemd передаёт значения боту при запуске). При каждом запуске скрипта
# права выставляются заново — даже если их случайно ослабили.
chown root:root /etc/lessonbot /etc/lessonbot/lessonbot.env
chmod 700 /etc/lessonbot
chmod 600 /etc/lessonbot/lessonbot.env
install -m 644 deploy/lessonbot.service /etc/systemd/system/lessonbot.service
systemctl daemon-reload
systemctl enable --now lessonbot
systemctl restart lessonbot
sleep 2
systemctl --no-pager status lessonbot | head -5
echo "Готово. Логи: journalctl -u lessonbot -f"
