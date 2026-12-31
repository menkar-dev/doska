**English** · [Русский](issue-types.ru.md)

# Issue types

A type has a key (stored in issues, used in JQL), a name, a colour, an icon, aliases accepted as input, and a level:
`2` — epic level (no parent, no subtasks under it), `1` — standard, `0` — subtask (no children, its parent is of level 1).
The rules go by the level, never by the key. A type with a standard name is translated in the interface.

| Request | |
|---|---|
| `GET /api/v1/issue-types` | The dictionary in order |
| `POST /api/v1/issue-types` | `{"key", "name", "level", "color", "icon", "aliases", "pos", "author"}`; only `name` is required. Administrator |
| `PATCH /api/v1/issue-types/{key}` | What is given changes. The level changes only while no issue has the type. Administrator |
| `DELETE /api/v1/issue-types/{key}?author=` | Only a type that no issue has and no project set names. Administrator |
| `GET /api/v1/projects/{key}/issue-types` | `{"types", "default"}`; no types means all of them |
| `PUT /api/v1/projects/{key}/issue-types` | `{"types", "default", "author"}`. Administrator of the project |

`icon` is the inside of a 14×14 SVG drawn in white over the colour: `path`, `circle`, `rect`, `line`, `polyline`,
`polygon`, `ellipse` only. Without one the first letter of the name is drawn.

A project with a narrowed set refuses a new issue, or a change of type or project, with a type outside it. Issues it
already has stay readable and editable.
