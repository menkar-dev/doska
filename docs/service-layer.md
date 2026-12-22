# Сервисный слой: сценарий → единица работы → репозитории → события

Заметка для тех, кто добавляет правила процесса (DOSKA-103) и правила спринта (DOSKA-108), и для авторов новых записей.

## Основной паттерн (владелец 14.12): слои как в Spring Boot, нарезка по домену

**Репозиторий отдаёт модель, сервисный слой работает с моделью, наружу уходит DTO.** Каждый домен (процессы,
проекты, метки, версии, фильтры, спринты, пользователи, задачи, комментарии, связи, вложения, учёт времени,
уведомления, журнал настроек, отчёты) нарезан одинаково — как пакет фичи в Spring Boot. Так пишется любой новый
код и так переносится старый (эпик DOSKA-218).

| Spring Boot | Здесь, для домена `X` | Что делает | Чего не делает |
|---|---|---|---|
| `@Entity` / модель | тип домена без JSON-тегов (`workflow.Workflow`; модели остальных доменов выносятся из `store`) | данные и поведение самого объекта | SQL, HTTP, JSON |
| `XRepository` (слой DAO) | интерфейс `issue.XRepo` + реализация `store/x_repo.go` — репозиторий на домен; пишет в свои таблицы, чтения могут соединять несколько доменов (доска, отчёты, поиск) | SQL и сборка модели из строк; «нет строки» — `found == false` | правил, отказов, прав, «по умолчанию»; вызовов `issue` |
| `XService` (`@Service`, `@Transactional`) | правила — `issue/x*.go`, вход — `service/x.go` (тип `XService`) | правила над моделью: умолчания, NotFound, видимость, права; граница транзакции — единица работы `Write`, репозитории строятся над её `tx` | SQL, `Scan`, HTTP |
| DTO + mapper | `service/x_dto.go`: `XDTO` и функции модель → DTO | JSON-форма наружу — контракт API, её стерегут эталоны | правил |
| `@RestController` | `web` (REST и страницы), `mcp`, `view` | разбор входа, вызов `XService`, кодирование DTO | запросов к базе, правил, работы с моделью |

**Итоговая картина слоя DAO.** Весь доступ к базе — в `internal/store`, и там запросы, `Scan` и `Exec` лежат только в файлах репозиториев (`*_repo.go`, `*_tx.go`), в тестовых помощниках `*_kit.go` (под `!prod`) и в коротком списке инфраструктуры: схема и миграции, посев стандартного процесса, бэкап, драйвер и диалект pg. Репозиторий может соединять таблицы нескольких доменов (доска, отчёты, JQL-поиск), поэтому проверяется слой, а не владение таблицами. Единица работы (`*Unit`) только раздаёт репозитории над своей `tx` и SQL не пишет. Стерегут это `internal/archtest` (запросы вне `store` — реестр пуст; запросы в `store` вне репозиториев и методы единиц работы с запросом — список инфраструктуры `storeInfra`, у обоих самотест на фикстуре) и `internal/sqlguard` (динамический SQL). Запись в реестре или в списке инфраструктуры — исключение: он только убывает, новое место пишется в репозиторий. Остаются решения в хранилище (перечень `leftovers` в `store/admin_guard_test.go`): отказ разбора фильтра списка (`taskRepo.List`) и пустого запроса поиска (`Search`), отказ чтения тела вложения (`Files.put`), префиксы миграции №5 той же функцией, что и сценарий проекта, и порт `adminRepo.RequireAdmin`.

