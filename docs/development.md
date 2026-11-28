# Разработка «Буфера»

## Исходники и сборка

- [`cmd/relay`](../cmd/relay) — ретранслятор и интеграционные тесты.
- [`cmd/desktop`](../cmd/desktop) — Windows-клиент: трей, QR и Win32 Clipboard API.
- [`internal/delivery`](../internal/delivery) — обработка и подтверждение запросов на ПК.
- [`android`](../android) — нативный Java-клиент с QR-сканером ZXing, без фоновой службы.

На Linux или WSL с Go 1.24.5+:

```bash
go test -race ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags=-H=windowsgui -o dist/buffer.exe ./cmd/desktop
CGO_ENABLED=0 go build -o dist/buffer-relay ./cmd/relay
```

На Windows: `go test ./cmd/desktop`. Для Android открой `android` в Android Studio или используй Gradle 8.9, JDK 17 и Android SDK 35:

```bash
cd android
gradle :app:assembleDebug :app:lintRelease
```

Отладочный APK подписан другим ключом: для перехода с релизного APK на debug-сборку потребуется переустановка и повторная привязка.

## Протокол

Ретранслятор авторизует запросы отдельным bearer-токеном. `GET /desktop` держит исходящее WebSocket-соединение ПК. `POST /clip` пересылает зашифрованный текст и возвращает `204` после подтверждения записи в системный буфер. `POST /pull` передаёт аутентифицированный запрос: ПК читает текущий `CF_UNICODETEXT` и возвращает зашифрованный ответ, привязанный к запросу.

Ключ AES-256-GCM передаётся в QR и не известен ретранслятору. Пара хранится под DPAPI на Windows и Android Keystore на телефоне. Имя телефона и подтверждение сканирования передаются отдельно от текста по тому же каналу; имя хранится только на ПК, под DPAPI в `phone.bin` для текущей пары. Статус **Relay: Connected** относится только к соединению ПК с сервером.

Один экземпляр обслуживает одну пару. Новый Windows-клиент с тем же токеном на другом компьютере вытеснит текущий. Офлайн-запросы не сохраняются, содержимое буфера не логируется. Если подтверждение записи потерялось, проверь буфер перед повторной отправкой.

## CI и релизы

[CI](../.github/workflows/ci.yml) запускается на pull request и при пуше в `main`: тесты обмена с `-race`, тесты Windows, сборка EXE и relay для обеих архитектур, сборка APK и Android lint. Секреты не нужны.

[Release](../.github/workflows/release.yml) запускается по тегу `vX.Y.Z`, проверяет его версию и принадлежность коммита истории `main`, повторяет CI, подписывает APK и публикует APK, EXE и архив. VPS автоматически не обновляется.

### Подпись APK

Используй постоянный keystore, чтобы обновления ставились поверх предыдущей версии. Если прежний ключ недоступен, создай новый и сохрани защищённую резервную копию:

```bash
keytool -genkeypair -keystore buffer-release.p12 -storetype PKCS12 -alias buffer -keyalg RSA -keysize 3072 -validity 10000
```

В GitHub **Settings → Environments** настрой окружение `release` и ограничь его релизными тегами. Добавь секреты окружения: `ANDROID_KEYSTORE_BASE64` (keystore в Base64), `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` и, если отличается, `ANDROID_KEY_PASSWORD`. Base64 можно передать напрямую через CLI без вывода в терминал:

```bash
base64 -w0 buffer-release.p12 | gh secret set ANDROID_KEYSTORE_BASE64 --env release
```

Не добавляй ключ или его Base64 в репозиторий. `BUFFER_TOKEN` для сборки не нужен.

### Выпуск

1. Увеличь `versionCode` и обнови `versionName` в [`android/app/build.gradle`](../android/app/build.gradle). Отправь изменения в `main`.
2. Дождись зелёного CI. Поставь тег `vX.Y.Z`, совпадающий с `versionName`, на проверенный коммит и отправь тег.
3. Проверь запуск **Release** и наличие файлов в **Releases → Assets**. На реальных устройствах проверь QR, оба направления через мобильную сеть и обновление без новой привязки.
