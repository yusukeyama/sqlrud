package sqlrud

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

type testUser struct {
	ID    int64  `db:"id,auto_increment,primary_key"`
	Name  string `db:"name"`
	Email string `db:"email"`
}

func (testUser) TableName() string {
	return "users"
}

type duplicateColumnUser struct {
	ID           int64  `db:"id,primary_key"`
	Email        string `db:"email"`
	PrimaryEmail string `db:"email"`
}

type ambiguousLookupUser struct {
	ID       int64  `db:"id,primary_key"`
	Name     string `db:"full_name"`
	FullName string `db:"name"`
}

type upsertTaggedUser struct {
	ID        int64  `db:"id,primary_key"`
	Name      string `db:"name"`
	CreatedAt string `db:"created_at,createonly"`
	UpdatedAt string `db:"updated_at,updateonly"`
	Ignored   string `db:"ignored,readonly"`
	Nickname  string `db:"nickname,omitempty"`
}

func (upsertTaggedUser) TableName() string {
	return "users"
}

type membership struct {
	OrgID  int64  `db:"org_id,primary_key"`
	UserID int64  `db:"user_id,primary_key"`
	Role   string `db:"role"`
}

func (membership) TableName() string {
	return "memberships"
}

type primaryOnlyUser struct {
	ID int64 `db:"id,primary_key"`
}

func (primaryOnlyUser) TableName() string {
	return "users"
}

type untaggedUser struct {
	ID        int64
	CreatedAt string
}

func (untaggedUser) TableName() string {
	return "users"
}

type EmbeddedFields struct {
	ID        int64  `db:"id,auto_increment,primary_key"`
	CreatedAt string `db:"created_at,omitempty"`
}

type embeddedUser struct {
	*EmbeddedFields
	Name string `db:"name"`
}

func (embeddedUser) TableName() string {
	return "users"
}

type privateEmbeddedFields struct {
	ID int64 `db:"id,primary_key"`
}

type privateEmbeddedUser struct {
	privateEmbeddedFields
	Name string `db:"name"`
}

type joinedUserPost struct {
	UserID    int64  `db:"user_id"`
	PostTitle string `db:"post_title"`
}

type stringKeyUser struct {
	ID   string `db:"id,auto_increment,primary_key"`
	Name string `db:"name"`
}

func (stringKeyUser) TableName() string {
	return "users"
}

type unsignedKeyUser struct {
	ID   uint32 `db:"id,auto_increment,primary_key"`
	Name string `db:"name"`
}

func (unsignedKeyUser) TableName() string {
	return "users"
}

type smallKeyUser struct {
	ID   int8   `db:"id,auto_increment,primary_key"`
	Name string `db:"name"`
}

func (smallKeyUser) TableName() string {
	return "users"
}

func TestFirst(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com")
	mock.ExpectQuery("SELECT id, name, email FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(rows)

	user := testUser{ID: 1}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}

	if user.ID != 1 || user.Name != "Yusuke" || user.Email != "y@example.com" {
		t.Fatalf("unexpected user: %+v", user)
	}
	assertExpectations(t, mock)
}

func TestFirstRequiresPrimaryKeyValue(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	var user testUser
	if err := client.First(context.Background(), &user); !errors.Is(err, ErrMissingPrimaryValue) {
		t.Fatalf("expected ErrMissingPrimaryValue, got %v", err)
	}
}

func TestFirstScansUntaggedFieldsWithSnakeCaseNames(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "created_at"}).AddRow(int64(1), "2026-07-13")
	mock.ExpectQuery("SELECT id, created_at FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(rows)

	user := untaggedUser{ID: 1}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.CreatedAt != "2026-07-13" {
		t.Fatalf("expected CreatedAt to be scanned, got %+v", user)
	}
	assertExpectations(t, mock)
}

func TestFirstUsesFieldsFromEmbeddedStruct(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "created_at", "name"}).AddRow(int64(1), "2026-07-13", "Yusuke")
	mock.ExpectQuery("SELECT id, created_at, name FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(rows)

	user := embeddedUser{EmbeddedFields: &EmbeddedFields{ID: 1}}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.ID != 1 || user.CreatedAt != "2026-07-13" || user.Name != "Yusuke" {
		t.Fatalf("unexpected user: %+v", user)
	}
	assertExpectations(t, mock)
}

func TestFirstWithWhere(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com")
	mock.ExpectQuery("SELECT id, name, email FROM users WHERE email = ? LIMIT ?").
		WithArgs("y@example.com", 1).
		WillReturnRows(rows)

	var user testUser
	if err := client.First(context.Background(), &user, Where("Email", Eq("y@example.com"))); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.ID != 1 || user.Name != "Yusuke" {
		t.Fatalf("unexpected user: %+v", user)
	}
	assertExpectations(t, mock)
}

func TestFirstWithWhereOrdersAndSkips(t *testing.T) {
	// MySQL rejects OFFSET without LIMIT, which First always adds.
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(3), "Yuki", "yuki@example.com")
	mock.ExpectQuery("SELECT `id`, `name`, `email` FROM `users` WHERE (`name` LIKE ? OR `email` LIKE ?) ORDER BY `id` DESC LIMIT ? OFFSET ?").
		WithArgs("Yu%", "yu%", 1, 2).
		WillReturnRows(rows)

	var user testUser
	err := client.First(
		context.Background(),
		&user,
		Or(Where("Name", Like("Yu%")), Where("Email", Like("yu%"))),
		OrderBy("ID", Desc),
		Offset(2),
	)
	if err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.ID != 3 {
		t.Fatalf("unexpected user: %+v", user)
	}
	assertExpectations(t, mock)
}

func TestFirstWithWhereRequiresZeroPrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	// A key left over from an earlier read into the same struct must not narrow or replace the conditions.
	user := testUser{ID: 1}
	if err := client.First(context.Background(), &user, Where("Email", Eq("y@example.com"))); !errors.Is(err, ErrPrimaryKeyWithWhere) {
		t.Fatalf("expected ErrPrimaryKeyWithWhere, got %v", err)
	}
	// One field of a composite key is set as well.
	member := membership{OrgID: 1}
	if err := client.First(context.Background(), &member, Where("Role", Eq("admin"))); !errors.Is(err, ErrPrimaryKeyWithWhere) {
		t.Fatalf("expected ErrPrimaryKeyWithWhere for a partial composite key, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestFirstWithWhereNeedsNoPrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	// joinedUserPost has no primary key, which only reading by key needs.
	rows := sqlmock.NewRows([]string{"user_id", "post_title"}).AddRow(int64(1), "Hello")
	mock.ExpectQuery("SELECT user_id, post_title FROM joined_user_posts WHERE user_id = ? LIMIT ?").
		WithArgs(1, 1).
		WillReturnRows(rows)

	var row joinedUserPost
	if err := client.First(context.Background(), &row, Where("UserID", Eq(1))); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if row.PostTitle != "Hello" {
		t.Fatalf("unexpected row: %+v", row)
	}
	if err := client.First(context.Background(), &joinedUserPost{}); !errors.Is(err, ErrMissingPrimaryKey) {
		t.Fatalf("expected ErrMissingPrimaryKey without Where, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestFirstRejectsOptionsItWouldIgnore(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	tests := []struct {
		name    string
		user    testUser
		options []QueryOption
	}{
		{"Limit", testUser{}, []QueryOption{Where("Name", Eq("a")), Limit(1)}},
		{"Columns", testUser{}, []QueryOption{Where("Name", Eq("a")), Columns("Name")}},
		// Without Where, First reads the record the key identifies, so there is nothing to order or skip.
		{"OrderBy with a key", testUser{ID: 1}, []QueryOption{OrderBy("ID", Desc)}},
		{"Offset with a key", testUser{ID: 1}, []QueryOption{Offset(1)}},
		{"OrderBy without a key", testUser{}, []QueryOption{OrderBy("ID", Desc)}},
	}
	for _, test := range tests {
		user := test.user
		if err := client.First(context.Background(), &user, test.options...); !errors.Is(err, ErrUnsupportedOption) {
			t.Errorf("%s: expected ErrUnsupportedOption, got %v", test.name, err)
		}
	}
	assertExpectations(t, mock)
}

func TestModelRejectsUnexportedEmbeddedStruct(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	user := privateEmbeddedUser{privateEmbeddedFields: privateEmbeddedFields{ID: 1}}
	err := client.First(context.Background(), &user)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("expected ErrInvalidModel, got %v", err)
	}
}

func TestFind(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"}).
		AddRow(int64(2), "Yusuke", "y@example.com").
		AddRow(int64(3), "Yuki", "yuki@example.com")
	mock.ExpectQuery("SELECT id, name, email FROM users WHERE name LIKE ? ORDER BY id DESC LIMIT ?").
		WithArgs("Yu%", 10).
		WillReturnRows(rows)

	var users []testUser
	if err := client.Find(context.Background(), &users, Where("Name", Like("Yu%")), OrderBy("ID", Desc), Limit(10)); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}

	if len(users) != 2 {
		t.Fatalf("expected 2 users, got %d", len(users))
	}
	assertExpectations(t, mock)
}

func TestFindRejectsMySQLOffsetWithoutLimit(t *testing.T) {
	client, _, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	var users []testUser
	err := client.Find(context.Background(), &users, Offset(10))
	if !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("expected ErrUnsupportedOption, got %v", err)
	}
}