Каждый домен получает свой репозиторий, а единица работы раздаёт их (как `EntityManager` раздаёт репозитории одной транзакции). `adminUnit` раздаёт репозитории настроек и делегирует записи в задачах в `taskTx` (однострочные делегирования порта `issue.AdminTx`, SQL в них нет); чтения списков DoR/DoD для правил переходов — `checklistRepo` (`store/checklist_repo.go`); комментарии
ушли в DOSKA-235, связи — в DOSKA-236 (`store/link_repo.go`: `linkRepo`/`linkTx` пишут только `task_links`; чтения задач для
правил связей — `taskTx`; право записи в обе задачи проверяет `LinkService`, правила — `issue/links.go`, вход —
`LinkInputDTO`), вложения — в DOSKA-237: `store/attachment_repo.go` (`attachmentRepo`/`attachmentTx` пишут только
`attachments`; единица работы `attachUnit` берёт события у обработчиков эффектов, `Touch` и проект задачи — у `taskTx`),
порты и модель `issue.Attachment` (без тегов, кодируется только `AttachmentDTO`) — `issue/attach_ports.go`, правила и
сценарии — `issue/attach.go`, права и видимость — `AttachmentService` (`service/attachment.go`, вход — `AttachInputDTO`).
Содержимое файлов — не SQL: каталог `Files` отдаёт порт `issue.AttachFiles` (`store/attachments.go`), он же собирает
мусор. Каталог `Files` и `GCFiles` — только файловая часть, учёт ссылок и ожидающих ротации файлов читает и пишет `attachment_repo.go`; шаблон страницы
задачи читает модель `issue.Attachment` через методы `Image` и `URL`.

уведомления — в DOSKA-239: `store/notifications_repo.go` (`notificationRepo`/`notificationTx` пишут только
`notifications` и `watchers`; уведомления по записям журнала создают `effectPorts.NotifyMention/NotifyWatch` и
`commentUnit.DropNotifications` через `notificationTx` в той же транзакции), модели `issue.Notification` и `issue.Watcher`
без тегов — `issue/notify.go` (там же правила: адресат, предел, прочтение, кто подписывается), права и видимость —
`NotificationService` (`service/notification.go`, наружу `NotificationDTO`/`WatcherDTO`). Права на задачу
(`canWriteTask`, `seeVia`, `writeVia`, `taskRights`) остались только у тестовых помощников `*_kit.go` и лежат в
`access_kit.go` (`!prod`); `RedactLog` нужен карточке задачи и лентам.

Слой статусов (DOSKA-224) — `issue.Statuses` (`store/status_repo.go`, `svc` собирает его в `service.New`): статус по номеру, по
`(процесс, ключ)`, статусы процесса проекта; без кэша, но интерфейс позволяет поставить кэш-декоратор с сбросом на записи процесса. Читающие
SQL соединяют `tasks → projects → workflow_statuses` по `status_id` (представление `task_state` — одно место правила «процесс задачи»).
Запись статуса (DOSKA-246) — только номером: `tasks.status` и триггеры статуса и проекта удалены, ключ из входа `taskTx` (создание, правка,
перевод, переезд процесса, спринт) переводит в номер через `issue.StatusInProject` по процессу проекта задачи — отказ называет проект и ключ.
Смена процесса проекта переназначает номера задач (`RemapStatuses`: тот же ключ — номер нового процесса), остальные едут переездом по карте.

Журнал и фильтры по номеру (DOSKA-247). Аргумент-статус записи (`issue.St`, для ключа в записях настроек — `issue.StKey`) хранит номер: `marshalArgs` ставит его по `(процесс, ключ)` в той же транзакции, читает `evRender.live` через слой статусов, записанные ключ и подпись остаются запасными, если статуса уже нет. Прежние записи без номера читаются по ключу в процессе записи, как раньше; миграция №33 (Postgres №11) переводит их в номера, ненайденное оставляет с пометкой `"u":1`. Сохранённый фильтр хранит значения `status` литералами `#12` или `#12/15` (один ключ в нескольких процессах); `filterRepo.StoreJQL` переписывает набранный запрос по разбору (`jql.RewriteStatuses`, остальной текст не трогается), `ShowJQL` возвращает ключи; наружу фильтр отдаёт `FilterService`, исполняется хранимая форма. Ввод JQL и подсказки остаются ключами.

Образец — процессы (DOSKA-225 и 226); любой следующий домен копирует эту раскладку.

| Файл | Что лежит |
|---|---|
| `store/workflow_repo.go` | весь SQL процессов и сборка модели: `workflowRepo` — чтения над `Querier`, `workflowTx` — встраивает его и пишет в `tx` |
| `issue/workflow_ports.go` | порты: `WorkflowReader` (узкие чтения для задач и спринтов), `WorkflowRepo` (чтения домена), `WorkflowTx` (записи единицы работы) |
| `issue/workflow_read.go` | правила чтения: `LoadWorkflow` (NotFound), `WorkflowOf`, `Workflows`, `OnlyVisible`; тест без базы — `workflow_read_test.go` |
| `issue/workflow_write.go` | сценарии записи и типы входа/плана; права не проверяют |
| `service/workflow.go` | `WorkflowService`: видимость, права на запись (`Access`), граница транзакции |
| `service/workflow_dto.go` | DTO чтения, входа и плана; мапперы в обе стороны |
| `service/workflow_test.go` / `workflow_store_test.go` | на фейках портов / на настоящей базе |

