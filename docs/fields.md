**English** · [Русский](fields.ru.md)

# Custom fields

An administrator defines extra fields of issues over REST. They are the same for all projects. The values are in the
`fields` object of an issue. The issue page does not show them yet.

```bash
curl -X POST  http://127.0.0.1:8095/api/v1/fields -d '{"name": "Environment", "type": "select", "options": [{"name": "Prod"}]}'
curl -X PATCH http://127.0.0.1:8095/api/v1/issues/TSK-12 -d '{"fields": {"cf_environment": "prod"}}'
```

Add the headers `Authorization` and `Content-Type: application/json`.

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
| `DELETE /api/v1/fields/{key}` | Archives the field: it disappears, its values stay. `PATCH` with `{"archived": false}` brings it back |

- Only administrators define fields. The right to edit an issue is enough to fill them in.
- The key starts with `cf_`. The key and the type never change.
- `options` is always the whole list: an option sent without `archived` is active again. An option some issue holds cannot
  be removed, only archived.
- At most 50 fields are in use at a time; archived ones do not count.

## In issues

- `POST` and `PATCH /api/v1/issues`, `POST /api/v1/issues/bulk` and `create_task`, `update_task`, `bulk_update` of MCP take
  the same `fields`; `get_fields` of MCP lists the definitions. An unknown field or a wrong value is refused with the reason.
- The history has a line for each changed field, and watchers are notified. Values given with a new issue have no lines of
  their own, like its other fields.
- Search finds text fields. `max_text` cuts them as it cuts descriptions, with `truncated`.
- When an issue moves to another project, a `user` field is cleared if its person is not a member there; the history keeps
  the name.
- Commands have no word for custom fields, and import does not fill them in.

## Queries, lists and commands

A custom field is named by its key (`cf_env = prod`) or by its name (`"Environment" = prod`). Names are unique and cannot
be those of system fields or words of the query language, so there is nothing to choose between: a system field, then a
key, then a name. A saved filter stores the key and survives a rename. An archived field is unknown to queries and
suggestions.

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
