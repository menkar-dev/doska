# Layers: adapter, service, scenario, repository

For those who add rules or write new records. Storage code is cut by domain (workflows, projects, labels, versions,
filters, sprints, users, issues, comments, links, attachments, worklog, notifications, audit, reports), and every
domain has the same shape.

```
adapter (web, mcp, view)   parses input, encodes the answer; decides nothing
   |
service.XService           entry point: access rights, transaction boundary, DTO mapping
   |
issue                      rules and scenarios over models and storage ports (XRepo, XTx); never sees the database
   |
store.xRepo / xTx          SQL and building models from rows; "no row" is found == false
```

`service.New(st)` wires everything once, in `app`; `web` and `mcp` get a ready `*service.Service`.

## Files of a domain X

| File | Content |
|---|---|
| `issue/x_ports.go` | ports: `XRepo` (reads), `XTx` (writes of a unit of work) |
| `issue/x_read.go`, `x_write.go` | rules and scenarios |
| `store/x_repo.go` | the SQL of the domain |
| `service/x.go`, `x_dto.go` | `XService` and the outward JSON shapes |

Some domains have more or fewer files; workflows are a complete example.

## Rules

- A repository writes only its own tables and holds no rules. Reads may join several domains (board, reports, search).
- A unit of work hands out repositories over its transaction and has no SQL of its own.
- Only DTOs go out. Models carry no JSON contract, except where page templates still need it.
- `ctx context.Context` is the first parameter of every port method.
- Constructors receive ports only; `service` does not build SQL.
- Events (issue journal, mentions, notifications) are emitted by the scenario and written by `issue.Effects` in the
  same transaction; the settings audit is written through the unit of work.
- Visibility inside list queries is an SQL predicate (`VisSQL` in `store/access.go`), built from the principal.

## Where a new rule goes

| Rule | Place |
|---|---|
| field check, validation refusal, state of a project | a scenario in `internal/issue` |
| transition condition or validator | `issue.Update`; the rule data in `internal/workflow` |
| access right | `service` (`Access`) or the scenario's port that checks it |
| journal event or notification | `tx.Emit(...)`; the settings audit: `tx.Audit(...)` |
| new SQL | a method in `internal/store/*_repo.go` or `*_tx.go`; dynamic SQL is registered in `internal/sqlguard` |

The order of refusals is part of the API contract: a check that ran before a read must not move after it. Error texts
and codes are pinned by the golden files in `internal/web/testdata`.

## Guard tests

- `internal/service/guard_test.go`: adapters do not write to the store or call scenarios past the service.
- `internal/archtest`: no queries outside `store`; inside it, only in repositories, test kits (`*_kit.go`) and a short
  list of infrastructure files (schema, migrations, seeding, backup, the Postgres driver).
- `internal/store/*_guard_test.go`: no decisions in the store. What has not been moved yet is listed with a reason, and
  a stale entry fails the test.
- `internal/sqlguard`: dynamic SQL only as registered.
