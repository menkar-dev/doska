**English** · [Русский](fields.ru.md)

# Custom fields

An administrator defines extra fields of issues over REST. They are the same for all projects. The values are in the
`fields` object of an issue. They are not on the screens and not in JQL yet.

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

- Only administrators define fields. The right to edit an issue is enough to fill them in.
- The key starts with `cf_`. The key and the type never change.
- `options` is always the whole list: an option sent without `archived` is active again. An option some issue holds cannot
  be removed, only archived.
- `PATCH` takes an optional `if_seen` (`name`, `options`, `min`, `max`, `multiline`): if one of them was changed since,
  nothing is saved.
- At most 50 fields are in use at a time; archived ones do not count.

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
- Commands have no word for custom fields, and import does not fill them in.
