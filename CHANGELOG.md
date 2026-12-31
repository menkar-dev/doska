**English** · [Русский](CHANGELOG.ru.md)

# Release notes

## Unreleased

- Issue types are data: an administrator adds, renames, recolours, archives and removes them over the API
  (`/api/v1/issue-types`). The hierarchy goes by the level of a type (epic, standard, subtask), so a second type of the
  epic level behaves like an epic everywhere. The error texts about the hierarchy name the types.
- Every project has its own set of issue types with one default (`/api/v1/projects/{key}/issue-types`). The update and a
  new project give it task, bug, story, epic and subtask; a type created later is in a project only once it is added
  there. A type taken away stays on its issues, which are edited as before; no issue can be given it in that project.
  Import keeps to the set: a type chosen for a column that the project does not have is refused, one guessed from the
  file falls back to a type of the set.
- Settings → Workspace → Issue types: an administrator adds, renames, orders, archives and restores types, picks an icon from
  24 ready pictograms, a colour, the behaviour and the projects. Settings → Project → Issue types: the types of the project and
  its default. A type takes only a ready pictogram (its key over the API), not SVG of your own; `PUT /api/v1/issue-types/order`
  orders the types.
- Import reads "User Story" and "Issue" as Story and Task (before, "User Story" became Task).
- Update (migration 038): the database is changed, the previous version does not start on it.
- Settings → Workspace → Fields: an archived custom field can be deleted for good, with its values in all issues; its name and key are then free. The history of the issues stays.
- Update (migration 037): **the database is changed, the previous version does not start on an updated database, so make a copy first.** If an issue or a link holds a type, priority or link kind the board does not have, the update stops, names the rows and says how to correct them; the board starts after that. To go back to the previous version, restore the copy.
- An issue carried over from sprint to sprint shows how many times in one line; a press opens the list of its sprints.
- Settings → Workspace → Fields: an administrator adds, renames, orders, archives and restores custom fields and edits
  their options; each field shows how many issues hold a value of it. A field is in all projects or in the chosen ones
  (`projects` over REST).
- Settings → Project → Fields: an administrator of a project chooses what the create form asks for, what an issue shows,
  what is required and in what order, for all issue types or for one.
- Agents see the custom fields of the board in the descriptions of `create_task`, `update_task` and `bulk_update`, and
  `list_tasks` and `search_tasks` return the values on request (`fields: ["fields"]`).
- On an issue the window of a lower field (sprint, labels, dates, time) opens upwards when there is no room below. On a phone the fields of a simple card take a whole row each.
- The history of an issue shows what changed in a text, as in git: press "changed" for the description, the references or a long own text field, or "Show changes" for an edited comment. Removed and added lines, changed words marked, unchanged parts folded. The earlier text is still there, and changes made before the update have a diff too.
- Custom fields: an administrator defines them (text, number, date, person, one or several options, link), and
  issues hold the values in `fields`, over REST and MCP, with history, notifications and search. They are on the issue page,
  editable in place, and in the create form; which fields a project and issue type show, ask for, require and in what
  order is set over REST (`/api/v1/field-config`). `title`, `status`, `project` and `type` cannot be hidden. Queries and
  sorting address them by key or name (a saved filter keeps the key and the chosen option, so a rename does not break it),
  the list of the search page has them in "Columns" (off until chosen), and the bulk bar and commands set them. An issue
  without them now answers with `"fields": {}`. How: [docs/fields.md](docs/fields.md). **The database is changed
  (migrations 035 and 036): the previous version does not start on an updated database, so make a copy first.**
