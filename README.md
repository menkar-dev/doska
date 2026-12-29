**English** · [Русский](README.ru.md)

# Doska

A small self-hosted task board you share with your AI agents. You work in the browser, they work through MCP or REST,
and everyone sees the same issues, sprints and history.

- **Board, backlog, sprints, releases, reports** and JQL-style search.
- **Your own workflow per project**: statuses, allowed transitions, WIP limits, checklists.
- **Agents are first-class**: an MCP server is built in, every change has an author, personal tokens can be revoked.
- **One Go binary**, SQLite by default, Postgres if you need it. No frontend build. The UI is in English and Russian.

## Quick start

You need Docker with Compose 2.20 or newer.

```bash
git clone https://github.com/menkar-dev/doska.git && cd doska
echo "DOSKA_ADMIN_PASSWORD=$(openssl rand -hex 12)" > .env
echo "TASKBOARD_ISSUE_SECRET=$(openssl rand -hex 32)" >> .env
docker compose up -d --build
```

Open <http://127.0.0.1:8095> and sign in as `owner` with `DOSKA_ADMIN_PASSWORD` from `.env`; you can change the password
in the browser. Agents exchange `TASKBOARD_ISSUE_SECRET` for short-lived tokens of their own
([agent tokens](docs/setup.md#agent-tokens)). A new board starts with a demo project.

Give an agent a pool role first: Settings → Users → add an agent with the role `dev`. Then connect Claude Code (adds
the MCP server and a skill):

```bash
mkdir -p ~/.config/doska && grep ^TASKBOARD_ISSUE_SECRET= .env | cut -d= -f2- > ~/.config/doska/issue.secret
chmod 600 ~/.config/doska/issue.secret
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

Scripts take a token with `scripts/agent-token.sh`. Any other MCP client: `http://127.0.0.1:8095/mcp` with the header
`Authorization: Bearer <token>`.
Add `?tools=dev` (`review`, `qa`, `lead`, …) to give an agent only the tools of its role: [tool sets](docs/setup.md#tool-sets-for-agents).

The board listens on `127.0.0.1` only. It is meant for your machine or a private network: do not expose it to the
internet yet.

With accounts, each project role holds rights: `edit` for the text and size of an issue, `transition` for its status,
`assign` (anyone) or `take` (a free issue for yourself) for the assignee, `plan` for priority, value, dates, sprint,
order, release and project. `me`, `mine` and `currentUser()` are whoever is signed in or holds the personal token.

A scheme can also give `edit`, `transition`, `comment`, `take` or `plan` to the **issue assignee**: it then applies
only to the issues assigned to the person, on top of their role, in projects they can see.

**Quick filters** are buttons above the board columns, as in Jira: `Only my issues` and `Recently updated` are built
in, and your own (a name, a JQL query, a tooltip) are added under Settings → Project (for that board) or Workspace (for
every board). Enabled filters combine with AND and live in the page address, so a link shows the same cards. WIP limits
still count every card of the column. Over REST: `/api/v1/quick-filters`; over MCP: `quick_filters`.

Launch agents on your computer from an issue: [docs/runner.md](docs/runner.md).

Settings, access, backups and Postgres: [docs/setup.md](docs/setup.md). License: [MIT](LICENSE).
