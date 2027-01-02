**English** · [Русский](CHANGELOG.ru.md)

# Release notes

## Unreleased

- Texts of issues and comments know nested lists, checkboxes, *italic*, ~~struck~~ and quotes of several lines; a numbered
  list keeps its numbers.
- The Jira import turns tables into Markdown tables.
- The sign-in page, the second step and the error page shown before sign-in have the header of the board.
- A person or an agent who does not see every project now opens a running or closed sprint with its burndown: the
  page, the report, REST and `get_sprint` answered with an internal error.
- A "@name" in code inside a quote no longer notifies anyone; one after a lone backtick does.
- The query field tells fields, operators, keywords, values and functions apart by colour and underlines the place of a
  mistake.

## 0.12.0 - 31 December 2026

Your own fields and issue types.

**If you already run the board**

- **Make a backup before the update and keep the old image.** No earlier version starts on the updated database. To go
  back, restore the copy and start the old image.
- If an issue or a link has a type, priority or link kind the board does not know, the update stops, names the rows and says
  how to correct them.

**Fields and types**

- Custom fields: text, number, date, person, options, link; for all projects or for chosen ones.
- Each project sets which fields an issue shows, asks for and requires, for all types or for one.
- Queries, sorting, grouping, bulk edit, commands and the history know custom fields. A saved filter survives a rename.
- An archived field can be deleted for good with its values.
- Your own issue types with a pictogram, a colour and the behaviour of an epic, an issue or a subtask. A project gets a new
  type once it is added there.
- Import keeps to the types of the project.

**Issues**

- The history shows what changed in a text, as in git.
- An issue says how many times it was carried over between sprints.

**Fixes**

- An empty column opened by hand stays open after a reload.
- Long names no longer run out of their boxes.
- The roadmap and simple cards fit a phone.

**API and agents**

- New: `/api/v1/fields`, `/api/v1/field-config`, `/api/v1/issue-types`, `/api/v1/projects/{key}/issue-types`, and `fields`
  in an issue.
- `list_tasks` and `search_tasks` return custom fields with `fields: ["fields"]`.

## 0.11.0 - 31 December 2026, issued again

Replaces 0.11.0 of 30 December under the same number. The first issue is `grinevr/doska:0.11.0-20261230`.

**If you already run the board**

- **Make a backup before the update and keep the old image**, also with 0.11.0 of 30 December. No earlier version starts on
  the updated database. To go back, restore the copy and start the old image (`0.11.0-20261230` or 0.10.1).
- Run `docker compose pull`: Docker keeps the image it already has.

**Screens**

- All sections are in the top bar.
- The query, the filters, the grouping and the card size S, M or L are above the board. New quick filter "Waiting for me".
- Grouping works the same on the board, in the backlog, search, sprints and planning; `Z` folds all groups.
- Cards are quieter: colour marks only P0, P1, an overdue date and a blocker.
- An empty column is a narrow strip.
- An issue shows all its fields at once; the form of a new one shows six.

**Sprints**

- Issues are dragged into a sprint or the backlog, one or all ticked ones, with one Undo.
- Planning has an optional strip of sprints to drop issues on.
- A new board starts with a shorter "Standard" process. Boards that already work keep theirs.
- A process may do without a queue status.

**Rules in Lua (trial)**

- A rule lets a change pass, warns or refuses, the same on the screen, over REST, MCP, commands and bulk edit.
- Rules are written, tried on a real issue and tested on the board, or in your own editor with `doska ext new`, `test` and
  `pack`.
- A rule that breaks lets the change pass; five failures in a row turn it off. `DOSKA_EXTENSIONS=off` starts the board
  without rules.
- The API may change until 1.0. Everything is in [docs/extensions.md](docs/extensions.md).

**Behaviour changes, REST and MCP too**

- A started issue sent to the backlog goes through To Do and leaves its sprint; it needs the right to change status.
- Finished work stays in the running sprint.
- Where the process has a queue, a status alone does not put an issue of a sprint into the backlog: take it out of the
  sprint.
- An issue that changes project is checked by DoR and DoD of the new project.
- Only a person who administers the project can weaken DoR and DoD.
- Completing a sprint leaves the unfinished issues of archived projects in it and lists them in `archived_kept`.
- `undo` in `POST /sprints/{id}/plan` is refused: use `POST /issues/undo-move`. Bulk takes `if_updated_at`,
  `/issues/{id}/move` takes `then`.
