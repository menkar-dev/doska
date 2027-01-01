# Permissions

A project role gives rights in the project. A scheme says which; a new board has one, the default:

| Right | Project owner (`administrator`) | Developer (`developer`) | Contributor (`contributor`) | Reporter (`reporter`) | Viewer (`viewer`) | Assignee | Author |
|---|---|---|---|---|---|---|---|
| `browse`: see issues, watch them | yes | yes | yes | yes | yes | | |
| `create` | yes | yes | yes | yes | | | |
| `edit` | yes | yes | | | | yes | yes |
| `transition` | yes | yes | | | | yes | yes |
| `comment` | yes | yes | yes | yes | | yes | yes |
| `take` a free issue, drop one's own | yes | yes | yes | | | yes | yes |
| `assign` | yes | yes | | | | | |
| `plan`: priority, value, dates, sprint, order, release, project | yes | yes | | | | | |
| `delete` others' comments and files | yes | | | | | | |
| `manage_sprints` | yes | | | | | | |
| `administer` | yes | | | | | | |

"Assignee" and "Author" are added to the role on one's own issues. The author's column needs `create` in the project.
A viewer who is assigned to an issue can edit, move, comment on and drop it.

To let a role edit only its own issues, take `edit` from the role and give it to the author.

## Moving a project to another scheme

Settings → the project → People: pick the scheme, then the roles. The board shows what everyone gains and loses before
saving. To go back, pick the previous scheme and roles.

Editing a scheme, choosing the default one and changing a group apply at once, without this preview.

Over REST, from a signed-in session: `PUT /api/v1/projects/{key}/access/scheme` and `…/access/members`. With
`"dry_run": true` the answer has the changes and a `preview`; send it back as `if_preview`, and the save is refused with
409 if the effect has changed.

## Updating from 0.9.0 or earlier

Rights are only added, and the settings journal lists them.

- A default scheme nobody changed is brought to the table above. A changed one and all others stay.
- Contributor gets its rights only if it had none and no members.
- The role Reporter appears, unless the board has one.

To undo, clear the listed rights in Settings → Permissions. A board from before 0.9.0 also has the unused scheme
**Limited contributor**.
