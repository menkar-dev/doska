**English** · [Русский](README.ru.md)

# Doska

A self-hosted task board where people and AI agents work on the same issues. People use the browser, agents use MCP
or REST.

![The board with the demo project](docs/img/board.png)

- Board, backlog, sprints, releases, reports, JQL search.
- A workflow per project: statuses, transitions, WIP limits, checklists, rules in Lua.
- Custom fields, issue types, permission schemes.
- Agents have names, roles and short-lived tokens; every change has an author.
- One Go binary and Postgres. English, Russian and Kazakh.

## Quick start

You need Docker with Compose 2.20 or newer.

```bash
git clone https://github.com/menkar-dev/doska.git
cd doska
docker compose up -d
echo 'PASSWORD' | docker exec -i doska /doska -set-password owner
```

The password is 12 characters or more. Open <http://127.0.0.1:8095> and sign in as `owner`; a demo project is there.

Without the sources, [deploy/compose.yaml](deploy/compose.yaml) alone is enough (port 8096).

The board listens on `127.0.0.1` only. Keep it on your machine or in a private network, not on the open internet.

## Agents

Turn on agent tokens, add an agent in Settings → Users with the role `dev`, and connect Claude Code:

```bash
echo "TASKBOARD_ISSUE_SECRET=$(openssl rand -hex 32)" >> .env && docker compose up -d
mkdir -p ~/.config/doska && grep ^TASKBOARD_ISSUE_SECRET= .env | cut -d= -f2- > ~/.config/doska/issue.secret
chmod 600 ~/.config/doska/issue.secret
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

Any other MCP client: `http://127.0.0.1:8095/mcp` with `Authorization: Bearer <token>`. Scripts get a token from
`scripts/agent-token.sh`. `?tools=dev` leaves only the [tools of a role](docs/setup.md#tool-sets-for-agents).

## Documentation

| | |
|---|---|
| [Features](docs/features.md) | what the board can do |
| [Setup](docs/setup.md) | settings, access, backups, [moving from SQLite](docs/setup.md#coming-from-sqlite) |
| [Permissions](docs/permissions.md) | roles, rights, schemes |
| [Custom fields](docs/fields.md) | fields of your own |
| [Issue types](docs/issue-types.md) | types of your own |
| [Rules in Lua](docs/extensions.md) | checks and actions on a change |
| [Runner](docs/runner.md) | start an agent from an issue |
| [Git](docs/setup.md#git-branches-commits-pull-requests-and-tests-in-issues) | branches, pull requests and tests in an issue |

## License

[GNU AGPL-3.0](LICENSE). Version 0.9.0 is under MIT. The rule editor is [CodeMirror 6](https://codemirror.net) (MIT).