func TestFindAllowsMySQLLimitWithOffset(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"})
	mock.ExpectQuery("SELECT `id`, `name`, `email` FROM `users` LIMIT ? OFFSET ?").
		WithArgs(20, 10).
		WillReturnRows(rows)

	var users []testUser
	if err := client.Find(context.Background(), &users, Limit(20), Offset(10)); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestFindAllowsPostgresOffsetWithoutLimit(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	rows := sqlmock.NewRows([]string{"id", "name", "email"})
	mock.ExpectQuery(`SELECT "id", "name", "email" FROM "users" OFFSET $1`).
		WithArgs(10).
		WillReturnRows(rows)

	var users []testUser
	if err := client.Find(context.Background(), &users, Offset(10)); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCount(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectQuery("SELECT COUNT(*) FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(3)))
	mock.ExpectQuery("SELECT COUNT(*) FROM users WHERE name LIKE ? AND (id < ? OR email IS NULL)").
		WithArgs("Yu%", 10).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))

	total, err := client.Count(context.Background(), &testUser{})
	if err != nil || total != 3 {
		t.Fatalf("expected 3 records, got %d and error %v", total, err)
	}
	matching, err := client.Count(context.Background(), &testUser{}, Where("Name", Like("Yu%")), Or(Where("ID", Lt(10)), Where("Email", IsNull())))
	if err != nil || matching != 1 {
		t.Fatalf("expected 1 matching record, got %d and error %v", matching, err)
	}
	assertExpectations(t, mock)
}

func TestCountUsesOnlyTheModelType(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	// Neither the key nor any other field value becomes a condition, and a struct value works too.
	mock.ExpectQuery(`SELECT COUNT(*) FROM "users" WHERE "name" = $1`).
		WithArgs("Yusuke").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(2)))

	count, err := client.Count(context.Background(), testUser{ID: 1, Email: "y@example.com"}, Where("Name", Eq("Yusuke")))
	if err != nil || count != 2 {
		t.Fatalf("expected 2 records, got %d and error %v", count, err)
	}
	assertExpectations(t, mock)
}

func TestCountAcceptsOnlyConditions(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	options := map[string]QueryOption{
		"OrderBy":   OrderBy("ID", Asc),
		"Limit":     Limit(1),
		"Offset":    Offset(1),
		"Columns":   Columns("Name"),
		"ForUpdate": ForUpdate(),
	}
	for name, option := range options {
		if _, err := client.Count(context.Background(), &testUser{}, option); !errors.Is(err, ErrUnsupportedOption) {
			t.Errorf("%s: expected ErrUnsupportedOption, got %v", name, err)
		}
	}
	assertExpectations(t, mock)
}

func TestCountRejectsInvalidModel(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var nilUser *testUser
	models := map[string]any{
		"nil":              nil,
		"nil pointer":      nilUser,
		"pointer to slice": &[]testUser{},
	}
	for name, model := range models {
		if _, err := client.Count(context.Background(), model); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("%s: expected ErrInvalidModel, got %v", name, err)
		}
	}
	assertExpectations(t, mock)
}

