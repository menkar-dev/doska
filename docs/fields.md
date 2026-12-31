**English** · [Русский](fields.ru.md)

# Custom fields

An administrator defines extra fields of issues in Settings → Workspace → Fields or over REST. A field is in all projects or in the chosen ones. The values are in the
`fields` object of an issue. The issue page and the create form show the fields. The board, backlog, search, sprints and planning group by a
field of type `select` or `user` that at least one of the chosen projects shows.

```bash
curl -X POST  http://127.0.0.1:8095/api/v1/fields -d '{"name": "Environment", "type": "select", "options": [{"name": "Prod"}]}'
curl -X PATCH http://127.0.0.1:8095/api/v1/issues/TSK-12 -d '{"fields": {"cf_environment": "prod"}}'
```

Add the headers `Authorization` and `Content-Type: application/json`.

In the board the same is done in Settings → Workspace → Fields.

## Types

| `type` | Value | Settings |
|---|---|---|
| `text` | One line, up to 2000 characters | `multiline`: several lines, up to 10,000 characters |
| `number` | A plain decimal number, up to 15 significant digits | `min`, `max` |
| `date` | `YYYY-MM-DD` | |
| `user` | A member of the issue's project: the signature or the display name | |
| `select` | The `id` or the name of an option; stored as the `id` | `options`: `id`, `name`, `color`, `archived` |
| `multiselect` | A list of options | `options` |
| `link` | An address with `http://` or `https://` | |

`null`, `""` or `[]` clears a value.

## Definitions

| Request | What it does |
|---|---|
| `GET /api/v1/fields` | System and custom fields, for everybody who is signed in. `?archived=1` adds archived ones, for administrators |
| `POST /api/v1/fields` | A new field: `name`, `type`, optional `key`, `pos` and the settings of the type |
| `PATCH /api/v1/fields/{key}` | Changes the name, the place or the settings |
| `PUT /api/v1/fields/order` | `{"keys": [...]}`: the order of the fields, in one change |
| `DELETE /api/v1/fields/{key}` | Archives the field: it disappears, its values stay. `PATCH` with `{"archived": false}` brings it back |
| `DELETE /api/v1/fields/{key}?forever=1` | Deletes an archived field for good, with its values in all issues; answers `{"key": …, "issues": n}`. With `&type=…&issues=n` it refuses (409) when the field is of another type or in another number of issues. The history of the issues stays, read by the same people as before |

- Only administrators define fields. The right to edit an issue is enough to fill them in.
- The key starts with `cf_`; without one it is made from the name, Russian letters in Latin ones. The key and the type never change.
- `options` is always the whole list: an option sent without `archived` is active again. An option some issue holds cannot
  be removed, only archived.
- `PATCH` takes an optional `if_seen` (`name`, `options`, `min`, `max`, `multiline`): if one of them was changed since,
  nothing is saved.
- At most 50 fields are in use at a time; archived ones do not count.

## Projects

`projects` of a definition is a list of project keys. `null` is all projects; a new field sent without `projects` is in
all of them, a `PATCH` without it changes nothing, and `if_seen` takes it too. An unknown project is refused. An empty list
also means all for a new field or one that already is in all, and is refused for a field of chosen projects. In answers the
list is left out for a field of all projects and holds only the projects the reader sees. A reader who sees none of them
does not see the field anywhere.

In a project without the field it is nowhere: not on the issue page, the create form, the project's field settings, the
grouping, the columns or the bulk bar; writing it is refused, it is not required, and rules are not given it. The values
stay in the database when a project is taken away or an issue moves, and show again when the project has the field again.
A query may name a field of any project the reader sees, and, as with a hidden field, finds stored values.

History, activity and notifications about the field are hidden from a reader who may not learn of it.

A deleted project leaves the lists. A field whose last project is deleted is in no project (`"projects": []` in the answer)
until projects are chosen again.

## Screens

