# AGENTS.md

Instructions for coding agents working on sqlrud. README.md documents the library for its users; this file covers what you need to know to change it safely.

sqlrud is a small Go library that generates CRUD SQL for PostgreSQL and MySQL from struct metadata and runs it through [sqlx](https://github.com/jmoiron/sqlx). It assembles SQL text itself, so read [SQL safety](#sql-safety) before you change how a query is built.

## Layout

- `client.go`: `Client`, `New`, `NewTx`, the CRUD methods, raw `Query` and `Exec`, and transactions.
- `query.go`: `Where`, `OrderBy`, `Columns`, `Limit`, `Offset`, the predicates, and the SELECT and WHERE builders.
- `metadata.go`: model metadata from `db` tags and `TableName()`, cached per type; identifier validation; snake_case naming.
- `dialect.go`: dialect detection from the sqlx driver name, `WithDialect`, identifier quoting, and placeholder style.
- `errors.go`: the exported sentinel errors.
- `*_test.go`: unit tests on go-sqlmock. They need no database.
- `integration/`: a separate Go module that runs the public API against real MySQL and PostgreSQL servers.
- `.claude/skills/vuln-check/SKILL.md`: the security review checklist for query building. It is written for Claude Code, but any agent can follow it.
- `.claude/worktrees/`, when present, holds other checkouts made by Claude Code. It is not part of the repository; leave it out of searches and edits.

## Checks

Run these at the repository root before you hand work back. CI does not check formatting, so `go fmt` is the only check for it.

```sh
go fmt ./...
go vet ./...
go test -race ./...
```

`integration/` is a module of its own, so the root `go test ./...` does not cover it. Run the same three commands there:

```sh
cd integration
go fmt ./...
go vet ./...
go test -race ./...
```

Without a DSN every database test skips, so that run proves only that the tests compile. To run them against real servers, start the databases and export the DSNs as the Development section of README.md shows. If you could not, say so when you report back; CI runs them on every pull request.

CI also runs `govulncheck` and `gosec`. The vuln-check skill has the commands and the Go version gosec needs.

## Compatibility

- The root module supports Go 1.22, and CI tests it on Go 1.22. Don't raise the `go` directive in `go.mod`, and don't add a dependency that needs a newer Go. A newer local toolchain catches most slips: the compiler rejects newer language features, and `go vet` and `go test`, but not `go build`, report standard library APIs added after Go 1.22.
- The root module depends only on sqlx, plus go-sqlmock for tests. Database drivers belong in `integration/go.mod`, whose `replace github.com/yusukeyama/sqlrud => ../` makes it test the working tree.
- The integration module follows current driver releases, so it needs a newer Go; see its `go.mod`.
- sqlrud is pre-1.0. Breaking changes are allowed when they are the purpose of a change, never as a side effect. List them under "Breaking changes" in the commit message and the PR description, with what callers must change.

## SQL safety

sqlrud builds SQL with `fmt.Sprintf` and string concatenation. These rules are what keep that safe; keep every one of them.

- Values never go into SQL text. Each value is a `?` placeholder, `LIMIT` and `OFFSET` included, and `rebind` converts the query to the dialect's style (`$1` on PostgreSQL) just before it runs.
- Identifiers come only from model metadata: the struct type, `db` tags, and `TableName()`. `metadata.go` checks them with `validIdentifier` and `validIdentifierPath` when it builds the metadata, so each part holds only letters, digits, and `_`. `Dialect.quote` adds quotes without escaping, which is safe only because of that check.
- Field names passed to `Where`, `OrderBy`, and `Columns` are looked up in the model with `resolveField` or `resolveColumn`. An unknown name returns `ErrUnknownField` and never reaches SQL.
- Operators come only from the predicate constructors: `Predicate.operator` is unexported, and an empty one is rejected. `OrderBy` accepts only `Asc` and `Desc`. `In` and `NotIn` without values return `ErrEmptyIn` instead of producing `IN ()`.
- `Update` and `Delete` always have a WHERE clause: either the complete primary key, or `Where` with the primary key left zero (`ErrMissingWhere`, `ErrPrimaryKeyWithWhere`). `Update` with `Where` also requires `Columns` (`ErrMissingColumns`), so the model's zero values never overwrite the matching rows. Both reject `OrderBy`, `Limit`, and `Offset`.
- `Query` and `Exec` run the caller's SQL exactly as given, without rebinding, so PostgreSQL's `?` operator survives. Don't add processing to them.
- `Transaction` rolls back on an error, a panic, or `runtime.Goexit`, and joins the existing transaction when called on a client that is already in one. `NewTx` never commits or rolls back the caller's transaction.

## Keep in sync

| When you change | Also update |
| --- | --- |
| Behavior a caller can observe | README.md, the doc comment, and the tests |
| The driver names `dialectForDriver` recognizes | `TestDialectForDriver` and the driver list in README.md |
| `db` tag options, which the `sqlrud` compatibility tag shares | The Tags table in README.md and `metadata_test.go` |
| Predicates | The predicate list in README.md and `TestPredicates` |
| SQL whose effect depends on the server, such as upserts, generated keys, `RowsAffected`, and quoting | An integration test, in addition to the sqlmock test |
| The integration module's Go version, drivers, or database images | The `integration` job in `.github/workflows/test.yml`, the Development section of README.md, and `integration/doc.go` |
| The pinned versions of govulncheck or gosec | `.github/workflows/security.yml` and the vuln-check skill |

## Tests

- Use only the standard `testing` package. Fail with messages such as `t.Fatalf("expected ErrMissingColumns, got %v", err)`, compare errors with `errors.Is`, and call `t.Helper()` in helpers. Name a test after the behavior it checks, such as `TestUpdateWithWhereRequiresColumns`.
- A bug fix comes with a test that fails without the fix.
- In unit tests, `client, mock, cleanup := newMockClient(t)` gives a client on the `sqlmock` driver, which has no dialect: identifiers stay unquoted and placeholders stay `?`. `newMockClientWithDriver(t, "postgres")`, or `"mysql"`, gives that dialect's quoting and placeholders. sqlmock compares SQL for exact equality, so expect the whole statement, and finish with `assertExpectations(t, mock)`.
- On PostgreSQL, `Create` with an auto-generated key runs `INSERT ... RETURNING`, so expect it with `ExpectQuery`, not `ExpectExec`.
- Integration tests run once per engine: `mysql`, `postgres` through lib/pq, and `pgx` through pgx/v5 on the same server. Wrap the test in `eachDatabase`, or in `eachPostgres` for PostgreSQL-only behavior, and create tables with `db.createTable`. Define new tables in `models_test.go` with DDL for each database. Check results through `db.pool`, not only through sqlrud.
- The harness fails a test that leaves a connection in use, so close rows and end transactions.
- Integration tests drop and recreate tables such as `users`, and refuse to run unless the database name contains `test`. Never point them at a database whose data matters. They share table names, so don't call `t.Parallel()` in them, and don't run two test runs against the same database at once.

## Code style

- Spell names out, as the existing code does: receivers such as `client`, `info`, and `dialect`, and loop variables such as `index`, `field`, and `column`. The usual Go short names `ctx`, `err`, `t`, `db`, `tx`, and `args` are fine, and `typ` holds a `reflect.Type`.
- Exported functions and types have doc comments; keep them accurate when behavior changes. Other comments explain why the code is the way it is, not what the next line does.
- Errors that callers can check are sentinel errors in `errors.go` with the `sqlrud: ` prefix. Add detail with `fmt.Errorf("%w: ...", ErrX, ...)` so `errors.Is` still matches.

## Commits and pull requests

- Talk to the user in their language, but write code, comments, documentation, commit messages, and PR descriptions in English.
- Changes reach `main` through pull requests. Branch names start with the agent's name, such as `claude/` or `codex/`.
- Commit subjects are imperative and say what the change does, such as "Write back generated keys, report affected rows, and quote identifiers". The body explains why.
- A PR description says what changed and why, and has a Testing section that lists what you ran and, separately, what you could not run, such as the integration tests without a database, or Go 1.22.
- The maintainer cuts releases with the manual Release workflow. Don't create tags or releases.
