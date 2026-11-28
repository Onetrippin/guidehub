# Екатеринбург: геоданные задачи 1.4

Эти файлы являются фиксированным снимком для локального ORS, не ежедневной загрузкой. Граница — GeoJSON Feature в WGS84 (EPSG:4326), координаты в порядке `[longitude, latitude]`. Геометрия извлечена из того же зафиксированного областного PBF, что и городской экстракт, из OSM relation [6564910](https://www.openstreetmap.org/relation/6564910), версия 52, обновление `2026-11-18T21:26:53Z`, теги `name=Екатеринбург`, `place=city`, тип `multipolygon`. Primary OSM API использовался для независимой сверки relation и версии, не как источник GeoJSON-геометрии. Это граница населённого пункта; OSM relation [1104258](https://www.openstreetmap.org/relation/1104258) с `admin_level=6` — городской округ/муниципалитет и для этой цели не используется.

PBF был вырезан osmium-tool `1.15.0-1` (Debian bookworm) из областного снимка OSM France `sverdlovsk_oblast-latest.osm.pbf`, загруженного 2026-11-27. `latest` — изменяемый URL; использованный исходный файл имел SHA-256 `f5f61773f01b39eac5530bc6f6cfafc74f133ef19c6d6456f22f3c800ef1e74f` и replication header timestamp `2026-11-27T00:05:01Z`, sequence `7390007`. Зафиксированный файл города ниже самодостаточен и не зависит от дальнейшего изменения исходного URL. Экстракт сделан по bbox с запасом `[59.95,56.54,61.0,57.04]` и `complete_ways`; граница населённого пункта проверяется отдельно по GeoJSON, а не по bbox PBF.

## Зафиксированные артефакты

| Файл | Размер | SHA-256 | Источник и версия |
| --- | ---: | --- | --- |
| `yekaterinburg-boundary.geojson` | 163002 bytes | `11ea48933464e8c0baa1229c627a61e87b325dfa9ef45477095447be9aad9ef1` | OSM relation 6564910 v52, 2026-11-18T21:26:53Z |
| `yekaterinburg.osm.pbf` | 23041824 bytes | `65e17686cd3b017c0c6cebcd1a2ca1d298eced0646ba2e70e412caa1798d33e8` | OSM France Sverdlovsk snapshot, replication 2026-11-27T00:05:01Z, seq 7390007; clipped city extract |

Все данные OpenStreetMap доступны по лицензии Open Database License (ODbL). Атрибуция: © OpenStreetMap contributors; данные лицензированы [ODbL](https://www.openstreetmap.org/copyright). Редактируемые исходные данные и история relation доступны по ссылкам выше.

## Повторное получение и проверка

В PowerShell из корня репозитория сверить сохранённые артефакты:

```powershell
Get-FileHash deploy/geo/yekaterinburg-boundary.geojson -Algorithm SHA256
Get-FileHash deploy/geo/yekaterinburg.osm.pbf -Algorithm SHA256
```

Команды ниже пишут только во временную папку и сверяют исходный файл с использованным снимком. URL `latest` изменяемый: если SHA или replication timestamp отличаются, остановитесь — это другой набор входных данных. Установите osmium-tool версии `1.15.0-1` и выполните в PowerShell из корня репозитория:

```powershell
$stage = Join-Path $env:TEMP 'guidehub-task14-rebuild'
New-Item -ItemType Directory -Path $stage -Force | Out-Null
$source = Join-Path $stage 'sverdlovsk_oblast.osm.pbf'
curl.exe -L https://download.openstreetmap.fr/extracts/russia/ural_federal_district/sverdlovsk_oblast-latest.osm.pbf -o $source
if ((Get-FileHash $source -Algorithm SHA256).Hash.ToLower() -ne 'f5f61773f01b39eac5530bc6f6cfafc74f133ef19c6d6456f22f3c800ef1e74f') { throw 'PBF source hash differs from the recorded snapshot' }
osmium fileinfo --extended $source
osmium extract -s complete_ways -b 59.95,56.54,61.0,57.04 --output-header=osmosis_replication_timestamp=2026-11-27T00:05:01Z --output-header=osmosis_replication_sequence_number=7390007 $source -o (Join-Path $stage 'yekaterinburg.osm.pbf')
Get-FileHash (Join-Path $stage 'yekaterinburg.osm.pbf') -Algorithm SHA256
```

Boundary GeoJSON извлечён из того же областного PBF с указанным выше SHA-256. В PowerShell используйте эту последовательность; результаты остаются во временной папке:

```powershell
$relation = Join-Path $stage 'relation-6564910.osm'
$raw = Join-Path $stage 'boundary-all-features.geojson'
osmium getid -r $source r6564910 -o $relation
osmium export -f geojson -a type,id,version,timestamp --geometry-types=polygon $relation -o $raw
```

Из `boundary-all-features.geojson` выбирается только Feature с `@type=relation` и `@id=6564910`; его геометрия MultiPolygon становится геометрией итогового Feature. Свойства нормализуются в `name`, `source`, `osm_relation_id`, `osm_version`, `osm_timestamp` и `license`. Финальный рабочий файл не перезаписывайте при повторении команд; сверяйте полученную геометрию и её версию, а SHA артефакта — командой выше. Версию и timestamp relation в выгрузке дополнительно сверили через [primary OSM API](https://api.openstreetmap.org/api/0.6/relation/6564910/full); этот API-ответ не был входом экспорта.
Чтобы получить обновлённую границу, заново извлеките relation из выбранного PBF, проверьте его теги и версию, затем обновите attribution/provenance и контрольную сумму. Не заменяйте её relation муниципалитета `1104258`.

## Проверки границы и ORS

Серверный Compose использует оба географических файла. Подготовку `.env` и сертификата см. в [инструкции запуска](../SERVER.md).

```sh
docker compose --env-file .env -f deploy/compose.server.yaml config --quiet
docker compose --env-file .env -f deploy/compose.server.yaml up -d --build --wait --wait-timeout 900
```

Граница монтируется только для чтения по одному пути `/run/guidehub/yekaterinburg-boundary.geojson` в `catalog`, `routing` и `accessibility`. Граф ORS хранится в томе `ors-yekaterinburg-data`. ORS получает дороги Екатеринбурга и окрестностей из зафиксированного PBF. Контрольный запрос Directions соединяет две точки в центре города:

```sh
docker compose --env-file .env -f deploy/compose.server.yaml exec -T ors wget -qO- \
  --header="Content-Type: application/json" \
  --post-data='{"coordinates":[[60.59883,56.84035],[60.60624,56.83843]]}' \
  http://127.0.0.1:8082/ors/v2/directions/wheelchair/json
```

Внешний порт ORS намеренно не публикуется. Проверка Compose `config --quiet` не запускает контейнеры и не собирает граф.
