**English** · [Русский](issue-types.ru.md)

# Issue types

A type has a key (stored in issues, used in JQL), a name, a colour, an icon, aliases accepted as input, and a level:
`2` — epic level (no parent, no subtasks under it), `1` — standard, `0` — subtask (no children, its parent is of level 1).
The rules go by the level, never by the key. A type with a standard name is translated in the interface.

| Request | |
|---|---|
| `GET /api/v1/issue-types` | The dictionary in order: `archived`, `projects` whose set has the type (those you see), and for an administrator `issues` |
| `POST /api/v1/issue-types` | `{"key", "name", "level", "color", "icon", "aliases", "pos", "author"}`; only `name` is required. Administrator |
| `PATCH /api/v1/issue-types/{key}` | What is given changes, `archived` too. The level changes only while no issue has the type. Administrator |
| `DELETE /api/v1/issue-types/{key}?author=` | Only a type that no issue has and no project set names. Administrator |
| `GET /api/v1/projects/{key}/issue-types` | `{"types", "default"}` |
| `PUT /api/v1/projects/{key}/issue-types` | `{"types", "default", "author"}`. Administrator of the project |

`icon` is the inside of a 14×14 SVG drawn in white over the colour: `path`, `circle`, `rect`, `line`, `polyline`,
`polygon`, `ellipse` only. Without one the first letter of the name is drawn.

## Types of a project

A project has its own set of types with one default, never an empty one. A new project, like every project at the update,
gets task, bug, story, epic and subtask; a type created later is in no project until it is added. A `PUT` without
`default` keeps the current one and is refused when the new list does not have it.

A project refuses a new issue, a move into it or a change of type with a type outside its set, and names the allowed ones.
Issues that have such a type stay readable and editable. The type settings of the project's fields offer the types of the
set, and import keeps to it. An issue without a project takes any type.

## Archive

An archived type stays on its issues and in search, and no issue can be given it. The default type of a project and the
last type of the standard level are not archived.