func TestQueryExecutesSQLExactlyAsProvided(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	query := "SELECT u.id AS user_id, p.title AS post_title FROM users u JOIN posts p ON p.user_id = u.id WHERE u.id = $1 AND p.metadata ? $2"
	rows := sqlmock.NewRows([]string{"user_id", "post_title"}).AddRow(int64(1), "First post")
	mock.ExpectQuery(query).
		WithArgs(int64(1), "published").
		WillReturnRows(rows)

	queryRows, err := client.Query(context.Background(), query, int64(1), "published")
	if err != nil {
		t.Fatalf("Query returned error: %v", err)
	}
	defer queryRows.Close()

	if !queryRows.Next() {
		t.Fatal("expected one row")
	}
	var result joinedUserPost
	if err := queryRows.StructScan(&result); err != nil {
		t.Fatalf("StructScan returned error: %v", err)
	}
	if result.UserID != 1 || result.PostTitle != "First post" {
		t.Fatalf("unexpected query result: %+v", result)
	}
	if queryRows.Next() {
		t.Fatal("expected only one row")
	}
	if err := queryRows.Err(); err != nil {
		t.Fatalf("rows returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestQueryUsesTransaction(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT name FROM users WHERE id = ?").
		WithArgs(int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Yusuke"))
	mock.ExpectCommit()

	err := client.Transaction(context.Background(), func(tx *Client) error {
		rows, err := tx.Query(context.Background(), "SELECT name FROM users WHERE id = ?", int64(1))
		if err != nil {
			return err
		}
		defer rows.Close()

		if !rows.Next() {
			return errors.New("expected one row")
		}
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if name != "Yusuke" {
			return errors.New("unexpected name")
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatalf("Transaction returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreate(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 1 {
		t.Fatalf("expected generated ID 1 to be written back, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateWritesBackLastInsertID(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	mock.ExpectExec("INSERT INTO `users` (`name`, `email`) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(42, 1))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 42 {
		t.Fatalf("expected generated ID 42 to be written back, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateWritesBackPostgresReturningKey(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectQuery(`INSERT INTO "users" ("name", "email") VALUES ($1, $2) RETURNING "id"`).
		WithArgs("Yusuke", "y@example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(int64(42)))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 42 {
		t.Fatalf("expected generated ID 42 to be written back, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateWritesBackNonIntegerPostgresKey(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectQuery(`INSERT INTO "users" ("name") VALUES ($1) RETURNING "id"`).
		WithArgs("Yusuke").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("7f1c0e0a-0000-4000-8000-000000000001"))

	user := stringKeyUser{Name: "Yusuke"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != "7f1c0e0a-0000-4000-8000-000000000001" {
		t.Fatalf("expected generated key to be written back, got %q", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateKeepsExplicitPrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectExec(`INSERT INTO "users" ("id", "name", "email") VALUES ($1, $2, $3)`).
		WithArgs(int64(7), "Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 7, Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 7 {
		t.Fatalf("expected explicit ID 7 to be kept, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateAcceptsNonPointerModel(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	// A struct value cannot receive the generated key, so no RETURNING clause is added.
	mock.ExpectExec(`INSERT INTO "users" ("name", "email") VALUES ($1, $2)`).
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := client.Create(context.Background(), testUser{Name: "Yusuke", Email: "y@example.com"}); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateSucceedsWhenPostgresReturnsNoRow(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectQuery(`INSERT INTO "users" ("name", "email") VALUES ($1, $2) RETURNING "id"`).
		WithArgs("Yusuke", "y@example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 0 {
		t.Fatalf("expected ID to stay zero, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateSucceedsWhenDriverHasNoLastInsertID(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewErrorResult(errors.New("LastInsertId is not supported by this driver")))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.ID != 0 {
		t.Fatalf("expected ID to stay zero, got %d", user.ID)
	}
	assertExpectations(t, mock)
}

func TestCreateWritesBackOnlyKeysTheFieldCanHold(t *testing.T) {
	t.Run("unsigned field", func(t *testing.T) {
		client, mock, cleanup := newMockClient(t)
		defer cleanup()

		mock.ExpectExec("INSERT INTO users (name) VALUES (?)").
			WithArgs("Yusuke").
			WillReturnResult(sqlmock.NewResult(42, 1))

		user := unsignedKeyUser{Name: "Yusuke"}
		if err := client.Create(context.Background(), &user); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if user.ID != 42 {
			t.Fatalf("expected generated ID 42 to be written back, got %d", user.ID)
		}
		assertExpectations(t, mock)
	})

	t.Run("overflowing field", func(t *testing.T) {
		client, mock, cleanup := newMockClient(t)
		defer cleanup()

		mock.ExpectExec("INSERT INTO users (name) VALUES (?)").
			WithArgs("Yusuke").
			WillReturnResult(sqlmock.NewResult(300, 1))

		user := smallKeyUser{Name: "Yusuke"}
		if err := client.Create(context.Background(), &user); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if user.ID != 0 {
			t.Fatalf("expected ID to stay zero because 300 overflows int8, got %d", user.ID)
		}
		assertExpectations(t, mock)
	})

	t.Run("non-integer field", func(t *testing.T) {
		client, mock, cleanup := newMockClient(t)
		defer cleanup()

		mock.ExpectExec("INSERT INTO users (name) VALUES (?)").
			WithArgs("Yusuke").
			WillReturnResult(sqlmock.NewResult(42, 1))

		user := stringKeyUser{Name: "Yusuke"}
		if err := client.Create(context.Background(), &user); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if user.ID != "" {
			t.Fatalf("expected ID to stay empty, got %q", user.ID)
		}
		assertExpectations(t, mock)
	})
}

func TestCreateHandlesNilEmbeddedStructPointer(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO users (name) VALUES (?)").
		WithArgs("Yusuke").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := embeddedUser{Name: "Yusuke"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if user.EmbeddedFields == nil || user.ID != 1 {
		t.Fatalf("expected generated ID 1 to be written into the embedded struct, got %+v", user.EmbeddedFields)
	}
	assertExpectations(t, mock)
}

func TestCreateFailureLeavesModelUntouched(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	expectedErr := errors.New("insert failed")
	mock.ExpectQuery(`INSERT INTO "users" ("name") VALUES ($1) RETURNING "id"`).
		WithArgs("Yusuke").
		WillReturnError(expectedErr)

	user := embeddedUser{Name: "Yusuke"}
	if err := client.Create(context.Background(), &user); !errors.Is(err, expectedErr) {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}
	if user.EmbeddedFields != nil {
		t.Fatalf("expected the embedded struct to stay nil, got %+v", user.EmbeddedFields)
	}
	assertExpectations(t, mock)
}

func TestUpdate(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET name = ?, email = ? WHERE id = ?").
		WithArgs("Yusuke", "new@example.com", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	affected, err := client.Update(context.Background(), &user)
	if err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	if affected != 1 {
		t.Fatalf("expected 1 row affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestUpdateReportsWhenNoRowMatches(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET name = ?, email = ? WHERE id = ?").
		WithArgs("Yusuke", "new@example.com", int64(404)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	user := testUser{ID: 404, Name: "Yusuke", Email: "new@example.com"}
	affected, err := client.Update(context.Background(), &user)
	if err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	if affected != 0 {
		t.Fatalf("expected 0 rows affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestUpdateReturnsRowsAffectedError(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("RowsAffected is not supported by this driver")
	mock.ExpectExec("UPDATE users SET name = ?, email = ? WHERE id = ?").
		WithArgs("Yusuke", "new@example.com", int64(1)).
		WillReturnResult(sqlmock.NewErrorResult(expectedErr))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	if _, err := client.Update(context.Background(), &user); !errors.Is(err, expectedErr) {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}
	assertExpectations(t, mock)
}

func TestUpdateRejectsUnsupportedMutationOption(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	_, err := client.Update(context.Background(), &user, Limit(1))
	if !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("expected ErrUnsupportedOption, got %v", err)
	}
}

func TestUpdateRequiresPrimaryKeyOrWhere(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	_, err := client.Update(context.Background(), &testUser{Name: "Yusuke", Email: "new@example.com"})
	if !errors.Is(err, ErrMissingWhere) {
		t.Fatalf("expected ErrMissingWhere, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateWithWhereRequiresColumns(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	// Without Columns this would set email to "" on every matching row.
	_, err := client.Update(context.Background(), &testUser{Name: "Archived"}, Where("Email", Like("%@old.example.com")))
	if !errors.Is(err, ErrMissingColumns) {
		t.Fatalf("expected ErrMissingColumns, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateWithWhereWritesOnlyNamedColumns(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET name = ? WHERE email LIKE ?").
		WithArgs("Archived", "%@old.example.com").
		WillReturnResult(sqlmock.NewResult(0, 3))

	affected, err := client.Update(context.Background(), &testUser{Name: "Archived"}, Columns("Name"), Where("Email", Like("%@old.example.com")))
	if err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	if affected != 3 {
		t.Fatalf("expected 3 rows affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestUpdateColumnsByPrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET name = ? WHERE id = ?").
		WithArgs("New Name", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 1, Name: "New Name"}
	if _, err := client.Update(context.Background(), &user, Columns("Name")); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateColumnsWritesZeroValueOfOmitEmptyField(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET nickname = ? WHERE id = ?").
		WithArgs("", int64(7)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := upsertTaggedUser{ID: 7}
	if _, err := client.Update(context.Background(), &user, Columns("Nickname")); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateColumnsAcceptsColumnNamesAndIgnoresDuplicates(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET email = ?, name = ? WHERE id = ?").
		WithArgs("new@example.com", "Yusuke", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	if _, err := client.Update(context.Background(), &user, Columns("email", "Name"), Columns("Email")); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateColumnsRejectsUnknownField(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1, Name: "Yusuke"}
	_, err := client.Update(context.Background(), &user, Columns("Nickname"))
	if !errors.Is(err, ErrUnknownField) {
		t.Fatalf("expected ErrUnknownField, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateColumnsRejectsFieldsUpdateMustNotWrite(t *testing.T) {
	for _, field := range []string{"ID", "CreatedAt", "Ignored"} {
		t.Run(field, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			user := upsertTaggedUser{ID: 7, Name: "Yusuke"}
			_, err := client.Update(context.Background(), &user, Columns(field))
			if !errors.Is(err, ErrColumnNotUpdatable) {
				t.Fatalf("expected ErrColumnNotUpdatable, got %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestColumnsRequiresAtLeastOneField(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1, Name: "Yusuke"}
	_, err := client.Update(context.Background(), &user, Columns())
	if !errors.Is(err, ErrNoColumns) {
		t.Fatalf("expected ErrNoColumns, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateRejectsPrimaryKeyWithWhere(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	_, err := client.Update(context.Background(), &user, Columns("Name"), Where("Email", Eq("old@example.com")))
	if !errors.Is(err, ErrPrimaryKeyWithWhere) {
		t.Fatalf("expected ErrPrimaryKeyWithWhere, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateQuotesIdentifiers(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectExec(`UPDATE "users" SET "name" = $1, "email" = $2 WHERE "id" = $3`).
		WithArgs("Yusuke", "new@example.com", int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	if _, err := client.Update(context.Background(), &user); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdateUsesPostgresAtomicUpsert(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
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

func TestCreateOrUpdateUsesMySQLAtomicUpsert(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	mock.ExpectExec("INSERT INTO `users` (`id`, `name`, `email`) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE `name` = ?, `email` = ?").
		WithArgs(int64(1), "Yusuke", "new@example.com", "Yusuke", "new@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := testUser{ID: 1, Name: "Yusuke", Email: "new@example.com"}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdateCreatesWhenPrimaryKeyIsZero(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdateRejectsUnsupportedDialect(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1, Name: "Yusuke", Email: "y@example.com"}
	err := client.CreateOrUpdate(context.Background(), &user)
	if !errors.Is(err, ErrUnsupportedDialect) {
		t.Fatalf("expected ErrUnsupportedDialect, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdateHonorsColumnWriteOptions(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectExec(`INSERT INTO "users" ("id", "name", "created_at") VALUES ($1, $2, $3) ON CONFLICT ("id") DO UPDATE SET "name" = $4, "updated_at" = $5`).
		WithArgs(int64(7), "Yusuke", "created", "Yusuke", "updated").
		WillReturnResult(sqlmock.NewResult(1, 1))

	user := upsertTaggedUser{
		ID:        7,
		Name:      "Yusuke",
		CreatedAt: "created",
		UpdatedAt: "updated",
		Ignored:   "ignored",
	}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdatePostgresCompositePrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectExec(`INSERT INTO "memberships" ("org_id", "user_id", "role") VALUES ($1, $2, $3) ON CONFLICT ("org_id", "user_id") DO UPDATE SET "role" = $4`).
		WithArgs(int64(10), int64(20), "owner", "owner").
		WillReturnResult(sqlmock.NewResult(1, 1))

	model := membership{OrgID: 10, UserID: 20, Role: "owner"}
	if err := client.CreateOrUpdate(context.Background(), &model); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdatePostgresDoesNothingWhenNoUpdateColumns(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectExec(`INSERT INTO "users" ("id") VALUES ($1) ON CONFLICT ("id") DO NOTHING`).
		WithArgs(int64(1)).
		WillReturnResult(sqlmock.NewResult(1, 0))

	user := primaryOnlyUser{ID: 1}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateOrUpdateMySQLNoOpWhenNoUpdateColumns(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	mock.ExpectExec("INSERT INTO `users` (`id`) VALUES (?) ON DUPLICATE KEY UPDATE `id` = `id`").
		WithArgs(int64(1)).
		WillReturnResult(sqlmock.NewResult(1, 0))

	user := primaryOnlyUser{ID: 1}
	if err := client.CreateOrUpdate(context.Background(), &user); err != nil {
		t.Fatalf("CreateOrUpdate returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestDelete(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("DELETE FROM users WHERE id = ?").
		WithArgs(int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	user := testUser{ID: 1}
	affected, err := client.Delete(context.Background(), &user)
	if err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if affected != 1 {
		t.Fatalf("expected 1 row affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestDeleteReportsWhenNoRowMatches(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("DELETE FROM users WHERE id = ?").
		WithArgs(int64(404)).
		WillReturnResult(sqlmock.NewResult(0, 0))

	affected, err := client.Delete(context.Background(), &testUser{ID: 404})
	if err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if affected != 0 {
		t.Fatalf("expected 0 rows affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestDeleteRejectsUnsupportedMutationOption(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	user := testUser{ID: 1}
	_, err := client.Delete(context.Background(), &user, OrderBy("ID", Desc))
	if !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("expected ErrUnsupportedOption, got %v", err)
	}
}

func TestDeleteRejectsColumns(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	_, err := client.Delete(context.Background(), &testUser{ID: 1}, Columns("Name"))
	if !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("expected ErrUnsupportedOption, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestDeleteRequiresPrimaryKeyOrWhere(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	_, err := client.Delete(context.Background(), &testUser{})
	if !errors.Is(err, ErrMissingWhere) {
		t.Fatalf("expected ErrMissingWhere, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestDeleteAllowsWhereOption(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("DELETE FROM users WHERE email = ?").
		WithArgs("y@example.com").
		WillReturnResult(sqlmock.NewResult(0, 2))

	var user testUser
	affected, err := client.Delete(context.Background(), &user, Where("Email", Eq("y@example.com")))
	if err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	if affected != 2 {
		t.Fatalf("expected 2 rows affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestDeleteRejectsPartialCompositePrimaryKeyWithWhere(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	_, err := client.Delete(context.Background(), &membership{OrgID: 1}, Where("Role", Eq("guest")))
	if !errors.Is(err, ErrPrimaryKeyWithWhere) {
		t.Fatalf("expected ErrPrimaryKeyWithWhere, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestDeleteQuotesIdentifiers(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "mysql")
	defer cleanup()

	mock.ExpectExec("DELETE FROM `memberships` WHERE `org_id` = ? AND `user_id` = ?").
		WithArgs(int64(10), int64(20)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if _, err := client.Delete(context.Background(), &membership{OrgID: 10, UserID: 20}); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestUpdateAndDeleteWithOr(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("UPDATE users SET name = ? WHERE (email = ? OR email = ?)").
		WithArgs("Anonymous", "a@example.com", "b@example.com").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("DELETE FROM users WHERE (email = ? OR email = ?)").
		WithArgs("a@example.com", "b@example.com").
		WillReturnResult(sqlmock.NewResult(0, 2))

	// One Or serves both calls.
	either := Or(Where("Email", Eq("a@example.com")), Where("Email", Eq("b@example.com")))
	affected, err := client.Update(context.Background(), &testUser{Name: "Anonymous"}, Columns("Name"), either)
	if err != nil || affected != 2 {
		t.Fatalf("Update: expected 2 rows affected, got %d and error %v", affected, err)
	}
	affected, err = client.Delete(context.Background(), &testUser{}, either)
	if err != nil || affected != 2 {
		t.Fatalf("Delete: expected 2 rows affected, got %d and error %v", affected, err)
	}
	assertExpectations(t, mock)
}

func TestUpdateAndDeleteRejectForUpdate(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	// UPDATE and DELETE lock the rows they change without it.
	if _, err := client.Update(context.Background(), &testUser{ID: 1, Name: "Yusuke"}, ForUpdate()); !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("Update: expected ErrUnsupportedOption, got %v", err)
	}
	if _, err := client.Delete(context.Background(), &testUser{ID: 1}, ForUpdate()); !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("Delete: expected ErrUnsupportedOption, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestExecExecutesSQLExactlyAsProvided(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	query := "UPDATE users SET login_count = login_count + 1 WHERE id = $1 AND metadata ? $2"
	mock.ExpectExec(query).
		WithArgs(int64(1), "active").
		WillReturnResult(sqlmock.NewResult(0, 1))

	result, err := client.Exec(context.Background(), query, int64(1), "active")
	if err != nil {
		t.Fatalf("Exec returned error: %v", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		t.Fatalf("RowsAffected returned error: %v", err)
	}
	if affected != 1 {
		t.Fatalf("expected 1 row affected, got %d", affected)
	}
	assertExpectations(t, mock)
}

func TestExecUsesTransaction(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectExec("UPDATE users SET login_count = login_count + 1 WHERE id = ?").
		WithArgs(int64(1)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err := client.Transaction(context.Background(), func(tx *Client) error {
		_, err := tx.Exec(context.Background(), "UPDATE users SET login_count = login_count + 1 WHERE id = ?", int64(1))
		return err
	})
	if err != nil {
		t.Fatalf("Transaction returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestNewTxRunsQueriesInsideCallerTransaction(t *testing.T) {
	db, mock, cleanup := newMockDB(t, "mysql")
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `users` (`name`, `email`) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(5, 1))
	mock.ExpectQuery("SELECT `id`, `name`, `email` FROM `users` WHERE `id` = ? LIMIT ?").
		WithArgs(int64(5), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(5), "Yusuke", "y@example.com"))
	mock.ExpectCommit()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx returned error: %v", err)
	}
	client := NewTx(tx)

	user := testUser{Name: "Yusuke", Email: "y@example.com"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	loaded := testUser{ID: user.ID}
	if err := client.First(context.Background(), &loaded); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if loaded.Email != "y@example.com" {
		t.Fatalf("unexpected user: %+v", loaded)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestNewTxKeepsCallerMapper(t *testing.T) {
	db, mock, cleanup := newMockDB(t, "sqlmock")
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id, created_at FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(int64(1), "2026-07-13"))
	mock.ExpectRollback()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx returned error: %v", err)
	}
	callerMapper := tx.Mapper
	client := NewTx(tx)

	user := untaggedUser{ID: 1}
	if err := client.First(context.Background(), &user); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if user.CreatedAt != "2026-07-13" {
		t.Fatalf("expected CreatedAt to be scanned with the snake_case mapping, got %+v", user)
	}
	if tx.Mapper != callerMapper {
		t.Fatal("NewTx must not replace the caller's mapper")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestNewTxTransactionJoinsCallerTransaction(t *testing.T) {
	db, mock, cleanup := newMockDB(t, "sqlmock")
	defer cleanup()

	// sqlrud must neither commit nor roll back a transaction the caller owns.
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectRollback()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx returned error: %v", err)
	}

	expectedErr := errors.New("stop")
	err = NewTx(tx).Transaction(context.Background(), func(inner *Client) error {
		if err := inner.Create(context.Background(), &testUser{Name: "Yusuke", Email: "y@example.com"}); err != nil {
			return err
		}
		return expectedErr
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestNewTxPanicsOnNilTransaction(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected NewTx to panic on a nil transaction")
		}
	}()
	NewTx(nil)
}

func TestNestedTransactionJoinsOuterTransaction(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("stop")
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectRollback()

	err := client.Transaction(context.Background(), func(tx *Client) error {
		if err := tx.Transaction(context.Background(), func(inner *Client) error {
			return inner.Create(context.Background(), &testUser{Name: "Yusuke", Email: "y@example.com"})
		}); err != nil {
			return err
		}
		return expectedErr
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected rollback error %v, got %v", expectedErr, err)
	}
	assertExpectations(t, mock)
}

func TestTransactionRollsBackOnError(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("stop")
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectRollback()

	err := client.Transaction(context.Background(), func(tx *Client) error {
		if err := tx.Create(context.Background(), &testUser{Name: "Yusuke", Email: "y@example.com"}); err != nil {
			return err
		}
		return expectedErr
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected rollback error %v, got %v", expectedErr, err)
	}
	assertExpectations(t, mock)
}

func TestTransactionRollsBackOnPanic(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO users (name, email) VALUES (?, ?)").
		WithArgs("Yusuke", "y@example.com").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectRollback()

	defer func() {
		recovered := recover()
		if recovered != "stop" {
			t.Fatalf("expected panic %q, got %v", "stop", recovered)
		}
		assertExpectations(t, mock)
	}()

	_ = client.Transaction(context.Background(), func(tx *Client) error {
		if err := tx.Create(context.Background(), &testUser{Name: "Yusuke", Email: "y@example.com"}); err != nil {
			return err
		}
		panic("stop")
	})
}

func TestTransactionRollsBackOnGoexit(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectRollback()

	// t.FailNow, and so t.Fatal and testify's require, end the goroutine with runtime.Goexit,
	// which is neither a returned error nor a panic.
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.Transaction(context.Background(), func(tx *Client) error {
			runtime.Goexit()
			return nil
		})
	}()
	<-done

	assertExpectations(t, mock)
}

func TestTransactionReturnsCommitError(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("commit failed")
	mock.ExpectBegin()
	mock.ExpectCommit().WillReturnError(expectedErr)

	err := client.Transaction(context.Background(), func(tx *Client) error {
		return nil
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}
	assertExpectations(t, mock)
}

func TestTransactionJoinsRollbackErrorWithCallbackError(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("stop")
	rollbackErr := errors.New("rollback failed")
	mock.ExpectBegin()
	mock.ExpectRollback().WillReturnError(rollbackErr)

	err := client.Transaction(context.Background(), func(tx *Client) error {
		return expectedErr
	})
	if !errors.Is(err, expectedErr) || !errors.Is(err, rollbackErr) {
		t.Fatalf("expected both %v and %v, got %v", expectedErr, rollbackErr, err)
	}
	assertExpectations(t, mock)
}

func TestTransactionReturnsBeginError(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	expectedErr := errors.New("begin failed")
	mock.ExpectBegin().WillReturnError(expectedErr)

	called := false
	err := client.Transaction(context.Background(), func(tx *Client) error {
		called = true
		return nil
	})
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected %v, got %v", expectedErr, err)
	}
	if called {
		t.Fatal("the callback must not run when the transaction cannot begin")
	}
	assertExpectations(t, mock)
}

func TestTransactionRejectsNilFunction(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	if err := client.Transaction(context.Background(), nil); err == nil {
		t.Fatal("expected an error for a nil transaction function")
	}
	assertExpectations(t, mock)
}

func TestForUpdateLocksRecordsInsideTransaction(t *testing.T) {
	tests := []struct {
		driver string
		first  string
		find   string
	}{
		{
			"postgres",
			`SELECT "id", "name", "email" FROM "users" WHERE "id" = $1 LIMIT $2 FOR UPDATE`,
			`SELECT "id", "name", "email" FROM "users" WHERE "name" = $1 ORDER BY "id" ASC LIMIT $2 OFFSET $3 FOR UPDATE`,
		},
		{
			"mysql",
			"SELECT `id`, `name`, `email` FROM `users` WHERE `id` = ? LIMIT ? FOR UPDATE",
			"SELECT `id`, `name`, `email` FROM `users` WHERE `name` = ? ORDER BY `id` ASC LIMIT ? OFFSET ? FOR UPDATE",
		},
	}
	for _, test := range tests {
		t.Run(test.driver, func(t *testing.T) {
			client, mock, cleanup := newMockClientWithDriver(t, test.driver)
			defer cleanup()

			columns := []string{"id", "name", "email"}
			mock.ExpectBegin()
			mock.ExpectQuery(test.first).
				WithArgs(int64(1), 1).
				WillReturnRows(sqlmock.NewRows(columns).AddRow(int64(1), "Yusuke", "y@example.com"))
			mock.ExpectQuery(test.find).
				WithArgs("Yusuke", 10, 20).
				WillReturnRows(sqlmock.NewRows(columns))
			mock.ExpectCommit()

			err := client.Transaction(context.Background(), func(tx *Client) error {
				user := testUser{ID: 1}
				if err := tx.First(context.Background(), &user, ForUpdate()); err != nil {
					return err
				}
				var users []testUser
				return tx.Find(context.Background(), &users, Where("Name", Eq("Yusuke")), OrderBy("ID", Asc), Limit(10), Offset(20), ForUpdate())
			})
			if err != nil {
				t.Fatalf("Transaction returned error: %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestForUpdateWorksInCallerTransaction(t *testing.T) {
	db, mock, cleanup := newMockDB(t, "postgres")
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT "id", "name", "email" FROM "users" WHERE "email" = $1 LIMIT $2 FOR UPDATE`).
		WithArgs("y@example.com", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com"))
	mock.ExpectRollback()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx returned error: %v", err)
	}
	var user testUser
	if err := NewTx(tx).First(context.Background(), &user, Where("Email", Eq("y@example.com")), ForUpdate()); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestForUpdateRequiresTransaction(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	// Outside a transaction the lock would end with the statement, before the caller could rely on it.
	user := testUser{ID: 1}
	if err := client.First(context.Background(), &user, ForUpdate()); !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("First: expected ErrUnsupportedOption, got %v", err)
	}
	var users []testUser
	if err := client.Find(context.Background(), &users, ForUpdate()); !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("Find: expected ErrUnsupportedOption, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestForUpdateRejectsUnknownDialect(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectBegin()
	mock.ExpectRollback()

	err := client.Transaction(context.Background(), func(tx *Client) error {
		return tx.First(context.Background(), &testUser{ID: 1}, ForUpdate())
	})
	if !errors.Is(err, ErrUnsupportedDialect) {
		t.Fatalf("expected ErrUnsupportedDialect, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestModelRejectsDuplicateColumn(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	err := client.Create(context.Background(), &duplicateColumnUser{ID: 1})
	if !errors.Is(err, ErrDuplicateColumn) {
		t.Fatalf("expected ErrDuplicateColumn, got %v", err)
	}
}

func TestModelRejectsAmbiguousFieldLookup(t *testing.T) {
	client, _, cleanup := newMockClient(t)
	defer cleanup()

	err := client.Create(context.Background(), &ambiguousLookupUser{ID: 1})
	if !errors.Is(err, ErrAmbiguousField) {
		t.Fatalf("expected ErrAmbiguousField, got %v", err)
	}
}

func newMockClient(t *testing.T) (*Client, sqlmock.Sqlmock, func()) {
	return newMockClientWithDriver(t, "sqlmock")
}

func newMockClientWithDriver(t *testing.T, driverName string, options ...Option) (*Client, sqlmock.Sqlmock, func()) {
	t.Helper()

	db, mock, cleanup := newMockDB(t, driverName)
	return New(db, options...), mock, cleanup
}

func newMockDB(t *testing.T, driverName string) (*sqlx.DB, sqlmock.Sqlmock, func()) {
	t.Helper()

	// Compare SQL for equality. sqlmock's default matcher treats the expectation as an unanchored
	// regexp, which would accept a statement with extra clauses around the expected text.
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}

	sqlxDB := sqlx.NewDb(db, driverName)
	cleanup := func() {
		_ = sqlxDB.Close()
	}
	return sqlxDB, mock, cleanup
}

func assertExpectations(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}
