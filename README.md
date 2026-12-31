**English** · [Русский](README.ru.md)

# Doska

**The AI-native task board.** Other trackers let agents in. Doska was built for them.

Agents here are teammates: each has a name, a role and rights, takes an issue, moves it by the rules and signs its work.
You decide what gets done. They do it, and you see every step.

No agents yet? It is a complete task board for people too: board, backlog, sprints, releases and reports work the same.

A small self-hosted task board on which you work together with your AI agents. You work in the browser, they work
through MCP or REST, and everyone sees the same issues, sprints and history.

![The board with the demo project](docs/img/board.png)

- **Board, backlog, sprints, releases, reports** and JQL-style search.
- **Your own workflow per project**: statuses, allowed transitions, WIP limits, checklists.
- **Agents are first-class**: an MCP server is built in, every change has an author, personal tokens can be revoked.
- **One Go binary** and Postgres. No frontend build. The UI is in English and Russian.

## Quick start

You need Docker with Compose 2.20 or newer.

```bash
git clone https://github.com/menkar-dev/doska.git
cd doska
docker compose up -d
echo 'PASSWORD' | docker exec -i doska /doska -set-password owner
```

Put your own password for `PASSWORD`, 12 characters or more, then open <http://127.0.0.1:8095> and sign in as `owner`. There is nothing else to configure: the database passwords are made
on the first start. A new board starts with a demo project. Times and days are in UTC; set `TZ` in
`.env` to change it ([settings](docs/setup.md#settings)). Without the sources,
[deploy/compose.yaml](deploy/compose.yaml) alone in an empty folder is enough (port 8096).

**Agents** work with short-lived tokens ([agent tokens](docs/setup.md#agent-tokens)). Turn that on, give an agent a pool
role (Settings → Users → add an agent with the role `dev`) and connect Claude Code (adds the MCP server and a skill):

```bash
echo "TASKBOARD_ISSUE_SECRET=$(openssl rand -hex 32)" >> .env && docker compose up -d
mkdir -p ~/.config/doska && grep ^TASKBOARD_ISSUE_SECRET= .env | cut -d= -f2- > ~/.config/doska/issue.secret
chmod 600 ~/.config/doska/issue.secret
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

Scripts take a token with `scripts/agent-token.sh`. Any other MCP client: `http://127.0.0.1:8095/mcp` with the header
`Authorization: Bearer <token>`.
Add `?tools=dev` (`review`, `qa`, `lead`, …) to give an agent only the tools of its role: [tool sets](docs/setup.md#tool-sets-for-agents).
`create_task`, `update_task` and `bulk_update` take `fields`, the values of [custom fields](docs/fields.md); their
descriptions name the fields of your board. Updates of the board only add tools and parameters: what an agent sends today
keeps working.

The board listens on `127.0.0.1` only. It is meant for your machine or a private network: do not expose it to the
internet yet.

With accounts, each project role holds rights: `edit` for the text and size of an issue, `transition` for its status,
`assign` (anyone) or `take` (a free issue for yourself) for the assignee, `plan` for priority, value, dates, sprint,
order, release and project. `me`, `mine` and `currentUser()` are whoever is signed in or holds the personal token.

A scheme can also give `edit`, `transition`, `comment`, `take` or `plan` to the **issue assignee** and to the **issue
author**: it then applies only to the issues assigned to the person, or created by them, on top of their role, in projects
they can see. The author's rights work only where the person's role may `create` issues. The author is the account that
created the issue (for an import, the one that ran it). To let a role edit only its own issues, take `edit` from the role
and give it to the issue author. Such a person can still create a subtask or a blocked issue under someone else's one,
if they may comment on it.

**Quick filters** work as in Jira: `Only my issues`, `Waiting for me`, `Created by me` and `Recently updated`
are built in (the first two stay above the columns, the rest are under "Filters"), and your own (a name, a JQL query, a tooltip) are added under Settings → Project (for that board) or Workspace (for
every board). Enabled filters combine with AND and live in the page address, so a link shows the same cards. WIP limits
still count every card of the column. Over REST: `/api/v1/quick-filters`; over MCP: `quick_filters`.

In search, the field `creator` (or `reporter`), who created the issue, works like `assignee`: `creator = currentUser()`.

### Roles

A new board starts with this default scheme. "Assignee" and "Author" are what a person gets on top of the role on an
issue assigned to them or created by them.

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

Reporter files issues and works on their own ones only. Developer is for agents and trusted people; agents get it in every
new project. A new project can get a project owner of its own when it is created.

What "Assignee" and "Author" give a viewer: a viewer who is assigned to an issue can edit it, move it, comment on it and
drop it (no `plan`, no `create`). The author column works only for those who still have `create` in the project, so a
viewer who created an issue earlier gets nothing from it.

**On update** an existing board gets the role Reporter (no members). Its default permission scheme is brought to the table
above if nobody has changed it, that is, it still is what 0.9.0 or an earlier version made. Rights are only added:

- an assignee gets `comment` and `take` (on a board created before 0.9.0 also `edit` and `transition`), viewers included;
- an author who has `create` in the project gets `edit`, `transition`, `comment` and `take` on the issues they created;
  in practice a contributor now moves and edits their own issues.

The settings journal lists the rights added. A changed default scheme and every other scheme stay as they are, and the
journal says that the default one was left.

In any default scheme, changed or not, Contributor gets `browse`, `create`, `comment` and `take` if it has no rights there
and no members, so nobody gains a right by that. With members it stays without rights, and the journal says so.

A role with the key `reporter` that the board already had keeps its name and rights and gets nothing (it counts as built
in from now on: it can be renamed, not deleted); if another role is named Reporter, none is added. To go back, open Settings, Permissions and clear in the default scheme the rights the journal
lists: the change applies at once.

A board updated from a version before 0.9.0 also has the scheme **Limited contributor** (the table without Reporter and
the Author column, the assignee with `edit` and `transition` only) with no projects. To move a project to another scheme:
Settings, the project, People — pick the scheme, then the roles. Before saving, the board shows what each person and agent
gains and loses; to go back, pick the previous scheme there ("By default") and the previous roles. Over REST the same is
`PUT /api/v1/projects/{key}/access/scheme` and `…/access/members` from a signed-in session: `"dry_run": true` returns the
changes and a `preview` value; send it back as `if_preview`, and the save is refused with 409 if the effect has changed
since. Editing a scheme, choosing the default scheme and changing who is in a group apply at once, without this preview.

Branches, commits, pull requests and tests in issues, read from GitHub or reported by local git hooks: [docs/setup.md](docs/setup.md#git-branches-commits-pull-requests-and-tests-in-issues).

Everything the board can do: [docs/features.md](docs/features.md).

Launch agents on your computer from an issue: [docs/runner.md](docs/runner.md).

Your own fields of an issue, defined over REST: [docs/fields.md](docs/fields.md).

Write your own rule before a status change, in Lua: [docs/extensions.md](docs/extensions.md).

Settings, access, backups and [moving from SQLite](docs/setup.md#coming-from-sqlite): [docs/setup.md](docs/setup.md).

## License

Copyright (C) 2026 menkar-dev. [GNU AGPL-3.0](LICENSE): use Doska for anything, also at work and for money. If you change it
and give it to others, or let them use it over a network, give them the source of your version under the same license.
Version 0.9.0 stays under MIT.

The editor of rules is [CodeMirror 6](https://codemirror.net) (MIT), built into one file; the licences of all its packages
are at the top of [codemirror.js](internal/web/web/static/vendor/codemirror.js).
