package sqlrud

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

type reservedWordOrder struct {
	ID    int64  `db:"id,auto_increment,primary_key"`
	Order int    `db:"order"`
	Group string `db:"group"`
}

func (reservedWordOrder) TableName() string {
	return "orders"
}

type schemaQualifiedUser struct {
	ID   int64  `db:"id,auto_increment,primary_key"`
	Name string `db:"name"`
}

func (schemaQualifiedUser) TableName() string {
	return "app.users"
}

func TestDialectForDriver(t *testing.T) {
	tests := map[string]Dialect{
		"postgres":         Postgres,
		"pgx":              Postgres,
		"pgx/v5":           Postgres,
		"pq-timeouts":      Postgres,
		"cloudsqlpostgres": Postgres,
		"nrpostgres":       Postgres,
		"Postgres":         Postgres,
		"mysql":            MySQL,
		"nrmysql":          MySQL,
		"sqlite3":          dialectUnknown,
		"sqlmock":          dialectUnknown,
		"":                 dialectUnknown,
	}
	for driverName, expected := range tests {
		if actual := dialectForDriver(driverName); actual != expected {
			t.Errorf("dialectForDriver(%q) = %q, expected %q", driverName, actual, expected)
		}
	}
}

func TestDriverUnknownToSqlxStillGetsDialectPlaceholders(t *testing.T) {
	// sqlx has no bind type for pgx/v5, so placeholders used to reach PostgreSQL as "?".
	client, mock, cleanup := newMockClientWithDriver(t, "pgx/v5")
	defer cleanup()

	mock.ExpectQuery(`SELECT "id", "name", "email" FROM "users" WHERE "id" = $1 LIMIT $2`).
		WithArgs(int64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com"))

	user := testUser{ID: 1}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.Name != "Yusuke" {
		t.Fatalf("unexpected user: %+v", user)
	}
	assertExpectations(t, mock)
}

func TestWithDialectOverridesDriverName(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "otelsql-postgres-0", WithDialect(Postgres))
	defer cleanup()

	mock.ExpectExec(`INSERT INTO "users" ("id", "name", "email") VALUES ($1, $2, $3) ON CONFLICT ("id") DO UPDATE SET "name" = $4, "email" = $5`).
		WithArgs(int64(1), "Yusuke", "new@example.com", "Yusuke", "new@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestWithDialectAppliesToNewTx(t *testing.T) {
	db, mock, cleanup := newMockDB(t, "otelsql-mysql-0")
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM `users` WHERE `id` = ?").
		WithArgs(int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx returned error: %v", err)
	}
	if _, err := NewTx(tx, WithDialect(MySQL)).Delete(context.Background(), &testUser{ID: 1}); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestUnrecognizedDriverKeepsPortableSQL(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "otelsql-postgres-0")
	defer cleanup()

	mock.ExpectQuery("SELECT id, name, email FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com"))

	user := testUser{ID: 1}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}

	err := client.CreateOrUpdate(context.Background(), &user)
	if !errors.Is(err, ErrUnsupportedDialect) {
		t.Fatalf("expected ErrUnsupportedDialect, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestWithDialectPanicsOnUnsupportedDialect(t *testing.T) {
	db, _, cleanup := newMockDB(t, "sqlmock")
	defer cleanup()

	defer func() {
		if recover() == nil {
			t.Fatal("expected New to panic on an unsupported dialect")
		}
	}()
	New(db, WithDialect(Dialect("oracle")))
}

func TestNewPanicsOnNilDB(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected New to panic on a nil database")
		}
	}()
	New(nil)
}

func TestReservedWordIdentifiersAreQuoted(t *testing.T) {
	tests := map[string]string{
		"mysql":    "SELECT `id`, `order`, `group` FROM `orders` WHERE `order` > ? ORDER BY `group` ASC",
		"postgres": `SELECT "id", "order", "group" FROM "orders" WHERE "order" > $1 ORDER BY "group" ASC`,
	}
	for driverName, query := range tests {
		t.Run(driverName, func(t *testing.T) {
			client, mock, cleanup := newMockClientWithDriver(t, driverName)
			defer cleanup()

			mock.ExpectQuery(query).
				WithArgs(1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "order", "group"}).AddRow(int64(1), 2, "a"))

			var orders []reservedWordOrder
			if err := client.Find(context.Background(), &orders, Where("Order", Gt(1)), OrderBy("Group", Asc)); err != nil {
				t.Fatalf("Find returned error: %v", err)
			}
			if len(orders) != 1 || orders[0].Order != 2 || orders[0].Group != "a" {
				t.Fatalf("unexpected orders: %+v", orders)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestSchemaQualifiedTableNameIsQuotedPerPart(t *testing.T) {
	tests := map[string]string{
		"mysql":    "SELECT `id`, `name` FROM `app`.`users`",
		"postgres": `SELECT "id", "name" FROM "app"."users"`,
		"sqlmock":  "SELECT id, name FROM app.users",
	}
	for driverName, query := range tests {
		t.Run(driverName, func(t *testing.T) {
			client, mock, cleanup := newMockClientWithDriver(t, driverName)
			defer cleanup()

			mock.ExpectQuery(query).
				WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))

			var users []schemaQualifiedUser
			if err := client.Find(context.Background(), &users); err != nil {
				t.Fatalf("Find returned error: %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}
