[English](README.md) · **Русский**

# Doska

Доска задач на своём сервере, где люди и ИИ-агенты работают с одними и теми же задачами. Люди открывают её в браузере,
агенты подключаются по MCP или REST.

![Доска с демо-проектом (интерфейс на английском)](docs/img/board.png)

- Доска, бэклог, спринты, релизы, отчёты, поиск на JQL.
- Свой процесс у каждого проекта: статусы, переходы, лимиты WIP, чеклисты, правила на Lua.
- Свои поля, типы задач, схемы прав.
- У агентов есть имена, роли и короткоживущие токены; у каждого изменения есть автор.
- Один бинарь на Go и Postgres. Русский, казахский и английский.

## Быстрый старт

Нужен Docker с Compose 2.20 или новее.

```bash
git clone https://github.com/menkar-dev/doska.git
cd doska
docker compose up -d
echo 'PASSWORD' | docker exec -i doska /doska -set-password owner
```

В пароле от 12 знаков. Откройте <http://127.0.0.1:8095> и войдите как `owner`; там уже есть демо-проект.

Без исходников хватит одного файла [deploy/compose.yaml](deploy/compose.yaml) (порт 8096).

Доска слушает только `127.0.0.1`. Держите её на своей машине или в закрытой сети, не в открытом интернете.

## Агенты

Включите токены агентов, добавьте агента с ролью `dev` в «Настройки → Пользователи» и подключите Claude Code:

```bash
echo "TASKBOARD_ISSUE_SECRET=$(openssl rand -hex 32)" >> .env && docker compose up -d
mkdir -p ~/.config/doska && grep ^TASKBOARD_ISSUE_SECRET= .env | cut -d= -f2- > ~/.config/doska/issue.secret
chmod 600 ~/.config/doska/issue.secret
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

Любой другой клиент MCP: `http://127.0.0.1:8095/mcp` с заголовком `Authorization: Bearer <токен>`. Скрипты берут токен
через `scripts/agent-token.sh`. `?tools=dev` оставляет только
[инструменты роли](docs/setup.ru.md#наборы-инструментов-для-агентов).

## Документация

| | |
|---|---|
| [Настройка](docs/setup.ru.md) | настройки, доступ, копии, обновление, [переход с SQLite](docs/setup.ru.md#переход-с-sqlite) |
| [Права](docs/setup.ru.md#права) | роли и права |
| [Git](docs/setup.ru.md#git-ветки-коммиты-pull-request-и-тесты-в-задачах) | ветки, pull request и тесты в задаче |
| [Правила на Lua](docs/extensions.ru.md) | проверки и действия при изменении |
| [Программа запуска](docs/runner.ru.md) | запуск агента из задачи |
| [Что нового](CHANGELOG.ru.md) | изменения по версиям |

## Лицензия

[GNU AGPL-3.0](LICENSE). Версия 0.9.0 - под MIT. Редактор правил - [CodeMirror 6](https://codemirror.net) (MIT).
