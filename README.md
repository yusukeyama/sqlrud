# sqlrud

Small CRUD helper for `database/sql`-style applications.

`sqlrud` keeps query strings out of everyday CRUD code while using `database/sql` and [sqlx](https://github.com/jmoiron/sqlx) underneath for execution, scanning, and placeholder binding.

## Requirements

- Go 1.22 or later

## Install

```sh
go get github.com/yusukeyama/sqlrud
```

## Model

Use `db` tags for column names and CRUD metadata. Mark primary keys with `primary_key`; add `auto_increment` when the database generates the value.

```go
type User struct {
	ID    int64  `db:"id,auto_increment,primary_key"`
	Name  string `db:"name"`
	Email string `db:"email"`
}

func (User) TableName() string {
	return "users"
}
```

If `TableName` is omitted, the default table name is the snake_case struct name with `s` appended, such as `User` -> `users`.

## Usage

PostgreSQL:

```go
import _ "github.com/lib/pq"

db := sqlx.MustConnect("postgres", dsn)
client := sqlrud.New(db)
```

MySQL:

```go
import _ "github.com/go-sql-driver/mysql"

db := sqlx.MustConnect("mysql", "user:pass@tcp(localhost:3306)/app?parseTime=true")
client := sqlrud.New(db)
```

sqlrud picks the SQL dialect from the sqlx driver name. `postgres`, `pgx`, `pgx/v5`, `pq-timeouts`, `cloudsqlpostgres`, and `nrpostgres` use PostgreSQL syntax; `mysql` and `nrmysql` use MySQL syntax. If the driver is registered under another name, such as an instrumented or wrapped driver, set the dialect explicitly:

```go
client := sqlrud.New(db, sqlrud.WithDialect(sqlrud.Postgres))
```

Then use the client in the same way for either database:

```go
var user User
user.ID = 1
err := client.First(ctx, &user)

var found User
err = client.First(ctx, &found, sqlrud.Where("Email", sqlrud.Eq("y@example.com")))

var users []User
err = client.Find(
	ctx,
	&users,
	sqlrud.Where("Name", sqlrud.Like("Yu%")),
	sqlrud.OrderBy("ID", sqlrud.Desc),
	sqlrud.Limit(20),
)

total, err := client.Count(ctx, &User{}, sqlrud.Where("Name", sqlrud.Like("Yu%")))

newUser := User{Name: "Yusuke", Email: "y@example.com"}
err = client.Create(ctx, &newUser)
// newUser.ID now holds the generated key.

user.Name = "New Name"
affected, err := client.Update(ctx, &user)

err = client.CreateOrUpdate(ctx, &user)

affected, err = client.Delete(ctx, &user)
```

`First` loads a record by primary key. With `Where`, it loads the first record that matches instead, and the primary key must be left zero; `OrderBy` and `Offset` choose which record comes first. `First` returns `sql.ErrNoRows` when no record matches.

`Count` returns the number of records that match `Where`, or of every record without it. Only the type of the model passed to it is used.

Conditions accept field names (`Email`) or column names (`email`). Supported predicates are `Eq`, `NotEq`, `Gt`, `Gte`, `Lt`, `Lte`, `Like`, `In`, `NotIn`, `IsNull`, and `IsNotNull`.

`Create` writes the generated primary key back to the model when the model is passed as a pointer and its `auto_increment` primary key is zero. PostgreSQL uses `RETURNING`; other databases use the driver's `LastInsertId`, which fills integer keys only.

`Update` and `Delete` return the number of rows affected, so `0` tells you that no row matched.

Exported anonymous structs are treated as embedded model fields. Fields without a `db` tag use the snake_case field name as their column name, such as `CreatedAt` -> `created_at`.

## OR conditions

`Where` conditions are joined with AND. To match records that satisfy any of several conditions, wrap them in `Or`, and inside it, group conditions that must all hold with `And`:

```go
// Users whose name starts with Yu, and users with an example.com address and an ID above 100.
err := client.Find(
	ctx,
	&users,
	sqlrud.Or(
		sqlrud.Where("Name", sqlrud.Like("Yu%")),
		sqlrud.And(
			sqlrud.Where("Email", sqlrud.Like("%@example.com")),
			sqlrud.Where("ID", sqlrud.Gt(100)),
		),
	),
)
```

`Or` and `And` work wherever `Where` does, in `First`, `Find`, `Count`, `Update`, and `Delete`, and they can be nested. Each group is put in parentheses in the generated SQL, so it combines with the other conditions as written. An `Or` or `And` without conditions fails with `ErrNoConditions` instead of matching every record or none, and one given an option other than `Where`, `And`, or `Or` fails with `ErrUnsupportedOption`.

## Partial and bulk updates

`Update` writes every updatable column by default. Pass `Columns` to write only some of them. The named fields are written even when they hold the zero value.

```go
user.Name = "New Name"
affected, err := client.Update(ctx, &user, sqlrud.Columns("Name"))
```

To update every row matching a condition instead of one row by primary key, leave the primary key zero and pass `Where`. `Columns` is required in that case, so the zero values of the other fields never overwrite the matching rows.

```go
affected, err := client.Update(
	ctx,
	&User{Name: "Anonymous"},
	sqlrud.Columns("Name"),
	sqlrud.Where("Email", sqlrud.Like("%@old.example.com")),
)
```

## Raw queries

Use `Query` for joins, aggregates, CTEs, and other reads that are not represented by the model CRUD API, and `Exec` for writes. The SQL is executed exactly as provided without model metadata parsing or placeholder rebinding.

```go
type UserPost struct {
	UserID    int64  `db:"user_id"`
	PostTitle string `db:"post_title"`
}

rows, err := client.Query(ctx, `
	SELECT u.id AS user_id, p.title AS post_title
	FROM users u
	JOIN posts p ON p.user_id = u.id
	WHERE u.id = $1
`, userID)
if err != nil {
	return err
}
defer rows.Close()

var results []UserPost
for rows.Next() {
	var result UserPost
	if err := rows.StructScan(&result); err != nil {
		return err
	}
	results = append(results, result)
}
if err := rows.Err(); err != nil {
	return err
}
```

```go
result, err := client.Exec(ctx, `UPDATE users SET login_count = login_count + 1 WHERE id = $1`, userID)
```

The caller must close the returned rows. Use database-native placeholders, such as `$1` for PostgreSQL or `?` for MySQL. Query arguments should be passed separately rather than interpolated into SQL. `Query` and `Exec` also use the active transaction when called on the client passed to `Transaction`.

## Nullable columns

Use `database/sql` nullable types or pointer fields for nullable columns.

```go
type User struct {
	ID        int64           `db:"id,auto_increment,primary_key"`
	Name      sql.NullString  `db:"name"`
	Age       sql.NullInt64   `db:"age"`
	Score     sql.NullFloat64 `db:"score"`
	Active    sql.NullBool    `db:"active"`
	BirthDate sql.NullTime    `db:"birth_date"`
}
```

Go 1.22 or later also supports generic nullable values with `sql.Null[T]`.

```go
type User struct {
	ID       int64            `db:"id,auto_increment,primary_key"`
	Nickname sql.Null[string] `db:"nickname"`
	Age      sql.Null[int64]  `db:"age"`
	Active   sql.Null[bool]   `db:"active"`
}
```

You can also use pointer fields when that better fits your model.

```go
type User struct {
	ID     int64   `db:"id,auto_increment,primary_key"`
	Email  *string `db:"email"`
	Age    *int64  `db:"age"`
	Active *bool   `db:"active"`
}
```

Use `IsNull` or `IsNotNull` when filtering by `NULL`.

```go
err := client.Find(ctx, &users, sqlrud.Where("Email", sqlrud.IsNull()))
```

`Eq(nil)` generates `= ?`, so use `IsNull()` for SQL `NULL` checks.

## Transactions

Pass an anonymous function to `Transaction`. Returning an error rolls back; returning `nil` commits.

```go
err := client.Transaction(ctx, func(tx *sqlrud.Client) error {
	if err := tx.Create(ctx, &user); err != nil {
		return err
	}

	_, err := tx.Update(ctx, &profile)
	return err
})
```

If your code already manages a `*sqlx.Tx`, wrap it with `NewTx` to run sqlrud operations inside it. sqlrud never commits or rolls back a transaction it did not start.

```go
tx, err := db.BeginTxx(ctx, nil)
if err != nil {
	return err
}
defer tx.Rollback()

if err := sqlrud.NewTx(tx).Create(ctx, &user); err != nil {
	return err
}
return tx.Commit()
```

### Locking records

`ForUpdate` locks the records `First` or `Find` reads until the transaction ends, so other transactions wait to update, delete, or lock them. Use it to read a record you are about to change:

```go
err := client.Transaction(ctx, func(tx *sqlrud.Client) error {
	stock := Stock{ID: itemID}
	if err := tx.First(ctx, &stock, sqlrud.ForUpdate()); err != nil {
		return err
	}

	stock.Quantity -= ordered
	_, err := tx.Update(ctx, &stock, sqlrud.Columns("Quantity"))
	return err
})
```

`ForUpdate` needs a transaction, started by `Transaction` or wrapped with `NewTx`, because outside one the lock would end with the statement; without one, `First` and `Find` return `ErrUnsupportedOption`. It is supported on PostgreSQL and MySQL, and other dialects return `ErrUnsupportedDialect`. On MySQL, the table must use a transactional storage engine such as InnoDB, the default. MyISAM tables do not support transactions, so `ForUpdate` does not protect them.

## Tags

| `db` option | Meaning |
| --- | --- |
| `primary_key` | Primary key used by `First`, `Update`, `Delete`, and `CreateOrUpdate` |
| `auto_increment` | Omit this field on `Create` when it has the zero value |
| `readonly` | Never write this field on create or update |
| `createonly` | Write this field on create, not update |
| `updateonly` | Write this field on update, not create |
| `omitempty` | Omit this field when it has the zero value |

`primary`, `pk`, and `auto` are also accepted as aliases.

A `db` tag must name its column: write `db:"nickname,omitempty"`, not `db:",omitempty"`. sqlx scans rows by the name written in the tag, so a tag without one is rejected with `ErrInvalidIdentifier`.

## Notes

- `Update` and `Delete` require either a non-zero primary key value or explicit `Where` conditions, not both. Passing `Where` with a non-zero primary key returns `ErrPrimaryKeyWithWhere`.
- `First` with `Where` returns `ErrPrimaryKeyWithWhere` as well when the destination's primary key is set, so a key left over from an earlier read into the same struct never mixes with the conditions.
- `Update` with `Where` requires `Columns` and returns `ErrMissingColumns` without it.
- The row count returned by `Update` and `Delete` is the driver's `RowsAffected`. MySQL counts only the rows whose values changed unless the DSN sets `clientFoundRows=true`, so `0` can also mean the row already held those values.
- `Transaction` called on the client passed to another `Transaction` joins the outer transaction instead of starting a new one. Its error is returned to the outer function, and the outer function decides whether to commit or roll back.
- `Transaction` rolls back when the function returns an error, panics, or ends its goroutine with `runtime.Goexit`, as `t.FailNow` does in tests.
- `CreateOrUpdate` uses a database-native atomic upsert for PostgreSQL and MySQL. If the primary key is zero, it performs `Create`.
- `CreateOrUpdate` requires the database to enforce the relevant primary or unique key constraint. PostgreSQL uses the model primary key as the conflict target; MySQL may update on any primary or unique key conflict.
- `CreateOrUpdate` returns `ErrUnsupportedDialect` when the dialect is neither PostgreSQL nor MySQL.
- On MySQL, `Find` requires `Limit` when `Offset` is used. `First` always reads one record, so `Offset` works there without it.
- SQL identifiers come from struct metadata and are validated before query execution. For PostgreSQL and MySQL they are also quoted, so reserved words such as `order` work as table and column names. Quoted PostgreSQL identifiers are case-sensitive, so write table and column names exactly as the database stores them.

## Development

`go test ./...` runs the unit tests, which need no database.

The integration tests run the public API against real MySQL and PostgreSQL servers. PostgreSQL is tested through both lib/pq and pgx. The tests live in the nested `integration` module, so the database drivers never become dependencies of sqlrud. That module follows the current driver releases, so it needs Go 1.26 or later, while sqlrud itself still supports Go 1.22. A database is tested only when its DSN is set:

```sh
docker run -d --name sqlrud-mysql -p 3306:3306 -e MYSQL_ROOT_PASSWORD=sqlrud -e MYSQL_DATABASE=sqlrud_test mysql:8.4
docker run -d --name sqlrud-postgres -p 5432:5432 -e POSTGRES_PASSWORD=sqlrud -e POSTGRES_DB=sqlrud_test postgres:17

cd integration
export SQLRUD_TEST_MYSQL_DSN='root:sqlrud@tcp(127.0.0.1:3306)/sqlrud_test'
export SQLRUD_TEST_POSTGRES_DSN='postgres://postgres:sqlrud@127.0.0.1:5432/sqlrud_test?sslmode=disable'
go test ./...
```

The tests drop and recreate tables such as `users` and `order`, so they refuse to run unless the database name contains `test`. The MySQL user must also be allowed to create the `sqlrud_test_app` database, which the schema-qualified table test uses.