Правила:

- **Репозиторий пишет только свои таблицы**, правил в нём нет; сторож — `admin_guard_test.go`. Запись есть только у
  `XTx`: репозиторий над базой её по типу не имеет. Привязка проекта к процессу (`UPDATE projects`) — запись домена
  проектов.
- **Один путь к репозиторию.** Вне транзакции сценарий получает `XRepo` параметром (его держит сервис), внутри —
  `tx.XTx()`, взятый один раз, для чтений и записей. Единица работы раздаёт репозитории и чтений их не отдаёт.
- **Внедрение через конструктор.** `NewWorkflowService(repo, units, acl)` хранит только порты, `store` не
  импортирует. Порт прав `service.Access` объявлен в `service`; его реализует `principalAccess` над принципалом
  из контекста (`issue.Principal`). Точка сборки — `service.New(st)`, зовёт её один раз `app`; `web` и `mcp` получают
  готовый `*service.Service`.
- **Куда класть правило:** в `issue` — правила над моделью и портами хранения (NotFound, умолчания, валидация,
  порядок отказов); в `service` — права читающего и пишущего (`Access`), сборка DTO и граница транзакции.
- **Наружу только DTO**: и чтения, и вход/план записи (`WorkflowInputDTO`, `WorkflowPlanDTO`); JSON-теги модели
  адаптеры не видят.
- **`ctx context.Context` — первый параметр** каждого метода портов репозитория и единицы работы; `Querier` — `QueryContext`/`QueryRowContext`, `context.Background()` — только в самой внешней точке (запуск, миграции, `*_kit.go`).
- **Имена:** порт записи `XTx`, метод единицы работы `XTx()`, реализация `xTx`; файлы домена — `x_ports.go`,
  `x_read.go`, `x_write.go`; число единственное.

Версии (DOSKA-229) — вторая копия образца: `store/version_repo.go` (`versionRepo`/`versionTx`), `issue/version_ports.go`,
`version_read.go`, `version_write.go`, `service/version.go` (`svc.Versions()`), `version_dto.go`. Что отличается:
модель `issue.Version` лежит в `issue/version.go` (у процессов — свой пакет `workflow`, для одного типа пакет лишний);
просрочку (`MarkOverdue`) считает сервис на «сегодня» хранилища, репозиторий её не знает; записи в `tasks`
(`SetTaskVersion`, `ClearVersion`) — записи домена задач, их делает `taskTx` (порт `VersionTaskOps`, `adminUnit` делегирует), как и `MoveOps`; состав версии сервис берёт у домена задач портом `TaskLister` (`*store.Store` его выполняет).

Фильтры (DOSKA-230) — вторая копия образца: `store/filter_repo.go`, `issue/filter_{ports,read,write}.go`, `service/filter.go`
(`svc.Filters()`), `service/filter_dto.go`. Отличия: модель `issue.SavedFilter` живёт в `issue` (отдельного пакета домена нет);
`ValidateJQL` — метод `FilterRepo`, потому что разбор запроса идёт над тем же `Querier`, что и записи (в `filterRepo` для этого лежат
диалект и «сейчас», в `filterTx` — `stamp`); `Access` получил `CanAnyAuthor` — чужой фильтр правит администратор в интерфейсе.
Запуск запроса по задачам (`Search`, `FilterCounts` в `store/filters.go`) — поиск задач, не хранение фильтра: остаётся до
переноса домена задач; ссылку на фильтр разрешает `FilterService.Resolve`, в `Search` приходит готовая модель.

