**English** · [Русский](CHANGELOG.ru.md)

# Release notes

## Unreleased

- A column name in two lines no longer touches the edges of its heading.
- On a board without groups the name of a collapsed column no longer ends below a short column: a collapsed column is at least 200 px tall, and a longer name ends with an ellipsis; the count stays, and the full name is in the tooltip.
- A name at its limit stays in its box and ends with an ellipsis: a status, a label or a person on the dashboard, on the Status and Sprints pages, in the fields of an issue; in the card of a simple board the name of a person wraps. A long label in the backlog is no longer cut at its start, and a title of one long word wraps on the Sprints page.
- On the planning page a long name of a sprint is shortened on its tab and on the "add" button of a backlog row: the button no longer runs under the panel of the sprint.
- A placeholder or a value too long for its field ends with an ellipsis. In the search results a long name of an assignee no longer pushes the last columns out of the window, and the heading of a group wraps instead of being cut on a phone.
- In Activity and in the inbox a title of one long word wraps instead of widening the page on a phone. On the roadmap the label of the last month stays inside the panel, and the table scrolls in its own box on a phone.
- The matrix of transitions leaves room at both ends of a vertical status name; on a phone the arrow of a group that has no tick box is no longer on the edge of the group.
- A process may have no queue status: then its backlog status, To Do for example, holds an issue both outside a sprint
  and inside one. For such a process:
  - "+" of the column on a sprint's board adds to that sprint, and the column stays on the board while the sprint is
    empty. With no sprint chosen, the board shows there what waits in the open sprints, and the panel the rest.
  - The project settings list the column as shown by default. Unchecked, its issues are counted as hidden, also
    those of an open sprint on the board without a sprint.
  - A sprint and that status are taken together in an edit, a bulk change, a command, REST and MCP. An issue that waits
    in a sprint moves to another project with its sprint: into the same kind of status, or into the queue where the
    other process has one.
  - The hints of the board, the lists and planning no longer name a queue the process does not have.

  A process with a queue and simple projects work as before.
- Refusals and warnings name the rule of the process behind them: `rules` over REST, `structuredContent` over MCP. The
  names, and the changes no rule is asked about, are in [docs/extensions.md](docs/extensions.md).
- Behaviour changes, REST and MCP too:
  - When an issue changes project, DoR, DoD and extensions of the new project are asked as for a new issue, and those of
    the old one when the category of the status changes on the way.
  - A started issue leaves a sprint for the backlog, also when a status is named in the same request.
  - Finished work stays in the running sprint, also when another sprint is named.
  - An issue in a sprint is not put into the backlog by its status alone: take it out of the sprint. The screen and
    `allowed_statuses` no longer offer it. A done one opened again into the backlog leaves the running sprint with it.
  - `undo` in `POST /sprints/{id}/plan` is refused: use `POST /issues/undo-move`.
  - Completing a sprint leaves the unfinished issues of archived projects as they are and lists them in `archived_kept`.
    When such a project is restored, they are still in the closed sprint: take them out by hand.
  - Only a person who administers the project makes DoR and DoD check less or switches them off, not an agent or the
    shared token.
  - Rules of extensions sleep while a project is in the simple mode. A project with extensions on is switched to
    it only by a person who administers the project.
- The name of a collapsed column of the board starts under its coloured heading, not on it; on a grouped board it has room above and below.
- On a computer an issue shows all its fields at once, empty ones too. On a phone four are in sight and the rest are one press away, as before.
- The list of processes no longer shows the own columns of a simple project; a process kept for its way back to full mode says so instead of offering to delete it.
- A status name in JQL finds only the issues whose own process calls their status so: `status = "To Do"` no longer brings the backlog of processes where the same key has another name. A filter saved earlier by such a name is corrected when it is saved again.
- The next sprint that is not planned yet is now one hidden row of the sprints: "New sprint" gives it a name and dates, and
  only the issues whose status the sprint moves are written. REST and MCP answer as before; an issue whose status stays keeps its `updated_at` when its next sprint is planned. **The database is changed for
  good (migration 032 drops `tasks.next_sprint`): the previous version does not start on an updated database, so make a
  copy first.**
