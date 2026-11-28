# BionicPRO — проектная работа спринта 9

Региональный SSO с Keycloak и PKCE S256, ежедневная подготовка отчётов из CRM и телеметрии через Airflow, витрина ClickHouse и доступ к собственному отчёту через Go API и React UI.

## Запуск

Нужны Docker с Compose v2, Python 3.9+, свободные порты 3000, 8080, 8081 и около 6–8 GB RAM для Docker.

```bash
python3 scripts/setup_dev.py
docker compose config --quiet
docker compose up -d --build --wait --wait-timeout 300
docker compose ps
```

`setup_dev.py` создаёт случайные пароли в `.env` и realm с тестовыми пользователями в `.runtime/realm-export.json`. Оба пути исключены из Git. Существующий `.env` сохраняется; значения `GENERATE_ME` из `.env.example` не являются рабочими паролями. Keycloak импортирует realm при первом запуске; существующий realm изменяется через Admin Console или Admin API.

| Адрес | Назначение | Вход |
|---|---|---|
| http://localhost:3000 | Отчёты | `prothetic1`, пароль `DEMO_USER_PASSWORD` из `.env` |
| http://localhost:8080/admin | Keycloak | `admin`, `KEYCLOAK_ADMIN_PASSWORD` |
| http://localhost:8081 | Airflow | `admin`, `AIRFLOW_ADMIN_PASSWORD` |
| http://localhost:3000/api/ready | Готовность API и витрины | без авторизации, только состояние |

Используйте `localhost`: адреса redirect URI и issuer должны совпадать с конфигурацией. Порты опубликованы только на loopback; API и БД доступны внутри Docker. Остановка с сохранением данных: `docker compose down`.

### Конфигурация

Переменные `.env.example` задают имя Compose-проекта, отдельные пароли администраторов и БД, пароль тестовых пользователей, ключ Fernet и секрет веб-сервера Airflow. Compose передаёт их нужным сервисам; API получает только пароль чтения ClickHouse.

| Переменные сервиса | Назначение / значение по умолчанию |
|---|---|
| `JWT_ISSUER`, `JWT_JWKS_URL` | Доверенный локальный realm и адрес его ключей; заданы в Compose |
| `CLICKHOUSE_HOST`, `CLICKHOUSE_PORT`, `CLICKHOUSE_SECURE` | `clickhouse`, `8123`, `false`; используются API и ETL |
| `CLICKHOUSE_API_PASSWORD`, `CLICKHOUSE_ETL_PASSWORD` | Раздельные учётные записи чтения отчётов и публикации витрины |
| `SOURCE_HOST`, `SOURCE_SSLMODE`, `SOURCE_READER_PASSWORD` | PostgreSQL источников: `sources`, `prefer`, пароль роли чтения |
| `REACT_APP_API_URL`, `REACT_APP_KEYCLOAK_*` | Адрес API и клиент Keycloak; пример в `frontend/.env.example`, значения Docker-сборки — в `frontend/Dockerfile` |

## Первый отчёт

DAG первоначально приостановлен. Включите расписание и запустите обработку тестового дня:

```bash
docker compose exec airflow-scheduler airflow dags unpause user_reports_daily
docker compose exec airflow-scheduler airflow dags trigger user_reports_daily --conf '{"period":"2025-01-15"}'
docker compose exec airflow-scheduler airflow dags list-runs -d user_reports_daily
```

После `success` войдите в UI, выберите `2025-01-15`, нажмите **Получить отчёт**, затем **Скачать JSON**. API читает готовую витрину; запрос пользователя не запускает ETL.

У всех тестовых пользователей пароль `DEMO_USER_PASSWORD` из `.env`:

| Пользователь | Роль / результат за 2025-01-15 |
|---|---|
| `prothetic1` | `prothetic_user`: arm-001 и arm-002, 3 записи, 2 движения, среднее время отклика 80 мс, минимальный заряд 70% |
| `prothetic2` | `prothetic_user`: arm-003, 1 запись, 1 движение, 40 мс, 95% |
| `prothetic3` | `prothetic_user`, собственных данных нет: `no_data` |
| `user1`, `user2` | `user`, отчёты недоступны: 403 |
| `admin1` | `administrator`, отчёты недоступны: 403 |

CRM связывает устройства со стабильным локальным `sub` Keycloak: для `prothetic1` это `00000000-0000-4000-8000-000000000004`, для `prothetic2` — UUID с окончанием `005`. Обработка `2025-01-16` создаёт пустой завершённый период; запрос `2099-01-01` возвращает `pending`.

## SSO и региональная архитектура

Для каждой страны предусмотрены отдельные Keycloak, issuer, IAM PostgreSQL, CRM, медицинская БД, Airflow, ClickHouse и резервные копии. Регион выбирается до входа по адресу приложения. Сервисы региона используют клиентов одного realm и общую SSO-сессию. Трансграничной репликации персональных и медицинских данных нет. Compose разворачивает один регион; второй регион показан на [SSO-диаграмме](docs/architecture/task1-sso.drawio).