Спринты (DOSKA-231) — копия образца: `store/sprint_repo.go` (`sprintRepo` — чтения со сводкой по видимому составу, `sprintTx` —
записи только в `sprints`, `sprint_tasks`, `sprint_burndown`; `sprintUnit` раздаёт `SprintTx()`),
`issue/sprint_{ports,read,ops,rules}.go` и `plan.go`, `service/sprint.go` (`svc.Sprints()`), `sprint_history.go`, `sprint_dto.go`.
Отличия: записи в `tasks` (спринт и статус задачи при завершении и удалении спринта) — порт `SprintTaskOps` на единице
работы, как `MoveOps` и `VersionTaskOps`; права (администратор) проверяет `SprintService`, сценарии `issue` их не знают;
«сегодня» (`DaysLeft`) ставит сервис, репозиторий его не знает; burndown — правило `issue.Burndown` над точками репозитория,
читает его только администратор (точки сняты по всей доске); история закрытого спринта и поиск по закрытым собираются в
сервисе из состава репозитория и задач домена задач (`SprintTasks` — тот же `*store.Store`, пока домен не перенесён); итог
планирования — `PlanResultDTO`, пакет правок задач остаётся за `issue.Plan`. Рисует burndown `view.BurndownSVGLang`, а не store. Разбор ссылки `ResolveSprint` идёт через `issue.UnitRules` над единицей задач (`newSprintUnit`).

Метки (DOSKA-228) — ещё одна копия: `store/label_repo.go` (`labelRepo`/`labelTx`, пишет только `labels`), `issue/label{,_ports,_read,_write}.go`,
`service/label.go` (`svc.Labels()`), `service/label_dto.go`. Отличия: модель `issue.Label` несёт `Usage` — число задач считается подзапросом по
`task_tags` в самом чтении; записи в `task_tags` (`Retag`, `RemoveTag` при слиянии и удалении) — запись домена задач, остались на `AdminTx`
(порт `LabelTaskOps`); «быстрая» метка из правки задачи (`EnsureLabels`) заводится через `LabelTx()` единицы работы задачи, права на неё
не проверяются, как и раньше. Чтение меток задачи (`store.go`, соединение `task_tags` с `labels`) — чтение домена задач, переедет с ним. Подсказки меток в JQL и командах читает `SuggestRepo` (DOSKA-221).

Проекты (DOSKA-227) устроены так же: `store/project_repo.go` (`projectRepo`/`projectTx`, пишет `projects`, `flow_daily` и
настройки доски и чеклистов проекта в `fields.config`), `issue/project_{ports,read,write}.go`, `service/project.go` +
`project_dto.go` (`svc.Projects()`). Видимость проектов — правило сервиса (`Access.CanSee`), скрытый проект отвечает как
отсутствующий. Записи в таблицы задач, которые тянут сценарии проектов (`RetireKeys`, `RemoveProjectTasks`), лежат в порту `ProjectTaskOps`
на `AdminTx` и уйдут с доменом задач; чтения `tasks` в `ProjectRepo` (счётчики, `ProjectTasks`, `OtherLinked`) — тоже.

Пользователи и доступ (DOSKA-232) — копия образца: `store/user_repo.go` (`userRepo`/`userTx`: `users`, `project_members`),
`store/session_repo.go` (`sessionRepo`/`sessionTx`: `sessions`), `issue/user.go` (модели `User`, `Member`, `Session`),
`user_ports.go`, `user_read.go`, `user_write.go`, `principal.go`, `service/user.go` (`svc.Users()` — пользователи, участники,
пароли; `svc.Auth()` — вход, входы по cookie, принципал), `user_dto.go`. Что отличается: единица работы своя
(`UserUnits` → `UserUnit.UserTx()/SessionTx()/Audit`), чтобы не делить `AdminTx` с другими доменами; хэш пароля лежит в
репозитории как есть, считает и сравнивает его порт `PasswordHasher` (`store/password.go`, bcrypt), а «нет такого» и «пароль
не тот» неотличимы и по времени — правило `issue.Authenticate`. **Права — модель принципала:** `issue.Principal` с
`CanSee/SeesAll/CanWrite/IsAdmin/VisibleKeys`, кладёт его в контекст адаптер аутентификации (`service.WithPrincipal`);
агента по личному токену — `service.WithWriter`; видимость и права решает `issue.WriterOf`, `PrincipalOf` — только «кто вошёл в
интерфейс». `service.Access` читает его, администратора проверяет сервис до сценария. В SQL видимость остаётся предикатом `VisSQL`
(строится в `store/access.go` из `Principal.VisibleKeys()`): его зовут чтения задач, отчётов и поиска, и решение «кто что
видит» там принимает модель, но звать сервис из этих запросов нечем, пока их домен не перенесён.