- A collapsed column of the board hides its cards at size M again.
- On the board, ticked cards have "To backlog" and "To another sprint…" instead of "Move to …", and a card (or all ticked ones) can be dragged onto the backlog panel.
- Sprint planning has an optional strip of sprints (off by default): while you drag, every open sprint and "Next sprint" are targets over the header, each saying what it would come to.
- Behaviour change, REST and MCP too: a started issue sent to the backlog now goes there through To Do in one step instead of being refused; it needs the right to change status.
- Issues are dragged into a sprint, one or all ticked ones, on Sprints, planning and in the backlog; an epic, or its group head, takes its issues. One Undo, all or nothing, puts back sprint and status (`POST /issues/undo-move`; bulk takes `if_updated_at`, `/issues/{id}/move` takes `then`).
- Extensions have settings: the manifest lists them (text, number, yes or no, choice), a project administrator fills
  them in where the extension is turned on, and the rule reads `doska.settings`. They are not for secrets.
- More fits on the screen: a board card of size M has one bottom line, backlog rows are lower, margins are narrower and
  column names take two lines. On a computer the header holds "Settings", "Command", the shortcuts and the language; the
  version and source link are in the avatar menu.
- The whole heading of a board column is coloured by its status again.
- A long line of an issue's history stays beside the avatar.
- Extensions, for authors: `doska ext new`, `test` and `pack` make, check and pack an extension on your own computer,
  with types for the editor, two examples and [docs/extensions.md](docs/extensions.md). The API, version 1, is a trial one
  until 1.0. A manifest with an unknown key or point is now refused.
- Extensions: an administrator installs a package of Lua rules, and each project turns on the ones it wants. A rule
  may let a move pass, warn or refuse with its own words, the same on the screen, over REST, MCP, commands and bulk edit.
  A rule that breaks lets the move pass and says so in the issue; five failures in a row turn it off.
  `DOSKA_EXTENSIONS=off` starts the board without them.
- Every section is back in the top bar; "More" is left for narrow windows.
- The JQL query stands in the top row of the board, between the sprint and the grouping. "Filters" and everything that is on
  are in the same field; the quick filters are inside "Filters".
- The card size is three buttons in sight again, S, M and L; the "View" menu is gone.
- Everything in "Filters" and in the lists of the other screens starts with a capital letter.
- Grouping is the same on the board, in the backlog, search, sprints and planning: one switch in sight at the top and one
  button that folds or opens all groups (`Z`). Each screen remembers its choice, and the buttons stay in place when it changes. The board had it as "Swimlanes" inside "View".
- Usage statistics kept inside the board: daily counters of screens and controls, people and agents apart, off until an
  administrator turns them on in the workspace settings. Nothing leaves the server.

## 0.11.0 - 30 December 2026

**If you already run the board**

- Make a backup before the update and keep the old image: 0.10.1 does not start on the updated database.
- The second step and the second place for copies are off until you turn them on: there is nothing to set up.

**The full mode is calmer**

- The top bar keeps Dashboard, Board, Backlog, Sprints and Reports; Status, Releases, Search, Roadmap and Activity are
  under "More". Settings, language, the command window, keyboard shortcuts and log out are under your avatar.
- Above the board there is one row: project, sprint, "Only my issues", the new "Waiting for me", "Filters" and "View".
  The search by JQL, the other quick filters and the selects are inside "Filters"; swimlanes and card size inside "View".
  Every filter that is on is named beside the sprint and can be removed there.
- Cards are quieter: colour marks only P0, P1, an overdue date and a blocker, the title takes up to three lines. Size L
  shows the whole title and the name of the blocker.
- A column is grey with a dot of its status colour. An empty column is a narrow strip; it opens while a card is dragged
  over it, or by a press on its name.
- The issue window folds what is empty: fields under one line, empty sections into one row of buttons. On a phone four
  fields come first, then the description. An unmet required checklist item keeps its list open.
- The form of a new issue shows six fields; the rest open by one press and stay open if you left them so. What came from
  a column or a link is in sight. Without a project on the page it picks the last one you used.
- The backlog is one line per issue (two on a phone). Filters, sums and grouping are behind two buttons; the New issue
  button is the one in the header; the sums by project show names instead of keys.
- Dashboard: headings of renamed people are headings again, and there is no empty "waits for".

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
