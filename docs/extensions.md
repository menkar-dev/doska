**English** · [Русский](extensions.ru.md)

# Extensions

An extension is a package of Lua with rules for changes of an issue. A rule lets a change pass, warns or refuses it, in
the browser, REST, MCP, commands and bulk edit alike. It sees the issue, the change and the settings of the project, and can
read other issues of the same project. It cannot write, open files or use the network.

The API is version 1 and a trial one until Doska 1.0.

## Make and install one

In the browser: Settings → Workspace → Extensions → **New rule**. On your computer, with Go 1.25 or newer, from a checkout:

```bash
go build ./cmd/doska            # doska, or doska.exe on Windows
./doska ext new my-rule         # a folder with a working rule and its tests
./doska ext test my-rule        # exit code 0 when all cases pass
./doska ext pack my-rule        # writes my-rule-0.1.0.zip; -o FILE.zip for another name
```

A board administrator installs it in Settings → Workspace → Extensions → **Install from a file**. Then a project
administrator turns it on in the settings of the project, section Extensions. For a new version change `version` and
upload again; the board can go back to an earlier one. Examples with tests: [examples/extensions](../examples/extensions).

## The package

| File | In the package | What it is |
|---|---|---|
| `manifest.json` | yes | Who the extension is |
| `main.lua` | yes | Registers the rule |
| other `.lua`, also in one subfolder | yes | Run before `main.lua`, in the order of their names |
| `README.md`, `LICENSE` | yes | For people |
| `tests/` | no | Cases for `doska ext test` |
| `types/`, hidden files, `.zip` files at the top | no | For the editor and your own use |

Other files, links and names that differ only in the case of letters are refused.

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

| Key | Required | Value |
|---|---|---|
| `id` | yes | 2 to 40 characters: small Latin letters, digits, `-`; does not start with `-` |
| `name` | yes | Shown to people, up to 80 characters |
| `version` | yes | Your own version, up to 30 characters |
| `api` | yes | `1` |
| `points` | no | Where the board asks the extension: `validate`, `rule.status`, or both. Without the key it is `rule.status` |
| `author` | no | Up to 80 characters |
| `description` | no | Up to 300 characters |

### Settings

A setting is a value that differs between projects, up to 16 in a manifest. Do not keep secrets there: the values are shown
on the page and written to the history of the project.

| Key | Required | Value |
|---|---|---|
| `key` | yes | 1 to 40 characters: small Latin letters, digits, `_`; starts with a letter |
| `title` | yes | A text, or texts by language (`en`, `ru`) with `en` among them; up to 80 characters |
| `type` | yes | `text`, `number`, `boolean` (yes or no) or `choice` |
| `options` | for `choice` only | 1 to 32 different texts, shown as written |
| `default` | no | A value of the type. A `boolean` without one is `false` |
| `required` | no | The extension cannot be turned on in a project while this setting has no value |

