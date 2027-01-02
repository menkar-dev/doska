[English](extensions.md) · **Русский**

# Расширения

Расширение — пакет на Lua с правилами для изменений задачи. Правило пропускает изменение, предупреждает или запрещает его
одинаково в браузере, REST, MCP, командах и массовой правке. Оно видит задачу, изменение и настройки проекта и может читать
другие задачи того же проекта. Писать, открывать файлы и ходить в сеть оно не может.

Это версия 1 API, до Doska 1.0 она пробная.

## Создать и установить

В браузере: Настройки → Рабочее пространство → Расширения → **Новое правило**. На своём компьютере, с Go 1.25 или новее, из
копии репозитория:

```bash
go build ./cmd/doska            # doska, в Windows doska.exe
./doska ext new my-rule         # папка с рабочим правилом и тестами к нему
./doska ext test my-rule        # код выхода 0, когда все случаи прошли
./doska ext pack my-rule        # запишет my-rule-0.1.0.zip; другое имя: -o FILE.zip
```

Администратор доски ставит пакет в Настройки → Рабочее пространство → Расширения → **Установить из файла**. Затем администратор
проекта включает его в настройках проекта, раздел «Расширения». Для новой версии поменяйте `version` и загрузите снова; доска
может вернуться к прежней. Примеры с тестами: [examples/extensions](../examples/extensions).

## Пакет

| Файл | В пакете | Что это |
|---|---|---|
| `manifest.json` | да | Описание расширения |
| `main.lua` | да | Регистрирует правило |
| другие `.lua`, можно в одной подпапке | да | Выполняются до `main.lua` в порядке имён |
| `README.md`, `LICENSE` | да | Для людей |
| `tests/` | нет | Случаи для `doska ext test` |
| `types/`, скрытые файлы, `.zip` в корне | нет | Для редактора и для себя |

Другие файлы, ссылки и имена, отличающиеся только регистром букв, отклоняются.

### manifest.json

```json
{
  "id": "my-rule",
  "name": "My rule",
  "version": "0.1.0",
  "api": 1,
  "points": ["validate"],
  "settings": [
    { "key": "max_points", "title": { "en": "Largest estimate", "ru": "Наибольшая оценка" },
      "type": "number", "default": 8, "required": true },
    { "key": "mode", "title": "Over the limit", "type": "choice", "options": ["warn", "refuse"], "default": "warn" }
  ]
}
```

| Ключ | Обязателен | Значение |
|---|---|---|
| `id` | да | От 2 до 40 знаков: строчные латинские буквы, цифры, `-`; не начинается с `-` |
| `name` | да | Название для людей, до 80 знаков |
| `version` | да | Ваша версия, до 30 знаков |
| `api` | да | `1` |
| `points` | нет | Где доска спрашивает расширение: `validate`, `rule.status` или обе. Без этого ключа — `rule.status` |
| `author` | нет | До 80 знаков |
| `description` | нет | До 300 знаков |

### Настройки

Настройка — значение, которое в разных проектах своё; в манифесте их до 16. Не храните там секреты: значения видны на странице
и пишутся в журнал проекта.

| Ключ | Обязателен | Значение |
|---|---|---|
| `key` | да | От 1 до 40 знаков: строчные латинские буквы, цифры, `_`; начинается с буквы |
| `title` | да | Текст или тексты по языкам (`en`, `ru`), среди них `en`; до 80 знаков |
| `type` | да | `text` (текст), `number` (число), `boolean` (да или нет) или `choice` (выбор) |
| `options` | только для `choice` | От 1 до 32 разных текстов, показываются как написаны |
| `default` | нет | Значение того же типа. У `boolean` без него — `false` |
| `required` | нет | Пока у настройки нет значения, расширение нельзя включить в проекте |