Журнал настроек (DOSKA-240) — копия образца: `store/audit_repo.go` (`auditRepo` — страницы по id, `auditTx` — запись в `audit`; только
этот файл пишет таблицу, кроме посева стандартного процесса в `standard_workflow.go` и миграций схемы), `issue/audit{,_ports,_read}.go`, `service/audit.go` (`svc.Audit()`) и `audit_dto.go`.
Отличия: порт записи `AuditTx.Audit` не отдельный сценарий, а метод единиц работы всех доменов (`AdminTx`, `SprintUnit`, `UserUnit`),
каждая отдаёт запись через `Store.auditTx(tx)`; текст записи собирается на языке читателя в репозитории; «лишняя запись сверх limit» —
правило `issue.ReadAudit`, читает журнал только администратор (`AuditService`, `Access`).

Задачи, чтения (DOSKA-233): модель `issue.Task` (`issue/task.go`; `store.Task` — алиас) без JSON-тегов и с `MarshalJSON`, который отказывает: закодировать
её мимо `service.TaskDTO` нельзя, забытое место падает, а не меняет ответ. `store/task_repo.go` — `taskRepo` (карточка с производными полями,
список по `TaskFilter` вместе с компиляцией JQL и предикатом `VisSQL`, связи, исполнители, разбор ссылки); `issue/task_ports.go` — порт
`TaskRepo` и `TaskFilter`; `issue/task_read.go` — правила (`LoadTask`: нет или не видна — один отказ, `GroupLinks` прячет задачи
невидимых проектов, `AllowedFrom`, `ResolveVisible`), `issue/task_summary.go` — `Summarize`; `service/task.go` — `TaskService`
(`svc.Tasks()`: `Get`, `Detail`, `List`, `Summary`, `Assignees`, `Resolve`), `service/task_dto.go` — `TaskDTO`, `TaskDetailDTO`, `SummaryDTO`,
`BulkResultDTO`, мапперы. Карточку собирает сервис: журнал, работы, вложения и наблюдатели — чужие, ещё не перенесённые домены, их отдаёт
`Store.Extras`. Экраны отчётов (дашборд, роадмап, статус) держат модель задачи и кодируют её зеркалами `MarshalJSON` в `service/reports_dto.go`. `Store.Get/List/Assignees` — тонкие
обёртки для хранилища и записей, `Detail/Summary` — для тестов (`task_kit.go`). `Store.Extras` — чтения чужих доменов в карточке (вложения, наблюдатели; журнал берёт у `entryRepo`), уйдёт с ними. Запись задач — в абзаце ниже (DOSKA-234). Не перенесено: разбор параметров списка
остался в `taskRepo.List` (запись в `leftovers`), чтения `tasks` в `ProjectRepo`, `Search`.