A project administrator fills them in where the extension is turned on, or with
`PUT /api/v1/projects/{key}/extensions/{id}`: `settings`, `on`, `strict`; only what is sent changes, `null` or `""` goes back
to the default. A function reads `doska.settings.max_points` (`nil` without a value), a table names `"@settings.max_points"` in
`from`, `to`, `type`, `priority`, `label`, `assignee` and `answer`. Do not write `to = doska.settings.status`: a table is read
once, with the default. While a required setting is empty the rule counts as [broken](#errors).

## The rule

A check has a name, a filter, a need and a text. The board answers from the table without running a script:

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

A name has up to 40 characters: small Latin letters, digits, `-`, `_`. Answers call the check `extension/check` in `rules` (REST)
and `structuredContent.rules` (MCP).

When words are not enough, `run` answers in place of `need`. It is called only when the filter fits:

```lua
doska.validate "work_limit" {
  event = "status",
  to = "in_progress",
  run = function(e)
    local who = e.issue.assignee
    if who == "" then return end
    local busy = doska.search("status = ? AND assignee = ?", e.to.key, who)
    if busy.total >= 3 then
      return doska.refuse(who .. " already has " .. busy.total .. " issues in progress")
    end
  end,
}
```

#### `doska.Validate`

| Word | Type | Meaning |
|---|---|---|
| `event` | `string\|string[]` | `create`, `status`, `sprint.enter`, `sprint.leave` |
| `from?` | `string\|doska.StatusIs\|(string\|doska.StatusIs)[]` | The status before: a key, or `{ category = "done" }` |
| `to?` | `string\|doska.StatusIs\|(string\|doska.StatusIs)[]` | The status after |
| `why?` | `string\|string[]` | Why it leaves a sprint: `removed`, `moved` (to another one) or `postponed` (to the next one) |
| `type?` | `string\|string[]` | Type of the issue |
| `priority?` | `string\|string[]` | `P0` to `P3` |
| `label?` | `string\|string[]` | The issue has the label |
| `assignee?` | `string\|string[]` | Name of the assignee; `"@who"` is the one who makes the change |
| `settings?` | `table<string, string\|number\|boolean>` | Values that settings of the project have |
| `need?` | `doska.Need` | What must be there, all of it |
| `stop?` | `boolean` | `true`: the answer is given every time |
| `run?` | `fun(e: doska.Event): doska.Answer?` | A function in place of `need` |
| `answer?` | `string` | `refuse` (when left out), `warn`, or a choice setting with the options `refuse`, `warn`, `pass` |
| `say?` | `string` | The text of the answer; required with `need` and `stop` |

Write exactly one of `need`, `stop` and `run`. A list means any of its values; all the words written must fit.

`say` may hold `{issue}`, `{title}`, `{from}`, `{to}`, `{who}`, `{assignee}`, `{sprint}`, `{items}` (checklist items not
ticked), `{pull}` (pull requests whose tests do not fit), `{subtasks}` (how many are open) and `{settings.key}`.

#### `doska.StatusIs`

| Word | Type | Meaning |
|---|---|---|
| `category` | `string\|string[]` | `backlog`, `active`, `waiting`, `done`, `cancelled` |

#### `doska.Need`

| Word | Type | Meaning |
|---|---|---|
| `estimate?` | `boolean\|string\|string[]` | `points`, `hours`; `true` is either |
| `assignee?` | `boolean\|string\|string[]` | `true` is anybody; a name or `"@who"` |
| `label?` | `string\|string[]` | One of the labels |
| `checklist?` | `string\|string[]` | `dor` or `dod`: its required items are ticked |
| `pull_request?` | `boolean\|string\|string[]` | A linked pull request that is `open`, `merged` or `closed`; `true` is any |
| `tests?` | `string\|string[]` | Every open pull request has one of these results: `passed`, `running`, `failed`, `""` (none) |
| `subtasks?` | `"closed"` | Every subtask is closed |
| `comment?` | `boolean` | `true`: a comment comes with the change |

### When it is asked

| Event | When |
|---|---|
| `create` | An issue is created, or comes from another project. `to` is the status asked for: an issue created in a sprint may start in the queue status |
| `status` | The status changes. A new issue is asked about only when it is created outside the backlog |
| `sprint.enter` | It is put into a sprint, also at its creation |
| `sprint.leave` | It is taken out of a sprint that is not over; `why` says where to |

One change may be several events. A refusal goes before the warnings, and the warnings make one question. A new issue and one
from another project come from the category `backlog` with an empty key.

Nothing is asked, DoR and DoD included, at an import, a change of a workflow or of the mode of a project, the completion or
deletion of a sprint, and undo of a move. In a project in the simple mode no extension is asked.

The rules of the board itself have names too: `create.status.backlog`, `start.dor`, `close.dod`, `move.graph`,
`sprint.enter.no_backlog`, `sprint.leave.finished`, `sprint.leave.status`, `sprint.postpone.status`.

### Answers

| Return | What happens |
|---|---|
| nothing (`nil`) | The move passes |
| `doska.warn(text)` | The person confirms the move; over REST the answer is 409 `err.rules.warn`, and the agent repeats it with `ack_warnings` |
| `doska.refuse(text)` | The move is not made; over REST the answer is 400 `err.ext.refused` |

The point `rule.status` is the earlier form, `doska.rule.status(function(e) … end)`: one function for every change of status. It
still works.

## What the rule gets

`?` marks a field that may be `nil`. Empty texts are `""`.

#### `doska.Event`

| Field | Type | Meaning |
|---|---|---|
| `event` | `string` | `create`, `status`, `sprint.enter` or `sprint.leave` |
| `issue` | `doska.Issue` | The issue as it will be after the change |
| `from` | `doska.Status` | The status before; `key` and `label` are empty for a new issue |
| `to` | `doska.Status` | The status after |
| `who` | `string` | Name of the person or agent who makes the change |
| `by` | `"person"\|"agent"\|"extension"` | Who makes it, as the board knows it: a shared token counts as an agent |
| `today` | `string` | Date of the board, `YYYY-MM-DD` |
| `comment` | `string` | The comment that comes with the change |
| `sprint` | `string` | The sprint it enters or leaves; empty at other events |
| `why` | `string` | `removed`, `moved` or `postponed`; empty at other events |

#### `doska.Issue`

| Field | Type | Meaning |
|---|---|---|
| `key` | `string` | Like `DEMO-12`; empty for a new issue |
| `type` | `string` | `task`, `bug`, `story`, `epic`, `subtask` |
| `title` | `string` | |
| `description` | `string` | |
| `project` | `string` | Key of the project |
| `priority` | `string` | `P0` (highest) to `P3` |
| `assignee` | `string` | |
| `due` | `string` | `YYYY-MM-DD`, so `e.issue.due < e.today` compares dates |
| `start_date` | `string` | `YYYY-MM-DD` |
| `sprint` | `string` | Name of the sprint |
| `fix_version` | `string` | Name of the release |
| `estimate?` | `integer` | Story points |
| `estimate_hours?` | `number` | Estimate in hours |
| `value?` | `integer` | Value |
| `fields` | `table<string, any>` | Custom fields by key; a number is a float, a choice is the `id` of its option |
| `checklists` | `doska.Checklists` | Definition of Ready and of Done |
| `labels` | `string[]` | In alphabetical order, in lower case |
| `blockers_open` | `integer` | How many issues that block this one are not closed |
| `branches` | `string[]` | Git branches linked to the issue |
| `pulls` | `doska.Pull[]` | Linked pull requests, by repository, then the highest number first |
| `status` | `doska.Status` | The same as `e.to` |
| `closed` | `boolean` | That status is `done` or `cancelled` |
| `parent` | `string` | Key of the parent; empty when there is none or it is in another project |
| `subtasks_open` | `integer` | How many subtasks are not closed, those in projects you do not see included |
| `url` | `string` | Address of the issue; empty when the board is started without `PUBLIC_URL` |

#### `doska.Status`

| Field | Type | Meaning |
|---|---|---|
| `key` | `string` | |
| `label` | `string` | The name people see |
| `category` | `string` | `backlog`, `active`, `waiting`, `done` or `cancelled` |

Keys differ between workflows (Settings → Workflows, column Key); a rule for any project looks at `category`.

#### `doska.Checklists`

| Field | Type | Meaning |
|---|---|---|
| `dor` | `doska.Check[]` | Definition of Ready |
| `dod` | `doska.Check[]` | Definition of Done |

#### `doska.Check`

| Field | Type | Meaning |
|---|---|---|
| `text` | `string` | |
| `required` | `boolean` | |
| `done` | `boolean` | |

#### `doska.Pull`

| Field | Type | Meaning |
|---|---|---|
| `number` | `integer` | |
| `title` | `string` | |
| `state` | `"open"\|"merged"\|"closed"` | |
| `tests` | `""\|"running"\|"passed"\|"failed"` | Result of the checks; empty when there are none |
| `branch` | `string` | Empty for a branch of a fork |

## Functions

| Function | Returns | What it does |
|---|---|---|
| `doska.pick(list, what)` | a list | Those of the list that fit. `what` is a value (`"bug"`), a table of fields (`{ done = false }`) or a function that returns true |
| `doska.date_add(date, n, "work")` | a date | The date `n` days later, earlier when `n` is negative |
| `doska.date_diff(from, to, "work")` | a whole number | Days between two dates, negative when the second is earlier. The first day is not counted, the second is |
| `print(...)` | | Shown next to the result of a test. On a working board it goes nowhere |
| `require "lib.text"` | what the file returns | Runs `lib/text.lua` of the package |

An empty or wrong date is an error, so check `e.issue.due ~= ""` first. Lua is 5.5 with `string`, `table`, `math` and `utf8`, without
`io`, `os`, `debug`, `coroutine`, `load`, `package` and `string.dump`.

### Reading other issues

Works only inside a function.

| Function | Gives | When there is nothing |
|---|---|---|
| `doska.issue(key)` | One issue | `nil` |
| `doska.related(issue, kind)` | A list, those not closed first; `kind` is `subtasks`, `blocks`, `blocked_by`, `relates_to`, `duplicates` or `duplicated_by` | An empty list |
| `doska.search(jql, ...)` | A list with `total`: how many match in all | An empty list, `total` is 0 |

- An issue of another project is `nil` or not found. Among related ones it is `{ hidden = true, closed = false }`: check `hidden`
  first.
- Pass values through `?`, one for each; do not join them into the text.
- The board is seen as before this change. Search by text (`~`) is an error.

#### `doska.Found`

| Field | Type | Meaning |
|---|---|---|
| `hidden` | `boolean` | It is in another project: only `closed` is there besides |
| `key` | `string` | |
| `type` | `string` | |
| `title` | `string` | |
| `project` | `string` | |
| `priority` | `string` | `P0` (highest) to `P3` |
| `assignee` | `string` | |
| `due` | `string` | |
| `start_date` | `string` | |
| `sprint` | `string` | |
| `fix_version` | `string` | |
| `estimate?` | `integer` | |
| `estimate_hours?` | `number` | |
| `value?` | `integer` | |
| `labels` | `string[]` | |
| `status` | `doska.Status` | Its status now |
| `closed` | `boolean` | |
| `parent` | `string` | Key; empty when it is in another project |
| `url` | `string` | |

#### `doska.FoundList`

| Field | Type | Meaning |
|---|---|---|
| `total` | `integer` | How many match, also beyond the first 50 |

## Tests

Every `.lua` file in `tests/` describes a made-up board and calls `test` for each case. They have neither `print` nor `require`.

```lua
board {                                  -- optional, before the cases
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

Without `board` the project is `DEMO` with the statuses `to_do`, `in_progress`, `review`, `qa`, `waiting_owner`, `done`,
`cancelled`. An issue is a `task` of priority `P2` with the key `DEMO-1` unless you say otherwise. A case takes the five standard
issue types only. Transitions, rights, DoR and DoD are not checked.

#### `doska.Case`

| Field | Type | Meaning |
|---|---|---|
| `event?` | `string` | `status` when not given |
| `rule?` | `string` | Name of the only check to ask; all of them when not given |
| `issue?` | `doska.CaseIssue\|string` | The key of an issue of the board, or the fields of `doska.Issue`, each one optional; not `status`, `closed` and `url` |
| `from` | `string` | Key of the status before; `""` for a new issue |
| `to` | `string` | Key of the status after |
| `who?` | `string` | `tester` when not given |
| `by?` | `"person"\|"agent"\|"extension"` | `person` when not given |
| `comment?` | `string` | The comment that comes with the change |
| `sprint?` | `string` | The sprint it enters or leaves |
| `why?` | `string` | `removed` when not given |
| `settings?` | `table<string, string\|number\|boolean>` | Values of settings by key |
| `want` | `"pass"\|"warn"\|"refuse"` | The answer expected |
| `text?` | `string` | A part of the text of the warning or refusal |

#### `doska.Board`

| Field | Type | Meaning |
|---|---|---|
| `project?` | `string` | Key of the project |
| `today?` | `string` | Date of the board; the real one when not given |
| `statuses?` | `doska.CaseStatus[]` | The fields of `doska.Status`; `label` may be left out |
| `issues?` | `doska.BoardIssue[]` | The issues a rule can read |

#### `doska.BoardIssue`

| Field | Type | Meaning |
|---|---|---|
| `key` | `string` | |
| `type?` | `string` | |
| `title?` | `string` | |
| `project?` | `string` | The project of the board when not given; an issue of another one is hidden |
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
| `status` | `string` | Key of its status |
| `parent?` | `string` | Key of the parent |
| `blocks?` | `string[]` | Keys of the issues it blocks |
| `relates_to?` | `string[]` | Keys |
| `duplicates?` | `string[]` | Keys |

## The editor

Only a board administrator signed in as a person edits and runs rules on the board. **Run the tests** is `Ctrl+Enter`. **Save**
(`Ctrl+S`) keeps a new version and does not install it: press **Install** in the list of versions. **Try it on an issue** asks the
rule about a real issue and writes nothing; "Save as a test" keeps some of its data (labels, statuses, dates, numbers), so look
through the case. **Latest answers** shows the last 50.

On your computer open the folder of the extension itself: `.luarc.json` and `types/doska.lua` there give completion in the [Lua
Language Server](https://luals.github.io/). After an update of `doska` take a new `types/doska.lua` from `doska ext new`.

## Limits

| What | Limit |
|---|---|
| One call of a rule | 50 ms |
| All rules in one write, a bulk edit included | 250 ms |
| Memory of a call | 16 MB |
| Reads of other issues in one call | 10 |
| Issues in one list | 50 |
| Package, packed and unpacked | 1 MB |
| One `.lua` file | 64 KB |
| Files in a package | 32 |
| Text of a warning or refusal | 500 characters |
| Checks in a package | 100 |
| Values in one list of a check | 100 |
| `print` in one call | 16 KB |
| Errors in a row before the extension turns itself off | 5 |

All writes of the board wait while a function runs, so keep it small.

## Errors

A wrong package is refused at packing and installing with the file, the line and the cause.

A function is broken when it raises an error, runs out of time or memory, or returns something else than an answer. The change
passes, the issue gets a note and the error is listed on the page of the extension. A project may choose "If the rule is broken,
refuse the move". After 5 errors in a row the extension turns itself off and the administrators are told.

`DOSKA_EXTENSIONS=off` starts the board with no extension asked.