Заполняет их администратор проекта там же, где включают расширение, или через `PUT /api/v1/projects/{key}/extensions/{id}`:
`settings`, `on`, `strict`; меняется только присланное, `null` или `""` возвращает значение по умолчанию. Функция читает
`doska.settings.max_points` (без значения `nil`), таблица пишет `"@settings.max_points"` в `from`, `to`, `type`, `priority`, `label`,
`assignee` и `answer`. Не пишите `to = doska.settings.status`: таблица читается один раз, со значением по умолчанию. Пока
обязательная настройка пуста, правило считается [сломанным](#ошибки).

## Правило

У проверки есть имя, условие, требование и текст. Доска отвечает по таблице без запуска скрипта:

```lua
doska.validate "tests_failed" {
  event = "status",
  to = "qa",
  type = { "task", "bug" },
  need = { pull_request = true, tests = { "passed", "running" } },
  answer = "refuse",
  say = "{issue} needs a pull request without failed tests ({pull})",
}
```

Имя до 40 знаков: строчные латинские буквы, цифры, `-`, `_`. В ответах проверка называется `расширение/проверка`, в `rules` (REST) и
`structuredContent.rules` (MCP).

Когда слов не хватает, вместо `need` отвечает `run`. Её вызывают, только когда подошло условие:

```lua
doska.validate "work_limit" {
  event = "status",
  to = "in_progress",
  run = function(e)
    local who = e.issue.assignee
    if who == "" then return end
    local busy = doska.search("status = ? AND assignee = ?", e.to.key, who)
    if busy.total >= 3 then
      return doska.refuse(who .. ": в работе уже " .. busy.total)
    end
  end,
}
```

#### `doska.Validate`

| Слово | Тип | Смысл |
|---|---|---|
| `event` | `string\|string[]` | `create`, `status`, `sprint.enter`, `sprint.leave` |
| `from?` | `string\|doska.StatusIs\|(string\|doska.StatusIs)[]` | Статус до изменения: ключ или `{ category = "done" }` |
| `to?` | `string\|doska.StatusIs\|(string\|doska.StatusIs)[]` | Статус после |
| `why?` | `string\|string[]` | Почему уходит из спринта: `removed` (убрали), `moved` (в другой), `postponed` (в следующий) |
| `type?` | `string\|string[]` | Тип задачи |
| `priority?` | `string\|string[]` | От `P0` до `P3` |
| `label?` | `string\|string[]` | У задачи есть метка |
| `assignee?` | `string\|string[]` | Имя исполнителя; `"@who"` — тот, кто делает изменение |
| `settings?` | `table<string, string\|number\|boolean>` | Какие значения у настроек проекта |
| `need?` | `doska.Need` | Что должно быть, всё сразу |
| `stop?` | `boolean` | `true`: ответ даётся всегда |
| `run?` | `fun(e: doska.Event): doska.Answer?` | Функция вместо `need` |
| `answer?` | `string` | `refuse` (если не написано), `warn` или настройка-выбор с вариантами `refuse`, `warn`, `pass` |
| `say?` | `string` | Текст ответа; обязателен с `need` и `stop` |

Пишется ровно одно из `need`, `stop` и `run`. Список значит «любое из»; подойти должны все написанные слова.

В `say` можно назвать `{issue}`, `{title}`, `{from}`, `{to}`, `{who}`, `{assignee}`, `{sprint}`, `{items}` (неотмеченные пункты
списка), `{pull}` (запросы на слияние с неподходящими тестами), `{subtasks}` (сколько открыто) и `{settings.ключ}`.

#### `doska.StatusIs`

| Слово | Тип | Смысл |
|---|---|---|
| `category` | `string\|string[]` | `backlog`, `active`, `waiting`, `done`, `cancelled` |

#### `doska.Need`

| Слово | Тип | Смысл |
|---|---|---|
| `estimate?` | `boolean\|string\|string[]` | `points` (баллы), `hours` (часы); `true` — любая |
| `assignee?` | `boolean\|string\|string[]` | `true` — кто угодно; имя или `"@who"` |
| `label?` | `string\|string[]` | Одна из меток |
| `checklist?` | `string\|string[]` | `dor` или `dod`: отмечены обязательные пункты |
| `pull_request?` | `boolean\|string\|string[]` | Есть запрос на слияние: `open`, `merged` или `closed`; `true` — любой |
| `tests?` | `string\|string[]` | У каждого открытого запроса один из этих результатов: `passed`, `running`, `failed`, `""` (нет) |
| `subtasks?` | `"closed"` | Все подзадачи закрыты |
| `comment?` | `boolean` | `true`: вместе с изменением пришёл комментарий |

### Когда спрашивают

| Событие | Когда |
|---|---|
| `create` | Задачу создают, или она приходит из другого проекта. `to` — статус, который для неё просят: созданная сразу в спринте может встать в статус очереди |
| `status` | Меняется статус. О новой задаче спрашивают, только если она создаётся не в бэклоге |
| `sprint.enter` | Её берут в спринт, в том числе при создании |
| `sprint.leave` | Она уходит из незаконченного спринта; `why` говорит, куда |

Одно изменение может быть несколькими событиями. Отказ важнее предупреждений, предупреждения складываются в один вопрос. Новая
задача и задача из другого проекта приходят из категории `backlog` с пустым ключом.

Ни расширения, ни DoR и DoD не спрашивают при импорте, смене процесса и режима проекта, завершении и удалении спринта, отмене
переноса. В проекте простого режима расширения не спрашивают совсем.

У правил самой доски тоже есть имена: `create.status.backlog`, `start.dor`, `close.dod`, `move.graph`, `sprint.enter.no_backlog`,
`sprint.leave.finished`, `sprint.leave.status`, `sprint.postpone.status`.

### Ответы

| Что вернуть | Что будет |
|---|---|
| ничего (`nil`) | Переход проходит |
| `doska.warn(text)` | Человек подтверждает переход; по REST ответ 409 `err.rules.warn`, и агент повторяет его с `ack_warnings` |
| `doska.refuse(text)` | Переход не выполняется; по REST ответ 400 `err.ext.refused` |

Точка `rule.status` — прежний вид, `doska.rule.status(function(e) … end)`: одна функция на каждую смену статуса. Она по-прежнему
работает.

## Что получает правило

`?` — поле может быть `nil`. Пустой текст — `""`.

#### `doska.Event`

| Поле | Тип | Смысл |
|---|---|---|
| `event` | `string` | `create`, `status`, `sprint.enter` или `sprint.leave` |
| `issue` | `doska.Issue` | Задача, какой она станет после изменения |
| `from` | `doska.Status` | Статус до изменения; у новой задачи `key` и `label` пустые |
| `to` | `doska.Status` | Статус после |
| `who` | `string` | Имя человека или агента, который меняет |
| `by` | `"person"\|"agent"\|"extension"` | Кто меняет, как это знает доска: общий токен считается агентом |
| `today` | `string` | Дата доски, `ГГГГ-ММ-ДД` |
| `comment` | `string` | Комментарий, который пришёл вместе с изменением |
| `sprint` | `string` | В какой спринт берут или из какого убирают; у других событий пусто |
| `why` | `string` | `removed`, `moved` или `postponed`; у других событий пусто |

#### `doska.Issue`

| Поле | Тип | Смысл |
|---|---|---|
| `key` | `string` | Вида `DEMO-12`; у новой задачи пусто |
| `type` | `string` | `task`, `bug`, `story`, `epic`, `subtask` |
| `title` | `string` | |
| `description` | `string` | |
| `project` | `string` | Ключ проекта |
| `priority` | `string` | От `P0` (высший) до `P3` |
| `assignee` | `string` | |
| `due` | `string` | `YYYY-MM-DD`, поэтому `e.issue.due < e.today` сравнивает даты |
| `start_date` | `string` | `YYYY-MM-DD` |
| `sprint` | `string` | Название спринта |
| `fix_version` | `string` | Название выпуска |
| `estimate?` | `integer` | Оценка в стори-поинтах |
| `estimate_hours?` | `number` | Оценка в часах |
| `value?` | `integer` | Ценность |
| `fields` | `table<string, any>` | Свои поля по ключам; число дробное, выбор — это `id` варианта |
| `checklists` | `doska.Checklists` | Definition of Ready and of Done |
| `labels` | `string[]` | По алфавиту, строчными буквами |
| `blockers_open` | `integer` | Сколько блокирующих задач не закрыто |
| `branches` | `string[]` | Ветки git, привязанные к задаче |
| `pulls` | `doska.Pull[]` | Запросы на слияние задачи, по репозиторию, внутри него сначала с большим номером |
| `status` | `doska.Status` | То же, что `e.to` |
| `closed` | `boolean` | Этот статус — `done` или `cancelled` |
| `parent` | `string` | Ключ родителя; пусто, если его нет или он в другом проекте |
| `subtasks_open` | `integer` | Сколько подзадач не закрыто, считая и в проектах, которых вы не видите |
| `url` | `string` | Адрес задачи; пусто, если доска запущена без `PUBLIC_URL` |

#### `doska.Status`

| Поле | Тип | Смысл |
|---|---|---|
| `key` | `string` | |
| `label` | `string` | Название, которое видят люди |
| `category` | `string` | `backlog`, `active`, `waiting`, `done` или `cancelled` |

Ключи у процессов разные (Настройки → Процессы, колонка «Ключ»); правило для любого проекта смотрит на `category`.

#### `doska.Checklists`

| Поле | Тип | Смысл |
|---|---|---|
| `dor` | `doska.Check[]` | Definition of Ready |
| `dod` | `doska.Check[]` | Definition of Done |

#### `doska.Check`

| Поле | Тип | Смысл |
|---|---|---|
| `text` | `string` | |
| `required` | `boolean` | |
| `done` | `boolean` | |

#### `doska.Pull`

| Поле | Тип | Смысл |
|---|---|---|
| `number` | `integer` | |
| `title` | `string` | |
| `state` | `"open"\|"merged"\|"closed"` | |
| `tests` | `""\|"running"\|"passed"\|"failed"` | Итог проверок; пусто, если их нет |
| `branch` | `string` | У ветки из форка пусто |

## Функции

| Функция | Возвращает | Что делает |
|---|---|---|
| `doska.pick(list, what)` | список | Подходящие из списка. `what` — значение (`"bug"`), таблица полей (`{ done = false }`) или функция, которая возвращает true |
| `doska.date_add(date, n, "work")` | дату | Дата через `n` дней, раньше — если `n` отрицательное |
| `doska.date_diff(from, to, "work")` | целое число | Дней между датами, отрицательное — если вторая раньше. Первый день не считается, второй считается |
| `print(...)` | | Видно рядом с результатом теста. На работающей доске не пишется никуда |
| `require "lib.text"` | то, что вернул файл | Выполняет `lib/text.lua` из пакета |

Пустая или неверная дата — ошибка, поэтому сначала проверьте `e.issue.due ~= ""`. Lua 5.5 с `string`, `table`, `math` и `utf8`, без
`io`, `os`, `debug`, `coroutine`, `load`, `package` и `string.dump`.

### Чтение других задач

Работает только внутри функции.

| Функция | Что даёт | Когда ничего нет |
|---|---|---|
| `doska.issue(key)` | Одну задачу | `nil` |
| `doska.related(issue, kind)` | Список, сначала незакрытые; `kind` — это `subtasks`, `blocks`, `blocked_by`, `relates_to`, `duplicates` или `duplicated_by` | Пустой список |
| `doska.search(jql, ...)` | Список с полем `total`: сколько подходит всего | Пустой список, `total` равен 0 |

- Задача из другого проекта — `nil` или не находится. Среди связанных она выглядит как `{ hidden = true, closed = false }`:
  сначала проверьте `hidden`.
- Передавайте значения через `?`, по одному на каждый, не склеивайте их с текстом.
- Доска видна такой, какой была до изменения. Поиск по тексту (`~`) — ошибка.

#### `doska.Found`

| Поле | Тип | Смысл |
|---|---|---|
| `hidden` | `boolean` | Она в другом проекте: кроме этого есть только `closed` |
| `key` | `string` | |
| `type` | `string` | |
| `title` | `string` | |
| `project` | `string` | |
| `priority` | `string` | От `P0` (высший) до `P3` |
| `assignee` | `string` | |
| `due` | `string` | |
| `start_date` | `string` | |
| `sprint` | `string` | |
| `fix_version` | `string` | |
| `estimate?` | `integer` | |
| `estimate_hours?` | `number` | |
| `value?` | `integer` | |
| `labels` | `string[]` | |
| `status` | `doska.Status` | Её статус сейчас |
| `closed` | `boolean` | |
| `parent` | `string` | Ключ; пусто, если родитель в другом проекте |
| `url` | `string` | |

#### `doska.FoundList`

| Поле | Тип | Смысл |
|---|---|---|
| `total` | `integer` | Сколько подходит, в том числе сверх первых 50 |

## Тесты

Каждый файл `.lua` в `tests/` описывает выдуманную доску и вызывает `test` на каждый случай. В них нет ни `print`, ни `require`.

```lua
board {                                  -- не обязательно, до случаев
  project = "DEMO",
  today = "2030-01-15",
  statuses = {
    { key = "review", label = "Code Review", category = "active" },
    { key = "qa", label = "Testing", category = "active" },
  },
}

test("failed tests are refused", {
  issue = { pulls = { { number = 7, tests = "failed" } } },
  from = "review",
  to = "qa",
  want = "refuse",
  text = "failed in pull request #7",
})
```

Без `board` проект — `DEMO` со статусами `to_do`, `in_progress`, `review`, `qa`, `waiting_owner`, `done`, `cancelled`. Если не сказано
иное, задача — `task` с приоритетом `P2` и ключом `DEMO-1`. Случай принимает только пять стандартных типов задач. Переходы, права,
DoR и DoD не проверяются.

#### `doska.Case`

| Поле | Тип | Смысл |
|---|---|---|
| `event?` | `string` | Без него — `status` |
| `rule?` | `string` | Имя единственной проверки, которую спросить; без него — все |
| `issue?` | `doska.CaseIssue\|string` | Ключ задачи доски или поля `doska.Issue`, каждое не обязательно; без `status`, `closed` и `url` |
| `from` | `string` | Ключ статуса до изменения; `""` — новая задача |
| `to` | `string` | Ключ статуса после |
| `who?` | `string` | Без него — `tester` |
| `by?` | `"person"\|"agent"\|"extension"` | Без него — `person` |
| `comment?` | `string` | Комментарий вместе с изменением |
| `sprint?` | `string` | В какой спринт берут или из какого убирают |
| `why?` | `string` | Без него — `removed` |
| `settings?` | `table<string, string\|number\|boolean>` | Значения настроек по ключам |
| `want` | `"pass"\|"warn"\|"refuse"` | Ожидаемый ответ |
| `text?` | `string` | Часть текста предупреждения или отказа |

#### `doska.Board`

| Поле | Тип | Смысл |
|---|---|---|
| `project?` | `string` | Ключ проекта |
| `today?` | `string` | Дата доски; без неё — настоящая |
| `statuses?` | `doska.CaseStatus[]` | Поля `doska.Status`; `label` можно не писать |
| `issues?` | `doska.BoardIssue[]` | Задачи, которые правило может прочитать |

#### `doska.BoardIssue`

| Поле | Тип | Смысл |
|---|---|---|
| `key` | `string` | |
| `type?` | `string` | |
| `title?` | `string` | |
| `project?` | `string` | Без него — проект доски; задача из другого проекта скрыта |
| `priority?` | `string` | |
| `assignee?` | `string` | |
| `due?` | `string` | |
| `start_date?` | `string` | |
| `sprint?` | `string` | |
| `fix_version?` | `string` | |
| `estimate?` | `integer` | |
| `estimate_hours?` | `number` | |
| `value?` | `integer` | |
| `labels?` | `string[]` | |
| `status` | `string` | Ключ её статуса |
| `parent?` | `string` | Ключ родителя |
| `blocks?` | `string[]` | Ключи задач, которые она блокирует |
| `relates_to?` | `string[]` | Ключи |
| `duplicates?` | `string[]` | Ключи |

## Редактор

Править и запускать правила на доске может только администратор доски, вошедший как человек. **Запустить тесты** —
`Ctrl+Enter`. **Сохранить** (`Ctrl+S`) записывает новую версию и не ставит её: нажмите **Установить** в списке версий. **Проба на
задаче** спрашивает правило о настоящей задаче и ничего не записывает; «Сохранить как тест» оставляет часть её данных (метки,
статусы, даты, числа), поэтому просмотрите случай. **Последние ответы** показывают последние 50.

На своём компьютере открывайте саму папку расширения: `.luarc.json` и `types/doska.lua` в ней дают подсказки в [Lua Language
Server](https://luals.github.io/). После обновления `doska` возьмите новый `types/doska.lua` из `doska ext new`.

## Пределы

| Что | Предел |
|---|---|
| Один вызов правила | 50 мс |
| Все правила на одну запись, массовая правка тоже | 250 мс |
| Память на вызов | 16 МБ |
| Чтений других задач за вызов | 10 |
| Задач в одном списке | 50 |
| Пакет, в архиве и распакованный | 1 МБ |
| Один файл `.lua` | 64 КБ |
| Файлов в пакете | 32 |
| Текст предупреждения или отказа | 500 знаков |
| Проверок в пакете | 100 |
| Значений в одном списке проверки | 100 |
| `print` за один вызов | 16 КБ |
| Ошибок подряд до самовыключения | 5 |

Пока функция работает, ждут все записи доски, поэтому пишите её короткой.

## Ошибки

Неверный пакет отклоняется при упаковке и установке, названы файл, строка и причина.

Функция сломана, если она вызвала ошибку, не уложилась во время или память либо вернула не ответ. Изменение проходит, в задаче
остаётся пометка, ошибка видна на странице расширения. Проект может выбрать «Если правило сломалось, не пускать». После 5 ошибок
подряд расширение выключается само, администраторы получают сообщение.

С `DOSKA_EXTENSIONS=off` доска не спрашивает ни одного расширения.
