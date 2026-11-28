# Настройка ретранслятора на VPS

Нужны Linux с systemd, Caddy, домен или поддомен с DNS-записью на VPS и доступные извне порты 80/443. На ПК и телефоне входящие порты открывать не нужно.

## Первая установка

1. Распакуй архив из [GitHub Releases](https://github.com/Awak3r/buffer/releases/latest). В распакованном каталоге выполни `uname -m`: для `x86_64` выбери `amd64`, для `aarch64` — `arm64`. Пример для amd64:
   ```bash
   sudo install -m 755 dist/buffer-relay-linux-amd64 /usr/local/bin/buffer-relay
   sudo install -m 644 buffer-relay.service /etc/systemd/system/buffer-relay.service
   ```
2. Создай `BUFFER_TOKEN` один раз. Команда не перезапишет существующий файл. Значение понадобится на ПК при первой привязке; просматривай его только в приватном терминале, не отправляй в чат и не копируй в логи.
   ```bash
   sudo sh -c 'umask 077; set -C; token=$(openssl rand -hex 32) && printf "BUFFER_TOKEN=%s\n" "$token" > /etc/buffer-relay.env'
   sudo systemctl daemon-reload
   sudo systemctl enable --now buffer-relay
   ```
3. Добавь блок из [`Caddyfile`](../Caddyfile) в конфигурацию Caddy, заменив `clip.example.com` своим поддоменом. Ретранслятор слушает только `127.0.0.1:8787`. Пример рассчитан на Caddy, запущенный на самом VPS; в контейнере `127.0.0.1` указывает на контейнер.
   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile
   sudo systemctl reload caddy
   curl -sS -o /dev/null -w '%{http_code}\n' https://clip.example.com/clip
   ```
   Ответ `401` без токена означает, что HTTPS-запрос дошёл до ретранслятора. Для привязки используй HTTPS-адрес без пути и значение из `/etc/buffer-relay.env`.

## Обновление и смена пары

- **Обновление:** замени бинарник командой `install` из первого шага, сохрани `/etc/buffer-relay.env` и выполни `sudo systemctl restart buffer-relay`. Для клиентов v0.3.x достаточно ретранслятора v0.2.0. При обновлении с v0.1.0 прокси с фильтрацией маршрутов должен пропускать `POST /pull` вместе с `POST /clip` и WebSocket `GET /desktop`.
- **Смена пары или утечка QR:** закрой Windows-клиент, замени `BUFFER_TOKEN` новым случайным значением, перезапусти службу и удали `%APPDATA%\Buffer\pair.bin` на ПК. Запусти клиент и привяжи телефон заново. Старый QR больше не пройдёт авторизацию.
- **Обновление APK с другой подписью:** если Android отклоняет обновление, удали старую версию, установи новый APK и снова отсканируй QR из **Pair phone…**.
