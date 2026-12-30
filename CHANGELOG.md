**English** · [Русский](CHANGELOG.ru.md)

# Release notes

## Unreleased

**Permissions: a new standard scheme**

A new board starts with it: the table in [README](README.md#roles). The role Reporter is built in.

If you already run the board, the update adds the role Reporter and, if nobody has changed the default permission scheme,
brings it to the standard one. Rights are only added:

- an assignee gets `comment` and `take` on their issue (before 0.9.0 also `edit` and `transition`), viewers included;
- an author who can create issues in the project edits, moves, comments on and takes the issues they created, so a
  contributor now moves and edits their own;
- before 0.9.0, members of Contributor get browse, create, comment and take.

In a changed default scheme, Contributor gets browse, create, comment and take if it has no rights there and no members.
Otherwise a changed scheme, other schemes and a `reporter` role you already had keep their rights. The settings journal says what was
added or left. To go back, clear the listed rights in the default scheme (Settings, Permissions).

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
- Issue types, priorities and link types are fixed. Fields of your own are not available yet: they come in the next release.
- Pull requests and tests are read from GitHub only. The hook script was not tried on macOS.
- Import from Jira does not carry attachments, work logs, change history and custom fields.
- Changing a scheme, the default scheme or a group applies at once, without a preview.
- No sign-in through Google, GitHub or another provider.