- The board, backlog, search, sprints and planning group issues by a custom field with one option or a person: the fields stand in the "Field" list after the grouping buttons. A drop into another lane on the board changes the status only.
- An empty column opened by hand stays open after a reload.
- A column name in two lines no longer touches the edges of its heading.
- On a board without groups the name of a collapsed column no longer ends below a short column: a collapsed column is at least 200 px tall, and a longer name ends with an ellipsis; the count stays, and the full name is in the tooltip.
- A name at its limit stays in its box and ends with an ellipsis: a status, a label or a person on the dashboard, on the Status and Sprints pages, in the fields of an issue; in the card of a simple board the name of a person wraps. A long label in the backlog is no longer cut at its start, and a title of one long word wraps on the Sprints page.
- On the planning page a long name of a sprint is shortened on its tab and on the "add" button of a backlog row: the button no longer runs under the panel of the sprint.
- A placeholder or a value too long for its field ends with an ellipsis. In the search results a long name of an assignee no longer pushes the last columns out of the window, and the heading of a group wraps instead of being cut on a phone.
- In Activity and in the inbox a title of one long word wraps instead of widening the page on a phone. On the roadmap the label of the last month stays inside the panel, and the table scrolls in its own box on a phone.
- The matrix of transitions leaves room at both ends of a vertical status name; on a phone the arrow of a group that has no tick box is no longer on the edge of the group.
- Windows, menus and pickers show names at their limit whole: the options of an issue's fields, the sprint and parent pickers, the time log, the menu and the card popups of a simple board, the list of tokens no longer scroll sideways or leave the screen.

## 0.11.0 - 31 December 2026, issued again

0.11.0 of 30 December is replaced by this one: the same number, a newer screen and a different database. The first issue
is kept as `grinevr/doska:0.11.0-20261230`.

**If you already run the board**

- **Make a backup before the update and keep the old image**, also when you run 0.11.0 of 30 December: migration 032
  drops `tasks.next_sprint`, and no earlier version starts on the updated database. To go back, restore the copy and
  start the old image (`0.11.0-20261230` or 0.10.1).
- Docker keeps an image it has already pulled: `docker compose pull` brings the new 0.11.0.
- Your workflows, statuses and settings stay as they are.
- The second step and the second place for copies are off until you turn them on: there is nothing to set up.

**The full mode is calmer, with everyday things in sight**

- Every section is in the top bar; "More" is left for narrow windows. On a computer the header also holds "Settings",
  "Command", the shortcuts and the language; the version and source link are under your avatar.
- Above the board: project, sprint, the JQL query, grouping and the card size S, M or L. "Filters" and every filter that is
  on are in the query field; the quick filters, with the new "Waiting for me", are inside "Filters".
- Grouping is the same on the board, in the backlog, search, sprints and planning: one switch and one button that folds
  or opens all groups (`Z`). Each screen remembers its choice. The board had it as "Swimlanes".
- Cards are quieter: colour marks only P0, P1, an overdue date and a blocker, the title takes up to three lines. Size M
  has one bottom line; size L shows the whole title and the name of the blocker.
- The heading of a column is coloured by its status. An empty column is a narrow strip; it opens while a card is dragged
  over it, or by a press on its name.
- On a computer an issue shows all its fields at once; on a phone four, the rest one press away. Empty sections are one row
  of buttons. An unmet required checklist item keeps its list open.
- The form of a new issue shows six fields; the rest open by one press and stay open if you left them so. Without a
  project on the page it picks the last one you used.
- The backlog is one line per issue (two on a phone); the sums by project show names instead of keys.
- Dashboard: headings of renamed people are headings again, and there is no empty "waits for".

**Moving issues between sprints**

- Issues are dragged into a sprint, one or all ticked ones, on Sprints, planning and in the backlog; an epic, or its group
  head, takes its issues. On the board ticked cards have "To backlog" and "To another sprint…", and cards can be dropped on
  the backlog panel. One Undo, all or nothing, puts back sprint and status.
- Sprint planning has an optional strip of sprints (off by default): while you drag, every open sprint and "Next sprint"
  are targets over the header, each saying what it would come to.
- The next sprint that is not planned yet is one hidden row of the sprints: "New sprint" gives it a name and dates, and only
  the issues whose status the sprint moves are written.
- A new board starts with a shorter "Standard" process: To Do, In Progress (limit 4), Code Review (3), Testing (2), Waiting for
  Owner, Done, Won't Do. To Do holds both the backlog and what waits in a sprint. A board that already works keeps its
  processes, edited or not.
- A process may have no queue status: then its backlog status, To Do for example, holds an issue both outside a sprint and
  inside one. "+" on a sprint's board adds to that sprint. With no sprint chosen the board shows there what waits in the open
  sprints, and the panel the rest. A process with a queue and simple projects work as before.

**Your own rules, in Lua (trial)**