SPA использует Authorization Code Flow with PKCE `S256` через `keycloak-js`: адаптер создаёт verifier, challenge, state и nonce, проверяет callback и обменивает code с verifier. Клиент public, Implicit и Password Grant отключены, client secret отсутствует. Redirect URI — `http://localhost:3000/`, origin — `http://localhost:3000`. Access/refresh tokens локального realm хранятся в памяти адаптера. Access действует 180 секунд; refresh rotation включена, idle сессии — 30 минут, максимум — 8 часов. Перед запросом UI обновляет access token.

API проверяет RS256, фиксированный `iss`, `aud=reports-api`, `exp`, `iat`, непустой `sub`, `azp=reports-frontend`, `typ=Bearer` и роль `prothetic_user`. JWKS берётся только с настроенного адреса, кэшируется на 5 минут и обновляется при неизвестном `kid`. `user_id` из запроса запрещён; роль администратора не открывает чужие отчёты.

### Внешние IdP

Keycloak выступает локальным брокером идентификации. В стенде внешние IdP не подключены: нужны адреса и учётные данные реального провайдера. Для OIDC IdP соответствующей страны:

1. Зарегистрируйте серверный клиент брокера с callback вида `https://iam.ru.example/realms/reports-realm/broker/ru-oidc/endpoint`. Секрет хранится только на сервере в региональном хранилище секретов.
2. В Keycloak → Identity providers → OpenID Connect v1.0 задайте alias `ru-oidc`, доверенные issuer, authorization/token/JWKS endpoints и аутентификацию клиента. Используйте HTTPS с проверкой сертификатов и подписи токенов; broker PKCE S256 включите при поддержке провайдера.
3. Отключите `Store tokens`, `Stored tokens readable`, `Trust Email`; установите `Sync mode = IMPORT`. Не назначайте `broker.read-token` и не добавляйте внешние токены в protocol mappers. Внешние access/refresh tokens используются только при серверном обмене и не сохраняются; браузер получает токены локального realm. Локальные IAM-сессии хранятся в PostgreSQL.
4. Связывайте `(provider alias, external sub)` с локальной учётной записью после подтверждения её владельца. В First broker login сохраняйте повторную аутентификацию при привязке; автоматическое объединение только по email недопустимо. Так сохраняется `sub`, используемый CRM. Роль `prothetic_user` назначается локально после проверки владения протезом.
5. Дополнительные IdP страны подключаются с другими alias. Для другой страны используются собственные Keycloak, issuer, клиент и хранилища. Для SAML-провайдеров используется SAML broker с проверкой подписей и metadata.

После подключения провайдера проверьте: браузер получает локальный `iss` и `sub`, внешние токены ему не передаются; endpoint `/realms/reports-realm/broker/ru-oidc/token` не выдаёт токены пользователю; совпадение email не приводит к автоматической привязке; внешний JWT и токен другого региона отклоняются API.

## ETL и ClickHouse

В исходном проекте нет CRM API и схемы телеметрии. Для стенда созданы синтетические источники на отдельном PostgreSQL: `crm.device_ownership` и `telemetry.events`. Владение устройством задано интервалом `[valid_from, valid_to)`; пересечения запрещены ограничением БД. Событие относится к владельцу на момент его возникновения. Несвязанные события пропускаются, неоднозначная привязка прерывает публикацию.

DAG `user_reports_daily` запускается ежедневно в 00:00 UTC за предыдущие завершённые сутки. `catchup=False`, `max_active_runs=1`, три повтора с экспоненциальной задержкой. Параметр `conf.period` задаёт день для ручной повторной обработки; незавершённые сутки отклоняются.

Из PostgreSQL извлекаются владения и события только нужного периода, события читаются серверным курсором. JOIN и агрегация выполняются в Airflow; данные не передаются через XCom. Сетевой сбой прерывает задачу, а не превращает источник в пустой. В логи записываются период и счётчики.

Витрина определена в `clickhouse/001-reports.sql`:

```sql
reports.user_reports (
  period Date, user_id String, payload String,
  generated_at DateTime64(3, 'UTC')
) ENGINE = MergeTree
PARTITION BY toYYYYMMDD(period)
ORDER BY (user_id, period);
```

`MergeTree` хранит готовые отчёты; ключ `(user_id, period)` ускоряет выборку собственного отчёта. Суточная партиция позволяет атомарно заменить один период. `payload` содержит готовый JSON. Служебная строка с `user_id=''` отмечает завершённый период, включая пустой.

ETL очищает `user_reports_stage`, записывает все отчёты суток и отметку завершения, затем выполняет `REPLACE PARTITION ... FROM ...`. Повторный запуск заменяет партицию целиком без дубликатов. Ошибка до замены сохраняет предыдущую витрину. API одним параметризованным SELECT читает отметку и строку проверенного `sub`, максимум две строки, без JOIN, GROUP BY и FINAL. Его учётная запись имеет только SELECT на витрину.

## API `/reports`

