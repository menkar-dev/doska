**English** · [Русский](extensions.ru.md)

# Extensions

An extension is a small package of Lua that adds your own rules before a change of an issue: they let it pass, warn, or
refuse it with their own words. The screen, REST, MCP, commands and bulk edit answer the same.

> **Trial API.** This is version 1 of the API, and it is a trial one until Doska 1.0.

A rule sees one issue, the move and the settings of the project, and may read other issues of the same project. It writes nothing and has no files, network or secrets.

## From nothing to a working rule

Without installing anything: Settings → Workspace → Extensions → **New rule**, see [On the board](#on-the-board).
In your own editor:

You need the `doska` program on your computer. With Go 1.25 or newer, from a checkout of the repository:

```bash
go build ./cmd/doska        # doska, or doska.exe on Windows
```

The program appears in the current folder and is not on your `PATH`: run it as `./doska` (`.\doska` in Windows
PowerShell and cmd). The commands below are written for that.

`doska ext` needs no board, no database and no network.

1. **Make a folder.** The name of the folder becomes the id of the extension.

   ```bash
   ./doska ext new my-rule
   ```

2. **Write the rule** in `my-rule/main.lua` and its cases in `my-rule/tests/`. The new folder already has a working
   rule with three cases.

3. **Test it.**

   ```bash
   ./doska ext test my-rule
   ```

   A failed case is named by its file and line, and the exit code is not zero:

   ```text
   tests/rule.lua:8: FAIL closing with an assignee passes: want pass, got warn "Nobody is assigned to DEMO-1"
   FAIL: 1 of 3
   ```

4. **Pack it.** The package is checked as the board checks it, and written to `my-rule-0.1.0.zip` in the current folder
   (`-o FILE.zip` for another name). The same files give the same bytes with the same build of `doska`.

   ```bash
   ./doska ext pack my-rule
   ./doska ext pack -o rule.zip my-rule
   ```

5. **Install it.** A board administrator opens Settings → Workspace → Extensions → **Install from a file**, sees the name, version
   and author, and confirms. Then a project administrator turns it on in the settings of the project, section
   Extensions.

For a new version change `version` in the manifest, pack and upload again. The board keeps the earlier versions and can
go back to one.

Two examples with tests: [examples/extensions](../examples/extensions).

## The folder

| File | In the package | What it is |
|---|---|---|
| `manifest.json` | yes | Who the extension is |
| `main.lua` | yes | Registers the rule |
| other `.lua`, also in one subfolder | yes | Run before `main.lua`, in the order of their names; `require` gives what one returns, see [Functions](#functions) |
| `README.md`, `LICENSE` | yes | For people |
| `tests/` | no | Cases for `doska ext test` |
| `types/`, hidden files, `.zip` files at the top | no | For the editor and your own use |

Any other file is refused. So are links, and two names that differ only in the case of letters.

### manifest.json

```json
{
  "id": "my-rule",
  "name": "My rule",
  "version": "0.1.0",
  "author": "",
  "description": "",
  "api": 1,
  "points": ["validate"]
}
```

| Key | Required | Value |
|---|---|---|
| `id` | yes | 2 to 40 characters: small Latin letters, digits, `-`; does not start with `-` |
| `name` | yes | Shown to people, up to 80 characters |
| `version` | yes | Your own version, up to 30 characters |
| `api` | yes | Version of this API: `1` |
| `points` | no | Where the board asks the extension: `validate`, `rule.status`, or both. Without the key it is `rule.status` |
| `author` | no | Up to 80 characters |
| `description` | no | Up to 300 characters |

Any other key is refused, and so is an unknown point or version of the API.

## Settings

A setting is a value that differs between projects: a limit, the key of a status, a choice.

```json
"settings": [
  { "key": "max_points", "title": { "en": "Largest estimate", "ru": "Наибольшая оценка" },
    "type": "number", "default": 8, "required": true },
  { "key": "mode", "title": "Over the limit", "type": "choice", "options": ["warn", "refuse"], "default": "warn" }
]
```

| Key | Required | Value |
|---|---|---|
| `key` | yes | 1 to 40 characters: small Latin letters, digits, `_`; starts with a letter |
| `title` | yes | A text, or texts by language (`en`, `ru`) with `en` among them; up to 80 characters |
| `type` | yes | `text`, `number`, `boolean` (yes or no) or `choice` |
| `options` | for `choice` only | 1 to 32 different texts, shown as written |
| `default` | no | A value of the type. A `boolean` without one is `false` |
| `required` | no | The extension cannot be turned on in a project while this setting has no value |

A manifest holds up to 16 settings. An unknown key or type, and a default of another type, are refused at packing and
at installing.

A function reads them from `doska.settings`, a table names them as `"@settings.key"`:

```lua
doska.validate "size" {
  event = "status",
  to = "in_progress",
  run = function(e)
    local max = doska.settings.max_points
    if (e.issue.estimate or 0) > max then
      local answer = doska.settings.mode == "refuse" and doska.refuse or doska.warn
      return answer("The estimate is over " .. max)
    end
  end,
}
```

A `text` setting is a `string` (up to 500 characters), `number` a number (a whole one is an integer), `boolean` a
`boolean`, `choice` one of its options. A setting without a value is `nil`, and so is a misspelled name.

A project administrator fills them in on the settings of the project, section Extensions, where the extension is turned
on. Over REST, `PUT /api/v1/projects/{key}/extensions/{id}` takes `"settings": {"max_points": 5}` with `on` and
`strict`: only what is sent changes (without `on` the extension stays on or off as it was), and `null` or `""` goes back to the default. As with turning on, this is for a
person with the right to administer the project, not for an agent or the shared token.

The values are kept per project, also while the extension is off. After a new version, or a return to an earlier one, a
value that still fits its setting is used and any other gives way to the default. When a required setting is left without a
value and has no default (a new one, or one whose value no longer fits), the rule is not asked until it is filled in:
the change is treated as with a broken rule, so moves pass unchecked, or are refused where the project refuses on a
broken rule. No error is counted. The update dialog and the list of extensions name such projects.

The package is also loaded at installing with the defaults only, so in code outside the rule function a required
setting without a default is `nil`.

**Settings are not for secrets.** The values are shown on the page and written to the history of the project. Version 1
has no place for tokens or passwords.

## The rule

A rule is a check with a name and a table: when it is asked, what it asks for, and what it says when that is not there.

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

The table is read when the package is installed. The board then answers from it by itself: no script runs, so such a
check costs next to nothing, and the settings of the project show it in words.

A package has any number of checks. The name is yours: small Latin letters, digits, `-` and `_`, up to 40 characters,
unlike the others in the package. A name with a dot is refused: those belong to the board. In refusals and warnings the
check is named `extension/check`, over REST in `rules`, over MCP in `structuredContent.rules`.

A mistake in a table (an unknown word, a value of another type, a setting that is not in the manifest) is refused at
packing with the line and the nearest right word.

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

Exactly one of `need`, `stop` and `run` is written. A list means any of its values, and every word that is there must
fit. A word that is left out is not looked at.

#### `doska.StatusIs`

| Word | Type | Meaning |
|---|---|---|
| `category` | `string\|string[]` | `backlog`, `active`, `waiting`, `done`, `cancelled` |

A new issue, and one from another project, comes from the category `backlog` and from no key.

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

### Values of settings

`"@settings.key"` stands for the value the project has, in `from`, `to`, `type`, `priority`, `label`, `assignee` and
`answer`. Do not write `to = doska.settings.status`: the table is read once, with the default. An empty setting fits
nothing in a filter; in `need` or `answer` the check counts as broken until it is filled in.

### Text

`say` may name in braces `{issue}`, `{title}`, `{from}`, `{to}`, `{who}`, `{assignee}`, `{sprint}`, `{items}` (of the
checklist that are not ticked), `{pull}` (the pull requests whose tests do not fit), `{subtasks}` (how many are open) and
`{settings.key}`. What is empty shows as a dash.

### A function

When words are not enough, `run` answers in place of `need`. The filters of the table still decide whether it is asked,
so a change that is not its business does not start the script.

```lua
doska.validate "one_reviewer" {
  event = "status",
  to = "review",
  run = function(e)
    local n = 0
    for _, l in ipairs(e.issue.labels) do
      if l:find("^review%-") then n = n + 1 end
    end
    if n ~= 1 then
      return doska.warn("There must be one label review-NAME, there are " .. n)
    end
  end,
}
```

A function cannot change the issue. Tables and functions live in one package side by side.

### Reading other issues

A function of a check may ask the board about the neighbours of the issue. A table without `run` reads none of them.

| Function | Gives | When there is nothing |
|---|---|---|
| `doska.issue(key)` | One issue | `nil` |
| `doska.related(issue, kind)` | A list; `kind` is `subtasks`, `blocks`, `blocked_by`, `relates_to`, `duplicates` or `duplicated_by` | An empty list |
| `doska.search(jql, ...)` | A list with `total`: how many match in all | An empty list, `total` is 0 |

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

doska.validate "subtasks_first" {
  event = "status",
  to = { category = "done" },
  run = function(e)
    local open = 0
    for _, i in ipairs(doska.related(e.issue, "subtasks")) do
      if not i.closed then
        if i.priority == "P0" then return doska.refuse("Close " .. i.key .. " first") end
        open = open + 1
      end
    end
    if open > 0 then return doska.warn("Subtasks not closed: " .. open) end
  end,
}
```

- **Only the project of the issue is seen.** An issue of another project is `nil` for `issue` and is not found by
  `search`. Among the related ones it is `{ hidden = true, closed = false }` and nothing else: check `hidden` before you
  name it.
- **Values go in place of `?`,** one for each: do not join them into the text. A value is never a word of JQL: `"me"` is
  a name.
- A list has at most 50 issues. `related` puts those not closed first; `search` goes by age unless there is an `ORDER BY`.
- The board is seen as it was before this change. In a bulk edit every issue sees the ones changed before it.
- A search by text (`~`) is an error. So are an unknown status, a wrong kind and more than 10 reads in one call; the
  last one cannot be caught by `pcall`.
- `currentUser()` is the one who makes the change; in a trial it is you.
- Reads count in the 50 ms of the call; one that is running at the limit may take it to about 100 ms. Measured in a project of 5000 issues: `issue` and an empty `related` take
  about 0.2 ms, `related` with 40 issues 2 ms, a `search` that finds a few 3 to 4 ms, one that fits every issue 11 ms.
- A bulk edit has 250 ms for all its issues together: with one `search` in each that was enough for about 70 of 100.
- They work inside a function, not while the file loads.

### The earlier form

```lua
doska.rule.status(function(e)
  if e.to.key == "qa" and #e.issue.pulls == 0 then
    return doska.warn("There is no pull request")
  end
end)
```

A package with the point `rule.status` works as before. It has one such function, asked at every change of status. New
rules are better written with `doska.validate`: this form has no name and starts the script each time.

### When it is asked

| Event | When |
|---|---|
| `create` | An issue is created, or comes from another project. `to` is the status asked for: an issue created in a sprint may start in the queue status |
| `status` | The status changes. A new issue is asked about only when it is created outside the backlog |
| `sprint.enter` | It is put into a sprint, also at its creation |
| `sprint.leave` | It is taken out of a sprint that is not over; `why` says where to |

The screen, REST, MCP, a bulk edit and a command ask the same way. One change may be several events: an issue sent to the
backlog leaves its sprint and changes its status. All checks of all events are asked. A move that goes through the queue
status is two changes of status. A refusal goes before the warnings, and the warnings make one question.

A workflow may have no queue status for sprints. Then a sprint takes an issue as it is: the issue waits for its start in
the backlog status, inside the sprint, and only `sprint.enter` is asked at that moment.

An issue that comes from another project is asked about as a new one: from the backlog (`from.key` is `""`) to the status
it ends in; if that is the backlog, `status` is not asked. The project it leaves is asked too: about its sprint, and about
the status when its category changes on the way.

In a project in the simple mode the rules of extensions sleep, all of them; they wake up when it goes back to the full
mode. The settings of such a project name them. Only a person who administers the project may switch it to the simple mode
while it has extensions on.

### Where nothing is asked

Neither extensions nor DoR and DoD are asked here:

| Change | Why |
|---|---|
| Import | It copies what has already happened elsewhere. Only a person who administers the board may run it |
| Change of a workflow, its columns or the mode of a project | The issues did not move, their statuses were renamed. One issue must not hold the whole change |
| Completing or deleting a sprint | An unfinished issue goes back to the backlog, or keeps its status. One issue must not hold the sprint of all projects. Deleting a sprint does the same with the issues of archived projects: there is no sprint left to keep them in |
| Undo of a move (`POST /issues/undo-move`) | It only puts back what was there up to ten minutes ago, read from the history; it does not reopen a closed issue |

### Rules of the board itself

A refusal or a warning of a rule of the standard process names it, over REST in `rules` (for a bulk edit in each of
`failures`), over MCP in `structuredContent.rules`. The names do not change:

| Name | What it holds |
|---|---|
| `create.status.backlog` | A new issue is created in the backlog |
| `start.dor` | DoR when work starts |
| `close.dod` | DoD when an issue is closed |
| `move.graph` | The move is in the workflow |
| `sprint.enter.no_backlog` | An issue in a sprint is not in the backlog, unless the workflow has no queue status |
| `sprint.leave.finished` | Finished work stays in the running sprint |
| `sprint.leave.status` | Started work leaves a sprint for the backlog |
| `sprint.postpone.status` | Started work is not put off to the next sprint; an issue put there earlier may be started and stays there |

A new sprint takes the issues that waited for it with their warnings confirmed; a refusal leaves an issue out.

### Answers

| Return | What happens |
|---|---|
| nothing (`nil`) | The move passes |
| `doska.warn(text)` | The person confirms the move; over REST the answer is 409 `err.rules.warn`, and the agent repeats it with `ack_warnings` |
| `doska.refuse(text)` | The move is not made; over REST the answer is 400 `err.ext.refused` |

Anything else is an error of the rule. The text is shown as plain text, up to 500 characters.

### What the rule gets

`?` marks a field that may be `nil`.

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
| `due` | `string` | `YYYY-MM-DD` |
| `start_date` | `string` | `YYYY-MM-DD` |
| `sprint` | `string` | Name of the sprint |
| `fix_version` | `string` | Name of the release |
| `estimate?` | `integer` | Story points |
| `estimate_hours?` | `number` | Estimate in hours |
| `value?` | `integer` | Value |
| `fields` | `table<string, any>` | Custom fields by key |
| `checklists` | `doska.Checklists` | Definition of Ready and of Done |
| `labels` | `string[]` | In alphabetical order |
| `blockers_open` | `integer` | How many issues that block this one are not closed |
| `branches` | `string[]` | Git branches linked to the issue |
| `pulls` | `doska.Pull[]` | Pull requests linked to the issue |
| `status` | `doska.Status` | The same as `e.to` |
| `closed` | `boolean` | That status is `done` or `cancelled` |
| `parent` | `string` | Key of the parent; empty when there is none or it is in another project |
| `subtasks_open` | `integer` | How many subtasks are not closed, those in projects you do not see included |
| `url` | `string` | Address of the issue; empty when the board is started without `PUBLIC_URL` |

- `pulls` go by the name of the repository, then the highest number first. `branches` go by the name of the
  repository, then the last updated first. With more than one repository `pulls[1]` is not the newest: look for what you
  need by `number`.
- `labels` are in lower case: compare with `"bug"`, not `"Bug"`.
- `fields` holds the [custom fields](fields.md) that are filled in (the checklists are in `checklists`). A number there is a
  float: `4` prints as `4.0`. A choice comes as the `id` of its option, a person as the signature.
  The value of an archived field is still there.
- Dates are texts of one form, so `e.issue.due < e.today` tells that the day has passed (an empty `due` is less than any).

#### `doska.Found`

What `doska.issue`, `doska.related` and `doska.search` give. It has no description, custom fields, checklists or git facts.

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

The field of the list that `doska.search` gives.

| Field | Type | Meaning |
|---|---|---|
| `total` | `integer` | How many match, also beyond the first 50 |

#### `doska.Status`

| Field | Type | Meaning |
|---|---|---|
| `key` | `string` | |
| `label` | `string` | The name people see |
| `category` | `string` | `backlog`, `active`, `waiting`, `done` or `cancelled` |

Keys of statuses differ between workflows; a rule that should work anywhere looks at `category`. The keys of your own
workflow are in Settings → Workflows, column Key, and in `GET /api/v1/projects/{key}/workflow` of your board.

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

### Functions

| Function | Returns | What it does |
|---|---|---|
| `doska.pick(list, what)` | a list | Those of the list that fit. `what` is a value (`"bug"`), a table of fields (`{ done = false }`) or a function that returns true |
| `doska.date_add(date, n, "work")` | a date | The date `n` days later, earlier when `n` is negative |
| `doska.date_diff(from, to, "work")` | a whole number | Days between two dates, negative when the second is earlier. The first day is not counted, the second is |
| `print(...)` | | Shown next to the result of a test. On a working board it goes nowhere |
| `require "lib.text"` | what the file returns | Runs `lib/text.lua` of the package |

```lua
local open = doska.pick(e.issue.checklists.dod, { required = true, done = false })
if #open > 0 then
  return doska.refuse("Not done yet: " .. open[1].text)
end
```

- `pick` always returns a list, an empty one when nothing fits: `#doska.pick(e.issue.labels, "bug") > 0` asks whether the
  label is there. A table compares plain values only; look deeper with a function.
- Dates are texts, `YYYY-MM-DD`, at most 3660 days apart. An empty or wrong one is an error, so look at
  `e.issue.due ~= ""` first.
- With `"work"` Saturdays and Sundays are not counted; the board knows no holidays. Leave it out for all days.

**`require`.** A dot in the name is a folder: `lib.text` is `lib/text.lua`. It gives only files of the package.

```lua
-- lib/text.lua
local text = {}
function text.name(issue) return issue.key .. " " .. issue.title end
return text
```

```lua
-- main.lua
local text = require "lib.text"
```

Every file runs once in a call, in the order of the names, or earlier when another one requires it. A file that returns
nothing gives `true`. Files that wait for each other in a circle, and a file that is not there, are errors that name
them. Sharing through globals works as before.

**Names are checked.** `doska.pik` is refused at packing, in the editor and at installing, with its line and the nearest
right name. A name your own files set as `doska.name = …` or `function doska.name()` is fine; one set
through another variable or `rawset` is not seen. So is a package installed earlier: it goes on working.

### Lua

Lua 5.5. There are the basic functions, `string`, `table`, `math` and `utf8`. There is no `io`, `os`, `debug`,
`coroutine`, `load`, `package`, and no `string.dump`.

### Debugging

Put `print("estimate", e.issue.estimate)` into the rule and run the tests: the text is under the case, in the editor and
in `./doska ext test`. A table prints as its address: print a field, or join a list with
`table.concat(e.issue.labels, ",")`. What one call prints is kept up to 16 KB, then cut with `…`. A file under `tests/`
has neither `print` nor `require`.

## Tests

Every `.lua` file in `tests/` describes a made-up board and calls `test` once for a case. Each file stands alone.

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

Without `board` the project is `DEMO` and the statuses are those of the standard workflow of a new board: `to_do`,
`in_progress`, `review`, `qa`, `waiting_owner`, `done`, `cancelled`.

`settings` gives values of settings for the case; the others have their defaults, as in a project where nothing is
filled in. A name that is not in the manifest and a value of another type are errors.

```lua
test("a project may allow more", {
  settings = { max_points = 13 },
  issue = { estimate = 13 },
  from = "to_do",
  to = "in_progress",
  want = "pass",
})
```

`issue` holds only what matters to the case, with the field names above; a misspelled name is an error. What is left out
is empty. Without a word, an issue is a `task` of priority `P2` with the key `DEMO-1`, and a pull request is `open`.

The board gives a new issue (`from = ""`) no `key`, `checklists`, `branches`, `pulls` or `subtasks_open`, so a case with
`from = ""` may not set them. The board starts a new issue only in the backlog status, here To Do, or in the queue if the
workflow has one.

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

```lua
board {
  issues = {
    { key = "DEMO-1", status = "in_progress" },
    { key = "DEMO-2", status = "review", parent = "DEMO-1", priority = "P0" },
  },
}

test("a subtask is open", {
  issue = "DEMO-1",                      -- or a table, as before
  from = "in_progress",
  to = "done",
  want = "refuse",
  text = "DEMO-2",
})
```

A search on a made-up board knows `status`, `statusCategory`, `type`, `priority`, `assignee`, `label`, `sprint`,
`fixVersion`, `project`, `key`, `parent`, `estimate`, `due` and `start`; the list keeps the order of `issues`. Another
field is an error.

`doska ext pack` and `check` on your computer have no board and take the five standard issue types only; the editor on
the board also takes the types added there. A case takes the five standard issue types only. A rule may name a type added on the board, but a case cannot give
it to its issue, and a case made from a trial on such an issue is refused.

A case is one event. When several checks answer, a refusal goes before the warnings; texts of the same answer are joined.

The runner uses the engine, the limits and the reading of packages of the board. It does not check the workflow's
transitions, rights, DoR or DoD: only your rule.

## Editor

### On the board

The page of an extension shows its files. Only a board administrator signed in as a person edits, checks and runs them;
an agent and the shared token never do. Whoever may open the settings of a project, a person or an agent, and the shared
token read the version in use. What is saved and not installed is seen only by those who edit. On a phone the code is
read only.

- `Ctrl+Space` completes the API, the keys of tables, your settings, statuses and labels. `Ctrl+F` searches. `Tab`
  indents; `Esc`, then `Tab` leaves the editor.
- A mistake is underlined while you type, with the text `doska ext pack` would give.
- **Run the tests** (`Ctrl+Enter`) runs `tests/` as `doska ext test` does, one run at a time for a person, at most
  5 seconds. A package has at most 500 cases, `blockers_open` is at most 1000.
- **Save** (`Ctrl+S`) keeps a new version with the next free number and installs nothing: projects go on with the version
  in use until you press "Install" in the list of versions. Any earlier version can be put back there.
- "Compare with" shows what has changed since another version.

**Try it on an issue** asks the rule in the editor about a real issue: name the issue, the statuses and, if it matters,
who moves it. You see the answer, the time, what `print` wrote and all the rule got. Nothing is written, counted or
sent, the issue is read with your rights, and the moves of others do not wait. Both the status rule and `doska.validate`
are asked, at `status` and, for a new issue, at `create`; `sprint.enter` and `sprint.leave` are for the tests.
The neighbours of the issue are read from the board, but the test does not get them: describe them in `board`. "Save as a test" adds the same case to
`tests/`: names, titles and other texts are replaced, while types, labels, statuses, dates and numbers stay, with the
keys of your fields, the names of your statuses and the numbers of pull requests. Look through it before you save the
version.

**Latest answers** lists the last 50 of the extension: who moved which issue, what the rule answered and in what time.
Neither the texts of issues nor the words of the rule are kept. "Try again" repeats one as a trial, a failed one too, on
the issue as it is now. An answer that cannot be written down is lost and never holds a move. Several checks of one
extension asked at once make one line, with the hardest answer. A rule
that was not asked is not here: a required setting is empty, or no time was left for it.

The tests are kept with a version saved here. A package made by `doska ext pack` has none.

Over REST, with the same rights: `POST /extensions/check` and `POST /extensions/test` take `{"files": [{"name", "text"}]}`,
`POST /extensions/trial` takes also `issue`, `to` and, if needed, `from`, `who` or `"new": true`,
`POST /extensions/{id}/versions` saves the same files (`"new": true` for the first version), `GET
/extensions/{id}/versions/{seq}` returns them, `GET /extension-api` describes the API.

### On your computer

`doska ext new` writes `types/doska.lua` and `.luarc.json`. Open the folder of the extension itself in the editor, not
the folder above it, or `.luarc.json` is not read. It names Lua 5.4 for the editor because not every version of the
server knows 5.5; the board runs 5.5. With
[Lua Language Server](https://luals.github.io/) (in VS Code, the extension "Lua" by sumneko) names of the API are
completed and a misspelled field is marked. After an update of `doska`, take the new `types/doska.lua` from a folder
made by `doska ext new`.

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

All writes of the board wait while a function runs, so keep it small. The limits of time and memory are for functions:
a table has none to reach.

## Errors

**At packing and installing** the package is refused with a text that names the cause: the file that is not allowed, the
manifest key that is missing, wrong or unknown, the version of the API the board does not speak, the line of the script
that does not load, a name `doska.*` the API does not have, a package that registers no rule. The board also refuses a version number that is already installed
with other content.

**While working**, a function is broken when it raises an error, runs out of time or memory, or returns something else than
an answer. By default the move passes, the issue gets a note and the error is listed on the page of the extension. A
project may choose "If the rule is broken, refuse the move". After 5 errors in a row the extension turns itself off and
the administrators are told. Start the board with `DOSKA_EXTENSIONS=off` to ask no rule at all.

In `doska ext test` a broken rule fails the case and shows the reason.

## What a version promises

`"api": 1` in the manifest names the version of everything on this page.

- Inside a version things are only added: fields, functions, points. A rule written for it goes on working.
- Settings were added to version 1 this way: a package without them behaves as before. A board that has no settings yet
  refuses a package with them and names the unknown key `settings`. So does a board without `doska.validate`: it refuses
  the unknown point `validate`.
- `issue`, `related`, `search`, `pick`, `date_add`, `date_diff`, `print` and `require` were added to version 1 too. A board that is older than them
  installs the package, and the rule breaks where it calls them.
- The board refuses a package of a version it does not know, and says which one it speaks.
- Until Doska 1.0 the API is a trial one: it may still change, and the release notes will say how.
