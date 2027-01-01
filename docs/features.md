**English** · [Русский](features.ru.md)

# What Doska 0.12.0 can do

A task board for a small team and its AI agents. It runs on your own computer, in English, Russian and Kazakh.

| Area | What is there |
|---|---|
| **Issues** | Tasks, bugs, stories, epics and subtasks; assignee, priority, estimate, value, dates, labels |
| | Descriptions and comments in Markdown with tables, `@name` mentions, attachments |
| | Links: blocks, duplicates, relates to; a blocked issue has a red mark |
| | Time tracking: estimated, spent, remaining |
| | Full history: who changed what and when, with the difference of a text as in git |
| **Custom fields** | Text, number, date, person, one or several options, link: made in Settings, on the issue page and in the create form, in queries, sorting, list columns, bulk edit and commands ([fields](fields.md)) |
| | Chosen per project and issue type: what is asked for, shown and required, and in what order |
| **Issue types** | Your own ones with a pictogram, a colour and behaviour of an epic, an issue or a subtask; each project has its set ([issue types](issue-types.md)) |
| **Board** | Columns from the project's workflow, drag and drop, WIP limits, grouping by epic, assignee, priority, type, release, project or a custom field (one option or a person) |
| | Quick filters: only my issues, waiting for me, created by me, recently updated and your own for each project, all in "Filters"; the active ones stand in the query field and are kept in the link |
| | A board per project, or one for all the projects you can see |
| | Columns chosen per project: which statuses are shown and in what order; hidden issues are counted with a link to them |
| **Planning** | Backlog in your own order, sprints with a goal and capacity, releases, roadmap |
| **Reports** | Sprint burndown, velocity, flow, release progress, a dashboard and a status page |
| **Search** | JQL-style queries with suggestions, saved filters; `assignee` and `creator` (`reporter`) for who does it and who created it |
| | Bulk edit, and commands from the keyboard |
| **Workflow** | Statuses and transitions of each project's own, enforced by the server |
| | Simple mode for a project: its own columns, edited by its administrators, free movement; switched back and forth without losing anything |
| | Checklists: what must be ready before work starts and before an issue is closed |
| **Notifications** | Inbox, watching issues, activity feed |
| **Code** | Branches, pull requests and test results from GitHub on the issue page |
| | A hook script for other repositories and for branches not pushed yet |
| **Extensions** | A rule before a status change, written in Lua: lets the move pass, warns or refuses with its own words; a trial API ([extensions](extensions.md)) |
| | An editor of rules on the board: completion, mistakes while you type, tests, versions |
| | `doska ext new`, `test` and `pack` for authors, types for the editor, examples |
| **Import** | CSV with a preview; a Jira export is recognised by itself |

## For AI agents

| What | Why |
|---|---|
| Built-in MCP server and REST API | Agents work on the same issues and by the same rules as people |
| Names from a pool and short-lived tokens | You see which agent did what, and can revoke access |
| Tool sets by role | Tool descriptions take less of the context |
| A short view of an issue for each role, short answers to writes | Fewer tokens for every read and change |
| Launching an agent from an issue | `doska-runner` works on your computer and opens no port to the network |

## Access

- Personal accounts and tokens; everything but a short list of addresses needs a sign-in.
- Roles and permission schemes in each project. A project you have no access to is not shown.
- Rights for the assignee or the author of an issue on that issue only.
- A preview of who gains and loses what when a project changes its scheme or roles.

## Installing and backups

- One Docker Compose command starts it together with Postgres; then you set the owner's password.
- One Go binary, no front-end build. The board's container runs without root and with a read-only file system.
- A daily copy with the attachments, and a script that proves it can be restored.
- The copies can also go to a folder or over SSH, encrypted to your public key.
- A demo project to look around. AGPL-3.0 licence.
- Usage statistics for administrators, off by default: counts by day kept in your own database, nothing sent out.

## Not there yet

- Custom fields on board cards; own priorities and link types.
- GitLab, Bitbucket and other Git servers: only the hook script brings their branches, without pull requests and tests.
- Sign-in with Google, GitHub and the like; a phone app.
- Use on the open internet: the board is meant for your own computer or a closed network.

More: [what's new](../CHANGELOG.md), [setup](setup.md), [launching agents](runner.md).
