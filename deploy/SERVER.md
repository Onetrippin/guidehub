# Запуск на сервере

Стек рассчитан на Linux с Docker Engine, плагином Docker Compose и OpenSSL для генерации паролей. Nginx принимает HTTPS на порту `443`. Go-сервисы, PostgreSQL, Redis и OpenRouteService доступны внутри Docker-сетей. У OpenRouteService используется профиль `wheelchair` и зафиксированный экстракт Екатеринбурга.

## Первый запуск

1. Направьте домен на сервер, откройте входящий TCP-порт `443` и подготовьте TLS-сертификат для этого домена. Поместите цепочку `fullchain.pem` и ключ `privkey.pem` в каталог на сервере, например `/etc/guidehub/tls`. Оба файла должны быть доступны внутри смонтированного каталога.
2. Из корня репозитория создайте `.env` с ограниченным доступом. Файл исключён из Git. Команды ниже сохраняют существующий `.env`, если он уже есть.

   ```sh
   if [ ! -e .env ]; then
     (
       set -e
       umask 077
       admin_password=$(openssl rand -hex 32)
       accounts_password=$(openssl rand -hex 32)
       catalog_password=$(openssl rand -hex 32)
       accessibility_password=$(openssl rand -hex 32)
       {
         printf 'GUIDEHUB_TLS_DIR=/etc/guidehub/tls\n'
         printf 'POSTGRES_ADMIN_PASSWORD=%s\n' "$admin_password"
         printf 'ACCOUNTS_DB_PASSWORD=%s\n' "$accounts_password"
         printf 'CATALOG_DB_PASSWORD=%s\n' "$catalog_password"
         printf 'ACCESSIBILITY_DB_PASSWORD=%s\n' "$accessibility_password"
       } > .env
     )
   fi
   ```

3. Проверьте конфигурацию и запустите стек. При первом запуске PostgreSQL применит миграции учётных записей и сессий, а OpenRouteService построит граф. Граф и данные хранятся в именованных томах.

   ```sh
   docker compose --env-file .env -f deploy/compose.server.yaml config --quiet
   docker compose --env-file .env -f deploy/compose.server.yaml up -d --build --wait --wait-timeout 900
   docker compose --env-file .env -f deploy/compose.server.yaml ps
   curl --fail https://guide.example.org/healthz
   ```

   В последней команде подставьте свой домен. При конфликте порта можно задать `GUIDEHUB_HTTPS_PORT`, а для привязки к конкретному адресу — `GUIDEHUB_BIND_IP`. При конфликте Docker-подсетей задайте вместе `EDGE_SUBNET` и входящий в неё `INGRESS_IP`.

При обновлении TLS-файлов проверьте конфигурацию и перечитайте её в Nginx.

```sh
docker compose --env-file .env -f deploy/compose.server.yaml exec -T ingress nginx -t
docker compose --env-file .env -f deploy/compose.server.yaml exec -T ingress nginx -s reload
```

Источники геоданных и контрольные суммы указаны в [описании экстракта](geo/README.md).