Публичный адрес — `/api/reports` через nginx, маршрут Go-сервиса — `/reports`. Обязателен ровно один параметр `period=YYYY-MM-DD`, сутки UTC. Все ответы имеют `Cache-Control: no-store`.

```http
GET /api/reports?period=2025-01-15
Authorization: Bearer <local access token>
```

```json
{
  "status": "ready",
  "period": "2025-01-15",
  "generated_at": "2026-09-06T00:00:00Z",
  "report": {
    "device_ids": ["arm-001", "arm-002"],
    "samples": 3,
    "movements": 2,
    "average_latency_ms": 80,
    "min_battery_percent": 70
  }
}
```

`generated_at` — фактическое время публикации. Ошибки имеют вид `{"detail":{"code":"invalid_token"}}`.

| HTTP | Ответ / `detail.code` | Значение |
|---|---|---|
| 200 | `ready` | собственный готовый отчёт |
| 200 | `no_data`, `report=null`, `generated_at` | период обработан, собственных событий нет |
| 409 | `pending`, `period`, `report=null` | период ещё не обработан |
| 401 | `authentication_required` / `invalid_token` | нет Bearer-токена / токен не прошёл проверку |
| 403 | `report_access_denied` | нет роли `prothetic_user` |
| 403 | `user_override_forbidden` | передан `user_id`, в том числе собственный |
| 400 | `invalid_period` | отсутствующая/неверная дата, повторный period или лишние параметры |
| 503 | `reports_unavailable` | ClickHouse недоступен; `Retry-After: 30` |
| 503 | `identity_service_unavailable` | невозможно получить ключи Keycloak |

Порядок проверок: аутентификация, роль, параметры, витрина. Внутренние исключения, SQL и секреты не возвращаются. `/health` проверяет процесс, `/ready` — доступ к витрине.

## Проверки

Для локальных тестов нужны Go 1.26, Python 3.11 и Node 22.15.0 / npm.

```bash
python3.11 -m venv .venv
.venv/bin/pip install -r scripts/requirements-dev.txt -r airflow/requirements.txt
go -C backend test -race ./...
go -C backend vet ./...
.venv/bin/pytest -q
.venv/bin/ruff check airflow scripts
npm --prefix frontend ci
npm --prefix frontend run lint
CI=true npm --prefix frontend run build
.venv/bin/python scripts/validate_artifacts.py
.venv/bin/python scripts/integration_check.py
docker compose exec airflow-scheduler airflow dags unpause user_reports_daily
```

Интеграционный тест работает с запущенным учебным стендом: проверяет настоящий Code + PKCE, неверный verifier и повтор code, выполнение DAG планировщиком, метрики, повторную публикацию, роли, запрет подмены пользователя, пустые и необработанные периоды. На время проверки DAG приостанавливается; последняя команда возвращает расписание.

В браузере проверьте вход, отчёт за `2025-01-15`, состояния пустого/необработанного периода, скачивание JSON и выход. В DevTools → Network запрос авторизации должен содержать `response_type=code`, state и `code_challenge_method=S256`, обмен code — `code_verifier` без client secret. Для проверки отказа ClickHouse: `docker compose stop clickhouse`, запрос отчёта должен вернуть 503; после `docker compose start clickhouse` — снова 200.

## Структура проекта

- `frontend/` — React UI, PKCE и nginx.
- `backend/` — Go API, JWT/JWKS, чтение ClickHouse и тесты доступа.
- `keycloak/realm-export.json` — шаблон realm без паролей.
- `airflow/` — Dockerfile, зависимости, DAG, ETL и тесты.
- `sources/`, `clickhouse/` — схемы, роли БД и синтетические данные.
- `scripts/` — подготовка конфигурации и проверки; `pyproject.toml` — настройки Python-тестов и линтера.
- `docker-compose.yaml`, `.env.example`, `.gitignore` — запуск и локальная конфигурация.
- [task1-sso.drawio](docs/architecture/task1-sso.drawio), [task2-reports.drawio](docs/architecture/task2-reports.drawio) — итоговые диаграммы SSO и отчётов, по одной вкладке.

## Ограничения стенда

Compose использует HTTP и Keycloak `start-dev`. Для реального развёртывания нужны региональные HTTPS-адреса, production Keycloak, доверенные CA, TLS к БД, шифрование дисков/резервных копий и региональное хранение секретов. Соответствие требованиям страны проверяется в целевой инфраструктуре.

Реальные CRM и внешние IdP не подключены, Android-код отсутствует; сценарий проверяется в существующем React UI. Проверка внешнего IdP выполняется после его настройки по разделу выше.

Общая staging-таблица предполагает одного writer: не запускайте отдельный ETL одновременно с DAG. Поздние события и исправления владельцев учитываются повторной обработкой суток. Суточное партиционирование при многолетнем хранении требует политики retention. Logout не отзывает уже выданный access token до истечения его 180 секунд.

CRA/react-keycloak при сборке могут предупреждать о source maps, Browserslist и Babel. `keycloak-compat.d.ts` обеспечивает совместимость типов адаптера с TypeScript 4.9.