Задачи, запись (DOSKA-234): `store/task_tx.go` — `taskTx` (встраивает `taskRepo`, пишет только `tasks`, `task_tags`, `task_keys`; сторож
`admin_guard_test.go`: эти таблицы пишет `task_tx.go` и миграции). Записи, которые другие домены делают в задачах, лежат там же и
названы по доменам: `MoveOps` (процессы), `VersionTaskOps`, `ProjectTaskOps`, `LabelTaskOps`, `WorklogTaskOps`, `SprintTaskTx` (спринты);
`adminUnit`, `sprintUnit` и `worklogUnit` держат их однострочными делегированиями, SQL — только в `taskTx`. Единица работы
записи — `taskUnit` (`store/task_unit.go`): раздаёт `Tasks()`, `Workflows()`, `Projects()` (`ProjectNumbers` — сквозной номер и ключ),
`Versions()`, `Sprints()` (`TaskSprints` — разбор ссылки на спринт, имя, объём), `Labels()`, `Links()`, `Checklists()`; своих запросов у неё нет.
В `issue` её порт — `TaskUnit` (`issue/task_unit.go`), а `NewScope` собирает из неё прежний `Tx` сценариев: создание, правка, переходы,
пакет и перенос в бэклоге (`create.go`, `update.go`, `bulk.go`, `rank_move.go`) остались как были, решения и порядок отказов те же.
Права записи — правила `issue.TaskAccess` над `ProjectRights` и `TaskProjects` (порядок прежний: проект, родитель, блокеры; в правке —
задача, затем цели); `issue.NewRepo(units, access)` складывает их с единицами работы в `Repo`, который берёт сценарий. `TaskService`
(`service/task.go`) — граница записи: `Create`, `Update` (в том числе переходы по процессу), `BulkEdit`, `Move`, `Batched`; права даёт `Access`,
перечитывание результата — `Get`. Входы — `TaskCreateDTO`, `TaskPatchDTO`, `TaskBulkDTO` (`service/task_input_dto.go`, JSON прежний,
`task_input_dto_test.go` сверяет их с моделями). `store.requireWrite` и `checkPatchTargets` убраны: `canWriteTask` для ещё не перенесённых
доменов (связи, вложения, уведомления) идёт через то же `issue.CheckTaskWrite`. Остаются у домена задач: итоги `Created`,
`Updated` и `store.BulkResult` — модели (проекции `view.Short*` и `compactAll` строят их по модели), `backfillTypesAndKeys` (миграция типов и ключей) пишет `tasks` вне `taskTx` и записан в сторожа с причиной. Пакет из разбора
command (`TaskService.bulk`) принимает модель `issue.BulkInput` — единственный вход записи мимо DTO, у команд своя форма входа.

Учёт времени (DOSKA-238): `store/worklog_repo.go` (`worklogRepo` — чтения журнала работ, `worklogTx` — пишет только `worklogs`; единица работы
`worklogUnit` раздаёт `WorklogTx()`), `issue/worklog{,_ports,_read,_write}.go` (модель `issue.Worklog` без JSON-тегов и с отказным `MarshalJSON`),
`service/worklog.go` (`svc.Worklogs()`: `Get`, `List`, `Log`, `Delete`), `service/worklog_dto.go` (`WorklogDTO`, `LogWorkInputDTO`). Отличия:
остаток задачи (`WorkTask`, `SetRemaining`) — порт `WorklogTaskOps` на единице работы, как `MoveOps`: чтение и запись домена задач; права на задачу
(`CheckTaskWrite`, `CheckWorklogWrite`, видимость `LoadWorklog`) — правила `issue` над портами `TaskProjects` и `ProjectRights`, их исполняет
`Access` (в него добавлены `Scoped` — запрос под принципалом, и `CanWrite`); без принципала проект задачи не ищут, как и прежде. Проверки до сценария,
«сегодня» передаёт сервис. Журнал работ карточки `TaskService` берёт у `WorklogRepo`. Запись работы, остаток и событие журнала — одна транзакция.
Методы `Store.LogWork/DeleteWorklog/Worklog/Worklogs` остались только тестовыми помощниками (`worklog_kit.go`).

Комментарии и журнал задачи (DOSKA-235): `store/entry_repo.go` — `entryRepo` (чтения: запись, ревизии, журнал задачи с событиями на языке читателя,
лента с видимостью предикатом `VisSQL`) и `entryTx` (пишет только `entries` и `entry_revisions`: `AppendEvent`/`AppendComment` зовут обработчики эффектов
в транзакции любого домена, `AddRevision`/`SetText`/`MarkDeleted`/`PurgeRevisions` — сценарии комментариев); `commentUnit` раздаёт `EntryTx()`, `Emit`, `TouchAt`
и `DropNotifications`. Модели `issue.Entry`/`Revision`/`Activity` (`issue/entry.go`) без JSON-тегов, `Entry` отказывает при кодировании мимо DTO; `store.Entry` — алиас.
`issue/entry_ports.go` — порты, `entry_read.go` — правила чтения (`LoadEntry`, `CheckEntryWrite`, `CommentHistory`, `ReadActivity`: лимит, порядок отказов — проект,
вид; итог только администратору и токену; скрытие событий о невидимом через `LogRedactor`), `comments.go` — сценарии `AddComment`/`EditComment`/`DeleteComment`/
`PurgeCommentHistory` над единицей работы. `service/comment.go` — `CommentService` (`svc.Comments()`: `Add`, `Edit`, `Delete`, `PurgeHistory`, `History`, `Activity`), права —
`issue.CheckTaskWrite`/`CheckEntryWrite` над `Access`, `service/comment_dto.go` — `EntryDTO`, `RevisionDTO`, `CommentHistoryDTO`, `ActivityDTO`, вход ленты `ActivityQueryDTO`.
Отличия: `updated_at` задачи при комментарии пишет `taskTx.TouchAt` (порт `CommentTaskOps`); удаление уведомлений об удалённой записи — функция
`notifications_repo.go` (порт `DropNotifications`, домен уведомлений — DOSKA-239); `RedactLog` остался в `store/access.go` (домен доступа), его зовёт `Store.Extras`
и лента через порт `LogRedactor`; шаблоны страниц читают модель `issue.Entry` (в `TaskDetail.Log`, `ActItem`), в JSON её заменяет DTO (`EntryDTOs`); `Store.Activity`,
`CommentHistory` и `Comment/EditComment/DeleteComment` — тестовые помощники (`social_kit.go`). `Store.CheckProject` удалён: лента проверяет проект через `ProjectRepo` и `Access`.