Which fields an issue shows, asks for and in what order is set per project and issue type. Nothing set: system fields
are on the page and, where the form has them, on the create form; custom fields are on the page only.

The same is done in the board: Settings → Project → Fields, a row per field, for all issue types or for one. A row set
for the chosen scope stands out from an inherited one and can be returned to it. A simple project has no such section.

| REST | What it does |
|---|---|
| `GET /api/v1/field-config?project=&type=` | What holds there: `fields` in order with `on_create`, `on_view`, `required`, `pos`, and what may be changed (`locked`, `creatable`, `requirable`). `source` says where a line comes from; `own` — whether this very scope has lines of its own |
| `PUT /api/v1/field-config?project=&type=` | `{"fields": [{"key", "on_create", "on_view", "required", "pos"}], "author"}` — everything set for the scope; an empty list removes it |

- An empty `project` or `type` means any. For each field the closest line wins: project and type, then project, then
  type, then the line for everything.
- A flag left out stays as it is without this scope; `pos` 0 keeps the default place. Default places are 10, 20, … in the
  order of the page, custom fields from 1010, watchers 9000.
- `title`, `project`, `type` and `status` cannot be hidden or made optional.
- A required field must be on the create form. A new issue without it is refused, and so is an edit that would empty it;
  an issue that never had it is edited as before.
- A custom field that is neither on the page nor on the form is refused on write and left out of answers; its values stay.
- `GET /api/v1/issues/{id}` carries `screen`, the keys of the fields shown, once custom fields or screens exist.
- The board administrator sets the lines for any project; the administrator of a project sets those of that project.
  A project in the simple mode has no screens: no line reaches it.
- A `PUT` also drops the scope's line for an archived field; restored, the field inherits.

## In issues

- `POST` and `PATCH /api/v1/issues`, `POST /api/v1/issues/bulk` and `create_task`, `update_task`, `bulk_update` of MCP take
  the same `fields`; `get_fields` of MCP lists the definitions, the descriptions of the three tools name them, and
  `list_tasks` and `search_tasks` return them when `fields` of the call names `fields`.
  An unknown field or a wrong value is refused with the reason.
- The history has a line for each changed field, and watchers are notified. Values given with a new issue have no lines of
  their own, like its other fields.
- Search finds text fields. `max_text` cuts them as it cuts descriptions, with `truncated`.
- When an issue moves to another project, a `user` field is cleared if its person is not a member there; the history keeps
  the name.
- Import does not fill in custom fields.

## Queries, lists and commands

A custom field is named by its key (`cf_env = prod`) or by its name (`"Environment" = prod`). Names are unique and cannot
be those of system fields or words of the query language, so there is nothing to choose between: a system field, then a
key, then a name. A saved filter stores the key and the chosen option and survives a rename of either. An archived field
is unknown to queries and suggestions; its author still sees a filter that uses it, with the error. A query still finds a
value that the screen hides.

| Type | Operators |
|---|---|
| text, link | `=`, `!=`, `IN`, `NOT IN`, `~`, `!~`, `IS [NOT] EMPTY` (`=` is exact, `~` ignores case) |
| number, date | `=`, `!=`, `IN`, `NOT IN`, `>`, `>=`, `<`, `<=`, `IS [NOT] EMPTY`; dates as in the system fields |
| select, multiselect | `=`, `!=`, `IN`, `NOT IN`, `IS [NOT] EMPTY`, by option name or id; `=` on a multiselect means "has the option" |
| user | the same, with the signature, `me` or `currentUser()` |

`ORDER BY` takes a custom field too: empty values last, a select in the order of its options, a multiselect by its first.

On the search page the fields are in "Columns", off until chosen; the bulk bar sets one field of the selected issues
(`-` clears it). In the command window: `<field> <value>`, `none` clears, several options as `a,b`; a name of several words
goes in quotes, and a system word wins over a field of the same name. Queries of extension rules do not know custom fields.