- `updated_at` does not change when only the next sprint is planned.
- A status name in JQL finds only issues whose own process uses that name. Save old filters by such a name again.
- Refusals name the rule of the process: `rules` over REST, `structuredContent` over MCP.

**Operation**, all off until you turn it on

- Usage statistics: daily counters kept in your database.
- A [second step at sign-in](docs/setup.md#second-step-at-sign-in) with an authenticator app.
- A [second place for the copies](docs/setup.md#a-second-place-for-the-copies), encrypted.

## 0.10.1 - 30 December 2026

- On the full board "+" is only in the backlog and To Do. The form still offers every status.

## 0.10.0 - 30 December 2026

**If you already run the board**

- Make a backup before the update and keep the old image: 0.9.0 does not start on the updated database.
- `assignee=agents` and `agents()` now mean accounts of agents and names without an account. Before it was everybody but
  the owner.
- A display name has at most 80 characters and no control characters.
- The role Reporter is added. A default permission scheme nobody changed is brought to the
  [standard one](docs/setup.md#permissions); changed and other schemes stay. Rights are only added: assignees, viewers
  included, and authors can now work on their own issues.
- Contributor gets its rights in the default scheme only if it had none and no members.
- The settings journal lists the added rights. To undo, clear them in Settings → Roles & permissions.

**What is new**

- The license is AGPL-3.0. 0.9.0 stays under MIT.
- Simple mode: a project with its own columns, free movement and up to eight columns (`SIMPLE_MAX_COLUMNS`). Switching back
  and forth loses nothing; from a process that restricts transitions only a global administrator can switch.
- In a simple project cards are added and ordered by hand in any column, and open over the board.
- A project chooses which statuses its board shows and in what order; hidden issues are counted.
- Display names of people and agents.
- Search by `creator` (or `reporter`), quick filter "Created by me".
- A permission scheme can give rights to the author of an issue (`@author`).

**API and agents**

- `mode` in `POST /api/v1/projects` and in `create_project`; without it a project is full. `PUT /api/v1/projects/{key}/mode`,
  `set_project_mode`.
- `POST /api/v1/projects/{key}/columns`, `PATCH` and `DELETE /api/v1/projects/{key}/columns/{status}` (`?to=` takes the
  cards).
- `columns` in `GET` and `PUT /api/v1/projects/{key}/board`; `null` or `[]` resets.
- `POST /api/v1/issues/{id}/move` and `move_in_backlog` also order a column of a simple project.
- `name` of a person and `display_name` of an agent in `POST /api/v1/users`.

## 0.9.0 - 30 December 2026

The first public release.

- Board, backlog, sprints, releases, roadmap, reports, in English and Russian.
- A workflow per project: statuses, transitions, WIP limits, checklists.
- JQL-style search, saved and quick filters.
- Markdown, attachments, links between issues, work logs.
- Branches, pull requests and test results from GitHub in an issue.
- Import from CSV and Jira.
- An MCP server and a REST API, short-lived tokens and tool sets for agents.
- `doska-runner` launches an agent on your computer from an issue.
- Personal accounts, roles and permission schemes per project.
- Daily backups with attachments and a restore check.

### If you already run the board

1. Make a backup and keep the old image: an older version does not start on an upgraded database.
2. Set the owner's password before the update. Without it nobody can sign in.
3. Everyone signs in again once.
4. Give agents a pool role and set `TASKBOARD_ISSUE_SECRET`. The shared token still works; turn it off when no agent uses
   it.
5. Rights stay as they were. Move a project to the ready permission scheme yourself, after the preview.
6. SQLite is gone. A board in `taskboard.db` has to be moved to Postgres with the version tagged `sqlite-last` first.
7. The default time zone is UTC. To keep yours, set `TZ` in `.env`.
8. The REST addresses of the Git settings have changed: `/api/v1/projects/{key}/git/repos`, and `/api/v1/git/servers/{server}/token` for the token.

Details: [updating](docs/setup.md#update).

### Known limits

- Do not expose the board to the internet yet.
- Pull requests and tests are read from GitHub only. The hook script was not tried on macOS.
- Import does not carry attachments, work logs, change history and custom fields.