Отчёты и экраны (DOSKA-220): `store/report_repo.go` (`reportRepo` — агрегирующие чтения: счётчики доски, срезы потока, итоги версий и эпиков, статусы процессов, давность статуса; SQL только там, чтения соединяют таблицы; срезы потока по-прежнему пишет `Store.snapFlow`), порт `issue/report_ports.go` (`ReportRepo` и строки-модели), `service/reports*.go` (`svc.Reports()`: `Dashboard`, `Status`, `Roadmap`, `Velocity`, `Flow`, `Releases`, `Sprint`), `service/reports_dto.go` (`DashboardDTO`, `StatusReportDTO`, `RoadmapDTO`, `FlowDTO`, `ReleaseProgressDTO`, `VelocityDTO` и части; JSON прежний). Сервис берёт задачи у `TaskService`, спринты, проекты и версии у их сервисов, «сегодня» — часы сборки. Отличия: экран и есть DTO, отдельной модели экрана нет — правила (роли статусов, «ждёт владельца», подсказки поиска, шкала роадмапа) считаются в сервисе и проверяются на фейках портов (`reports_test.go`); DTO держат `*issue.Task` ради шаблонов страниц, в JSON он идёт зеркалами. Пакет `view` отчётов больше не строит: в нём остались проекции ответов (`readproj`, `writeproj`, `journal`, `meta`) и SVG-графики (`charts.go`, `burndown.go`) над DTO.

Ещё отступление отчётов: имена и категории статусов процессов (`StatusLabels`, `ProcessStatuses`, `StatusWaitsOwner`) читает
`reportRepo` агрегирующим чтением, а не `WorkflowService`.

Подсказки JQL и команд (DOSKA-221): пакет `jql` больше не знает `*store.Store` и SQL. `issue/suggest_ports.go` — порт `SuggestRepo` (разбор запроса, счётчики задач, справочники статусов, проектов, меток, исполнителей, спринтов, релизов, эпиков и последних задач; строки-модели `Suggest*`), `store/suggest_repo.go` — его реализация: чтения соединяют несколько доменов, видимость — предикат из принципала, собранный типом `sqlq.Frag` (записей в реестре сторожа нет), равные по счёту сортируются в Go побайтово, а не `ByteOrder` диалекта. `jql.Suggester` (`jql/suggester.go`: `JQLSuggest`, `CommandSuggest`, `ParseCommand`, `ApplyCommand`) получает порт и `TaskRefs` (разбор ссылки родителя — `TaskService.ResolveAny`) через конструктор; точка сборки — `service.New`, доступ у адаптеров — `svc.Suggest()`. Отступления: запись пакетной правки команды идёт через `Service.BulkEdit` (домен задач, DOSKA-234); компилятор JQL (`jql.go`) собирает только условия с плейсхолдерами, справочные чтения для подсказок отказа — `ProjectKeyByRef`, `ProjectKeysHint`, `StatusKeysByName`, `StatusKeysHint` в store.

Ещё отступление журнала: текст событий рендерит `newRenderer` в store над `workflowRepo`, а не через `WorkflowService`.