- An extension is a small package of Lua. Its rule sees an issue before a status change and lets it pass, warns, or refuses
  with its own words: the same on the screen, over REST, MCP, commands and bulk edit. An administrator of the board
  installs it, each project turns on the ones it wants.
- Rules are written on the board: the page of an extension has an editor with completion, mistakes underlined while you
  type, tests at a click, and versions to compare and put back. "New rule" starts from a template. Saving installs nothing.
- A rule may be a named check written as a table, `doska.validate`: it is asked when an issue is created, changes its status,
  enters or leaves a sprint. The settings of the project show it in plain words, and a table never starts Lua. Packages made
  before work unchanged.
- A check may look at other issues of its project, `doska.issue`, `doska.related` and `doska.search`: for a limit of work in
  progress or for open subtasks. An issue of another project is only closed or not.
- A rule is tried on a real issue from its page: the answer, the time and what it read, with nothing changed or sent. A trial
  is saved as a test with names and texts replaced. The page also lists the latest answers: who, when, what, how long; any of
  them can be tried again.
- A rule has functions for lists and dates, working days among them: `doska.pick`, `date_add`, `date_diff`. `require` takes
  another file of the package, and what `print` writes is shown with the tests. A misspelled `doska.*` is refused with its
  line and the nearest right name.
- An extension may have settings: text, a number, yes or no, a choice. A project administrator fills them in where it is
  turned on. They are not for secrets.
- A rule that breaks lets the move pass and says so in the issue; five failures in a row turn it off. Rules sleep while a
  project is in the simple mode. When an issue changes project, the rules of both projects are asked.
- For authors with an editor of their own: `doska ext new`, `test` and `pack`, types and two examples.
- The API is version 1 and a trial one until 1.0: a later version may ask you to change your rules.
  `DOSKA_EXTENSIONS=off` starts the board without them. Everything is in [docs/extensions.md](docs/extensions.md).

**Behaviour changes, REST and MCP too**

- A started issue sent to the backlog goes there through To Do in one step instead of being refused; it needs the right to
  change status. It leaves its sprint, also when a status is named in the same request.
- Finished work stays in the running sprint, also when another sprint is named.
- An issue in a sprint is not put into the backlog by its status alone where the process has a queue: take it out of the
  sprint. The screen and `allowed_statuses` do not offer it. A done one opened again into the backlog leaves the running
  sprint with it.
- When an issue changes project, DoR and DoD of the new project are asked as for a new issue, and those of the old one when
  the category of the status changes on the way.
- Only a person who administers the project makes DoR and DoD check less or switches them off, not an agent or the shared
  token.
- Completing a sprint leaves the unfinished issues of archived projects as they are and lists them in `archived_kept`. When
  such a project is restored, they are still in the closed sprint: take them out by hand.
- `undo` in `POST /sprints/{id}/plan` is refused: use `POST /issues/undo-move`. Bulk takes `if_updated_at`,
  `/issues/{id}/move` takes `then`.
- An issue whose status stays keeps its `updated_at` when its next sprint is planned.
- A status name in JQL finds only the issues whose own process calls their status so: `status = "To Do"` no longer brings
  the backlog of processes where the same key has another name. A filter saved earlier by such a name is corrected when it
  is saved again.
- Refusals and warnings name the rule of the process behind them: `rules` over REST, `structuredContent` over MCP.

**Usage statistics, kept inside the board**

Daily counters of screens and controls, people and agents apart. Off until an administrator turns them on in the workspace
settings. Nothing leaves the server.

**A second step at sign-in**

Off by default and not shown. With `SECOND_STEP=true` and a `TASKBOARD_SECRET_KEY` everyone can turn on a second step on the
account page: after the password the board asks for a code from an
authenticator app. Ten recovery codes cover a lost phone; another administrator or
`doska -reset-second-step <name>` on the server resets it. A global administrator can require it from global
administrators. After several wrong codes in a row the board stops taking app codes for a while; recovery codes still
work. Tokens of agents, REST, MCP and `doska-runner` are not affected.

**A second place for the copies**

