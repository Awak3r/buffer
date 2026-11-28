# Настройка ретранслятора на VPS

Нужны Linux с systemd, Caddy, домен или поддомен с DNS-записью на VPS и доступные извне порты 80/443. На ПК и телефоне входящие порты открывать не нужно.

## Первая установка

1. Распаковать архив из [GitHub Releases](https://github.com/Awak3r/buffer/releases/latest). В распакованном каталоге выполнить `uname -m` и выбрать сборку: `amd64` для `x86_64`, `arm64` для `aarch64`. Пример для amd64:
   ```bash
   sudo install -m 755 dist/buffer-relay-linux-amd64 /usr/local/bin/buffer-relay
   sudo install -m 644 buffer-relay.service /etc/systemd/system/buffer-relay.service
   ```
2. Создать `BUFFER_TOKEN` один раз. Команда не перезаписывает существующий файл. Токен требуется при первой привязке на ПК; его значение не должно попадать в чат или журналы.
   ```bash
   sudo sh -c 'umask 077; set -C; token=$(openssl rand -hex 32) && printf "BUFFER_TOKEN=%s\n" "$token" > /etc/buffer-relay.env'
   sudo systemctl daemon-reload
   sudo systemctl enable --now buffer-relay
   ```
3. Добавить блок из [`Caddyfile`](../Caddyfile) в конфигурацию Caddy, заменив `clip.example.com` на домен ретранслятора. Ретранслятор слушает только `127.0.0.1:8787`. Пример рассчитан на Caddy, запущенный на самом VPS; в контейнере `127.0.0.1` указывает на контейнер.
   ```bash
   sudo caddy validate --config /etc/caddy/Caddyfile
   sudo systemctl reload caddy
   curl -sS -o /dev/null -w '%{http_code}\n' https://clip.example.com/clip
   ```
   Ответ `401` без токена означает, что HTTPS-запрос дошёл до ретранслятора. Для привязки используются HTTPS-адрес без пути и значение `BUFFER_TOKEN` из `/etc/buffer-relay.env`.

## Обновление и смена пары

- **Обновление:** заменить бинарник командой `install` из первого шага и выполнить `sudo systemctl restart buffer-relay`. Файл `/etc/buffer-relay.env` следует сохранить. Клиенты v1.0.0 совместимы с ретранслятором v0.2.0. При обновлении с v0.1.0 прокси с фильтрацией маршрутов должен пропускать `POST /pull` вместе с `POST /clip` и WebSocket `GET /desktop`.
- **Смена пары или утечка QR:** завершить Windows-клиент, заменить `BUFFER_TOKEN` новым случайным значением, перезапустить службу и удалить `%APPDATA%\Buffer\pair.bin` на ПК. Запустить клиент и повторить привязку. Старый QR больше не пройдёт авторизацию.
- **Обновление APK с другой подписью:** если Android отклоняет обновление, удалить старую версию, открыть новый APK и повторить привязку через **Pair phone…**.
