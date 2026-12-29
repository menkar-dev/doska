**English** · [Русский](CHANGELOG.ru.md)

# Release notes

## 0.9.0 - not released yet

The first public release: a task board for you and your AI agents, on your own machine.

**Work**
- Board, backlog, sprints, releases, roadmap, reports, dashboard, inbox and activity, in English and Russian.
- A workflow of your own for each project: statuses, allowed transitions, WIP limits, "ready" and "done" checklists.
- JQL-style search with saved filters. Quick filters above the board.
- Markdown with tables in descriptions and comments, attachments, links between issues, work logs.
- Branches and commits in the issue, from any git server; pull requests and test results from GitHub.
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
- One Go binary or a container. SQLite by default, Postgres when you need it, with a tool that moves the data.
- Daily backups, and a script that proves the last Postgres dump can be restored.

### If you already run the board

1. Make a backup and keep the old image: an older version does not start on an upgraded database.
2. Set the owner's password before the update. Without it nobody can sign in.
3. Everyone signs in again once.
4. Give agents a role in the pool and set `TASKBOARD_ISSUE_SECRET`. The shared token still works; turn it off when no
   agent uses it.
5. Rights stay as they were. You move a project to the ready permission matrix yourself, after the preview.

Details: [updating](docs/setup.md#update).

### Known limits

- The board is meant for one computer or a private network. Do not expose it to the internet yet.
- Issue types, priorities and link types are fixed. Fields of your own are not available yet: they come in the next release.
- Import from Jira does not carry attachments, work logs, change history and custom fields.
- Changing a scheme, the default scheme or a group applies at once, without a preview.
- No sign-in through Google, GitHub or another provider.