Отступления: DTO истории и плана спринта отдают `*store.Task`, `BulkFailure` и `TaskWarnings` (`sprint_history.go`) — шаблонам страницы нужна модель, в JSON она не идёт; `PlanResultDTO` уже отдаёт `TaskDTO`. Ещё, пока не перенесены правила из адаптеров: страницы доски, задачи и планирования получают
модель (`Workflows().Model`, `ProjectModel`) и кодируют `workflow.Workflow` напрямую, поэтому JSON-теги на модели
остаются. Вне образца: сценарии задач и спринтов берут узкие чтения `WorkflowReader` у единицы работы, а не у `WorkflowService`; алиасы `store.WorkflowInput`/`ProjectWorkflowInput` остались ради набора тестов.

## Куда что идёт

```
адаптер (web, mcp)        разбирает вход, кодирует ответ; решений нет
   │
   ▼
service.Service           единственная точка записи; вытаскивает Actor из контекста (права «любой автор»),
   │                      после записи перечитывает то, что увидит вызывающий
   ▼
issue.<Сценарий>          решения: валидация, права, порядок отказов, события. Знает только порты
   │                      (интерфейсы Repo/Tx), базы не видит
   ▼
store.<Repo>() → Write    репозиторий: открывает единицу работы (мьютекс записи, advisory lock в Postgres,
   │                      снимки); unit — реализация порта над *sql.Tx
   ▼
таблицы + Emit(Event)     unit только читает и пишет строки; события (журнал задач, упоминания, блокеры,
                          уведомления) выпускает сценарий, а пишет обработчик issue.Effects в той же
                          транзакции; запись в журнал настроек — unit.Audit
```

Порты по предметам: `issue.Repo`/`Tx` (сценарии задач; единица работы — `TaskUnit`), `SprintRepo` (спринты), `PlanRepo`, `LinkUnits` (`LinkRepo`/`LinkTx`), `EntryRepo`/`CommentUnits` (журнал и комментарии),
`WorklogRepo`, `AttachRepo` и `AdminRepo`/`AdminTx` (версии, фильтры, проекты, процессы, метки, настройки проекта).

## Где лежит новое правило

| Правило | Куда |
|---|---|
| проверка поля, отказ валидации, «нельзя в архивный проект», подтверждение числом | функция сценария в `internal/issue` |
| условие/валидатор/пост-функция перехода (DOSKA-103) | `issue.Update`, решение `decide` над портом; данные правила — в `internal/workflow` |
| право (администратор, автор записи) | сценарий зовёт порт `RequireAdmin`; «любой автор» приходит параметром из `Actor` в service |
| событие журнала или уведомление | `tx.Emit(&issue.EntryAppended{…})` и соседние события; в журнал настроек — `tx.Audit(…)` |
| новый SQL | метод unit в `internal/store/*_repo.go`, без `if` по смыслу данных; динамический SQL — в реестр `internal/sqlguard` |
| чтение для списка или страницы | репозиторий отдаёт модель, правила и DTO — `service` (образец — процессы, см. выше); старые чтения — прямой запрос store с видимостью предикатом SQL (`VisSQL`), переносятся по DOSKA-218 |

Порядок отказов — часть контракта: проверка, которая раньше стояла до чтения, не должна уехать после него. Тексты
и коды отказов не меняются при переносе; их стерегут эталоны `internal/web/*_corpus_test.go` (`testdata/golden_*`).

## Что стерегут тесты

- `service/guard_test.go` — адаптеры не пишут в store и не зовут сценарии `issue` мимо `Service`;
- `archtest` — запросы вне `store` запрещены (реестр пуст); в `store` запросы только в репозиториях, `*_kit.go` и списке инфраструктуры, метод единицы работы с запросом — нарушение;
- `store/*_guard_test.go` — в хранилище нет решений: запрещены `i18n.Invalid/Forbidden/Conflict`, события и проверка права
  вне перечня `leftovers`, вызовы сценариев и правил `issue`, запись в таблицы предмета мимо репозитория и функции-правила
  прежних имён; перечень `leftovers` — то, что ещё не перенесено, с причиной, и тест падает, когда запись устарела;
- `sqlguard` — динамический SQL только по реестру.

Тестовые обёртки над сценариями (`CreateVersion`, `SaveWorkflow`, …) лежат в `store/*_kit.go`: прод идёт через `service`.