The daily dumps, their lists and the attachment files can go by themselves to a folder or to another computer over SSH,
encrypted to your public key. Off by default: set it up as in [the guide](docs/setup.md#a-second-place-for-the-copies).
Global administrators and `/healthz` are told when the copy there is older than 26 hours.

## 0.10.1 - 30 December 2026

**Fixes**

- On the full board the "+" stands only in columns of waiting work: the backlog and To Do. The form still lets you pick
  another status. Simple boards take cards in every column, as before.

## 0.10.0 - 30 December 2026

**If you already run the board**

- Make a backup before the update and keep the old image: 0.9.0 does not start on the updated database.
- `assignee=agents` in REST and MCP, and `assignee = agents()` in search, now mean the accounts of agents and names
  without an account. Before it was everybody but the owner, so a board with several people gets fewer issues.
- A display name longer than 80 characters or with control characters is refused.

**License: AGPL-3.0 instead of MIT**

Using Doska stays free, also at work. Whoever changes it and gives it to others, or lets them use it over a network, gives
them the source of their version under the same license. 0.9.0 stays under MIT. The footer links to the source.

**Simple mode**

A project is now either simple or full. A simple project has its own columns, a card goes to any of them, and its
administrators add, rename, move and remove columns, at most eight in all (`SIMPLE_MAX_COLUMNS`). Creating a card in any
column but the first open one needs the same right as moving it there; the first one needs only the right to create. A new one starts with To do, In progress, Waiting for a decision,
Done and Won't do. The dialog of a new project offers both modes with Simple selected; existing projects, and projects made
through REST or MCP without `mode`, are full.

The mode is switched in the project's settings and nothing is deleted. Full to simple keeps the columns with their
status keys and drops transitions and WIP limits; full brings the project's workflow back as it was. A card in a column
that the full workflow does not have goes to the closest status of the same category, and returns to its column on the way
back if it has not been moved since. A running sprint goes on, and in a simple project it never moves a card.

Switching a project whose workflow restricts transitions to simple needs a global administrator; the other switches need
the administrator of the project.

REST: `mode` in `POST /api/v1/projects` and in project answers, `PUT /api/v1/projects/{key}/mode`
(`{"mode": "simple", "dry_run": true}`), `POST /api/v1/projects/{key}/columns`,
`PATCH` and `DELETE /api/v1/projects/{key}/columns/{status}` (`?to=` takes the cards). MCP: `mode` in `create_project`,
`set_project_mode`. The columns of a simple project are not listed among the workflows; a workflow that a simple project
will return to says so in `kept_for` and is in use. MCP `move_in_backlog` also orders the cards of a column there.

**The board of a simple project**

A short top bar, a card added right in any column, columns added, renamed, moved and removed on the board by a project
administrator, cards ordered by hand (by drag or with Alt and the arrows) in any column, the line of a working agent,
comment and file counts on cards.
`POST /api/v1/issues/{id}/move` orders the cards of one column of a simple project; in a full one it still orders the
backlog only.

**The card of a simple project**

A card opens over the board, as a whole screen on a phone: title, column, description, one checklist, person, due date,
labels, files and comments, all edited in place. Stop is shown for an agent the board has launched. A link to a card
opens it this way; a card of a full project opens as before. The column menu has "Cards here are finished".
A new or switched simple project has the "Done" checklist on. REST: `PATCH /api/v1/projects/{key}/columns/{status}`
takes `category`.

**Board columns**

Project settings, section Board: tick the statuses the board of the project shows and put them in order, by dragging or
with the arrows; "Reset to default" removes the choice. It is one setting for everybody, and only a project administrator
changes it. A board without it looks as before, and so does a board of several projects.

The board says how many of its issues stand in hidden columns and links to them; when the list is too long for a query
and project, sprint and statuses would not name the same issues, the count stands without a link. A status added later follows the default of its category. A chosen backlog column
replaces the side panel, except on a sprint board; a chosen column is drawn even when empty. A renamed status
key keeps its place. The filter "cancelled and archived issues" (before: "archived
issues") still shows cancelled ones. Simple projects
ignore the setting and refuse a write of columns.

REST: `columns` in `GET` and `PUT /api/v1/projects/{key}/board` —
`[{"status": "todo", "shown": true}]`; `null` or `[]` resets, a missing field changes nothing.

**Names, authors and search**

People and agents have a display name: it is shown on pages and can be found in suggestions, and administrators set it in
Settings, Users. Signatures do not change. REST: `name` of a person, `display_name` of an agent in `POST /api/v1/users`.
Suggestions of assignees include the accounts of project members who have no issues yet.

Search has the field `creator` (or `reporter`): the one who created the issue. `agents` may be written without brackets.
A quick filter "Created by me" is added.

**Permissions for the author of an issue**

A permission scheme may now give rights to "Issue author" (`@author` in grants): edit, take, plan, transition and comment,
only on the issues one created and only while one may create issues in the project. This works in every scheme, and the
preview of a change shows them (`author_gained`, `author_lost`). An author who edits their issue by this right needs only
`comment` on the other issue to give it a parent or a blocker when creating it.

**Permissions: a new standard scheme**

A new board starts with it: the table in [README](README.md#roles). The role Reporter is built in.

If you already run the board, the update adds the role Reporter and, if nobody has changed the default permission scheme,
brings it to the standard one. Rights are only added:

- an assignee gets `comment` and `take` on their issue (on a board created before 0.9.0 also `edit` and `transition`), viewers included;
- an author who can create issues in the project edits, moves, comments on and takes the issues they created, so a
  contributor now moves and edits their own.

In any default scheme Contributor gets browse, create, comment and take if it has no rights there and no members.
Otherwise a changed scheme, other schemes and a `reporter` role you already had keep their rights; that role can no
longer be deleted, only renamed. The settings journal says what was added or left. To go back, clear the listed rights in the default scheme (Settings, Permissions).

## 0.9.0 - 30 December 2026

The first public release: a task board for you and your AI agents, on your own machine.

**Work**
- Board, backlog, sprints, releases, roadmap, reports, dashboard, inbox and activity, in English and Russian.
- A workflow of your own for each project: statuses, allowed transitions, WIP limits, "ready" and "done" checklists.
- JQL-style search with saved filters. Quick filters above the board.
- Markdown with tables in descriptions and comments, attachments, links between issues, work logs.
- The code of an issue on its page: branches with the number of commits, pull requests and test results from GitHub.
  One read-only token serves the whole board. A hook script adds repositories kept elsewhere and branches not pushed yet.
- Import from CSV with a preview. A Jira export is recognised by its columns.

**Agents**
- A built-in MCP server and a REST API. Every change is signed by the one who made it.
- An agent asks for a free name and gets a short-lived token of its own.
- Tool sets by role keep an agent's context small.
- Launch an agent on your computer from an issue with `doska-runner`; the computer opens no port to the network.

**Access**
- Personal accounts and tokens that can be revoked.
- Roles and permission schemes per project. A project you have no access to is not visible.
- The assignee can get rights on their own issues only.
- Before you change a project's scheme or roles, the board shows what each person gains and loses.
- All pages and requests need a sign-in, except a short list checked by a test.

**Operation**
- One command starts the board with its Postgres; the database passwords are made on the first start.
- One Go binary, no frontend build. The image runs without root rights and with a read-only file system.
- Daily backups with attachments, and a script that proves the last dump can be restored.
- Administrators see a line on every page when the last daily backup is older than 26 hours.

### If you already run the board

1. Make a backup and keep the old image: an older version does not start on an upgraded database.
2. Set the owner's password before the update. Without it nobody can sign in.
3. Everyone signs in again once.
4. Give agents a role in the pool and set `TASKBOARD_ISSUE_SECRET`. The shared token still works; turn it off when no
   agent uses it.
5. Rights stay as they were. You move a project to the ready permission matrix yourself, after the preview.
6. SQLite is gone: move the data to Postgres first, with the last version that knew both
   ([coming from SQLite](docs/setup.md#coming-from-sqlite)).
7. The default time zone is UTC now. To keep yours, set `TZ` in `.env`.
8. The addresses of the Git settings in REST have changed
   ([what to replace](docs/setup.md#upgrading-to-the-git-settings-without-scripts)).

Details: [updating](docs/setup.md#update).

### Known limits

- The board is meant for one computer or a private network. Do not expose it to the internet yet.
- Issue types, priorities and link types are fixed. Fields of your own are not available yet.
- Pull requests and tests are read from GitHub only. The hook script was not tried on macOS.
- Import from Jira does not carry attachments, work logs, change history and custom fields.
- Changing a scheme, the default scheme or a group applies at once, without a preview.
- No sign-in through Google, GitHub or another provider.
