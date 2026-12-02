package sqlrud

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

type optionsOnlyTagUser struct {
	ID       int64  `db:"id,auto_increment,primary_key"`
	Nickname string `db:",omitempty"`
}

type emptyTagUser struct {
	ID       int64  `db:"id,auto_increment,primary_key"`
	Nickname string `db:""`
}

type paddedTagUser struct {
	ID       int64  `db:"id,auto_increment,primary_key"`
	Nickname string `db:" nickname"`
}

type compatTagUser struct {
	ID       int64  `db:"id,auto_increment,primary_key"`
	Nickname string `sqlrud:"omitempty"`
	Secret   string `sqlrud:"-"`
	Internal string `db:"-"`
}

func (compatTagUser) TableName() string {
	return "users"
}

type invalidTableUser struct {
	ID int64 `db:"id,primary_key"`
}

func (invalidTableUser) TableName() string {
	return "users; DROP TABLE users"
}

type invalidColumnUser struct {
	ID   int64  `db:"id,primary_key"`
	Name string `db:"name) VALUES (1); --"`
}

type doubleQuotedColumnUser struct {
	ID   int64  `db:"id,primary_key"`
	Name string `db:"na\"me"`
}

type backtickedColumnUser struct {
	ID   int64  `db:"id,primary_key"`
	Name string "db:\"na`me\""
}

type blogPost struct {
	ID       int64
	AuthorID int64
	Title    string
}

type keylessEvent struct {
	Name string `db:"name"`
	Kind string `db:"kind"`
}

func (keylessEvent) TableName() string {
	return "events"
}

type autoOnlyCounter struct {
	ID int64 `db:"id,auto_increment,primary_key"`
}

func TestModelRejectsDBTagWithoutUsableColumnName(t *testing.T) {
	// sqlx scans by the name written in the db tag. These tags used to be accepted for writes
	// and then failed on reads with "missing destination name".
	models := map[string]any{
		"options only": &optionsOnlyTagUser{ID: 1, Nickname: "yama"},
		"empty tag":    &emptyTagUser{ID: 1, Nickname: "yama"},
		"padded name":  &paddedTagUser{ID: 1, Nickname: "yama"},
	}
	for name, model := range models {
		t.Run(name, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			if err := client.Create(context.Background(), model); !errors.Is(err, ErrInvalidIdentifier) {
				t.Fatalf("Create: expected ErrInvalidIdentifier, got %v", err)
			}
			if err := client.First(context.Background(), model); !errors.Is(err, ErrInvalidIdentifier) {
				t.Fatalf("First: expected ErrInvalidIdentifier, got %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestSqlrudTagOptionsApplyWithoutDBTag(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO users (nickname) VALUES (?)").
		WithArgs("yama").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery("SELECT id, nickname FROM users WHERE id = ? LIMIT ?").
		WithArgs(int64(1), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "nickname"}).AddRow(int64(1), "yama"))

	user := compatTagUser{Nickname: "yama", Secret: "secret", Internal: "internal"}
	if err := client.Create(context.Background(), &user); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}

	loaded := compatTagUser{ID: user.ID}
	if err := client.First(context.Background(), &loaded); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if loaded.Nickname != "yama" {
		t.Fatalf("expected Nickname to be scanned, got %+v", loaded)
	}

	// The only updatable field is omitted because it is zero and tagged omitempty.
	if _, err := client.Update(context.Background(), &compatTagUser{ID: 1}); !errors.Is(err, ErrNoColumns) {
		t.Fatalf("expected ErrNoColumns, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestModelRejectsInvalidIdentifiers(t *testing.T) {
	models := map[string]any{
		"table name":            &invalidTableUser{ID: 1},
		"column name":           &invalidColumnUser{ID: 1},
		"double-quoted column":  &doubleQuotedColumnUser{ID: 1},
		"backtick in column":    &backtickedColumnUser{ID: 1},
		"padded tag column":     &paddedTagUser{ID: 1},
		"options-only db tag":   &optionsOnlyTagUser{ID: 1},
		"explicitly empty name": &emptyTagUser{ID: 1},
	}
	for name, model := range models {
		t.Run(name, func(t *testing.T) {
			for _, driverName := range []string{"sqlmock", "mysql", "postgres"} {
				client, mock, cleanup := newMockClientWithDriver(t, driverName)

				if err := client.Create(context.Background(), model); !errors.Is(err, ErrInvalidIdentifier) {
					t.Errorf("%s: Create: expected ErrInvalidIdentifier, got %v", driverName, err)
				}
				if _, err := client.Delete(context.Background(), model); !errors.Is(err, ErrInvalidIdentifier) {
					t.Errorf("%s: Delete: expected ErrInvalidIdentifier, got %v", driverName, err)
				}
				assertExpectations(t, mock)
				cleanup()
			}
		})
	}
}

func TestDefaultTableAndColumnNames(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectExec("INSERT INTO blog_posts (author_id, title) VALUES (?, ?)").
		WithArgs(int64(3), "Hello").
		WillReturnResult(sqlmock.NewResult(9, 1))
	mock.ExpectQuery("SELECT id, author_id, title FROM blog_posts WHERE id = ? LIMIT ?").
		WithArgs(int64(9), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "author_id", "title"}).AddRow(int64(9), int64(3), "Hello"))

	// A field named ID is the auto-generated primary key by default.
	post := blogPost{AuthorID: 3, Title: "Hello"}
	if err := client.Create(context.Background(), &post); err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if post.ID != 9 {
		t.Fatalf("expected generated ID 9 to be written back, got %d", post.ID)
	}

	loaded := blogPost{ID: post.ID}
	if err := client.First(context.Background(), &loaded); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	if loaded.AuthorID != 3 || loaded.Title != "Hello" {
		t.Fatalf("unexpected post: %+v", loaded)
	}
	assertExpectations(t, mock)
}

func TestModelWithoutPrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	if err := client.First(context.Background(), &keylessEvent{}); !errors.Is(err, ErrMissingPrimaryKey) {
		t.Fatalf("First: expected ErrMissingPrimaryKey, got %v", err)
	}
	if _, err := client.Update(context.Background(), &keylessEvent{Kind: "archived"}); !errors.Is(err, ErrMissingPrimaryKey) {
		t.Fatalf("Update: expected ErrMissingPrimaryKey, got %v", err)
	}
	if _, err := client.Delete(context.Background(), &keylessEvent{}); !errors.Is(err, ErrMissingPrimaryKey) {
		t.Fatalf("Delete: expected ErrMissingPrimaryKey, got %v", err)
	}
	if err := client.CreateOrUpdate(context.Background(), &keylessEvent{Name: "signup"}); !errors.Is(err, ErrMissingPrimaryKey) {
		t.Fatalf("CreateOrUpdate: expected ErrMissingPrimaryKey, got %v", err)
	}

	// Mutations addressed by Where do not need a primary key.
	mock.ExpectExec("UPDATE events SET kind = ? WHERE name = ?").
		WithArgs("archived", "signup").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("DELETE FROM events WHERE name = ?").
		WithArgs("signup").
		WillReturnResult(sqlmock.NewResult(0, 2))

	if _, err := client.Update(context.Background(), &keylessEvent{Kind: "archived"}, Columns("Kind"), Where("Name", Eq("signup"))); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}
	if _, err := client.Delete(context.Background(), &keylessEvent{}, Where("Name", Eq("signup"))); err != nil {
		t.Fatalf("Delete returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestCompositePrimaryKey(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectQuery("SELECT org_id, user_id, role FROM memberships WHERE org_id = ? AND user_id = ? LIMIT ?").
		WithArgs(int64(10), int64(20), 1).
		WillReturnRows(sqlmock.NewRows([]string{"org_id", "user_id", "role"}).AddRow(int64(10), int64(20), "guest"))
	mock.ExpectExec("UPDATE memberships SET role = ? WHERE org_id = ? AND user_id = ?").
		WithArgs("owner", int64(10), int64(20)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	model := membership{OrgID: 10, UserID: 20}
	if err := client.First(context.Background(), &model); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	model.Role = "owner"
	if _, err := client.Update(context.Background(), &model); err != nil {
		t.Fatalf("Update returned error: %v", err)
	}

	// A partially set key does not identify a row.
	if err := client.First(context.Background(), &membership{OrgID: 10}); !errors.Is(err, ErrMissingPrimaryValue) {
		t.Fatalf("First: expected ErrMissingPrimaryValue, got %v", err)
	}
	if _, err := client.Update(context.Background(), &membership{OrgID: 10, Role: "owner"}); !errors.Is(err, ErrMissingWhere) {
		t.Fatalf("Update: expected ErrMissingWhere, got %v", err)
	}
	if _, err := client.Delete(context.Background(), &membership{UserID: 20}); !errors.Is(err, ErrMissingWhere) {
		t.Fatalf("Delete: expected ErrMissingWhere, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestCreateRejectsModelWithoutWritableColumns(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	if err := client.Create(context.Background(), &autoOnlyCounter{}); !errors.Is(err, ErrNoColumns) {
		t.Fatalf("expected ErrNoColumns, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestMutationsRejectInvalidModels(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var nilUser *testUser
	models := map[string]any{
		"nil":              nil,
		"scalar":           42,
		"nil pointer":      nilUser,
		"pointer to slice": &[]testUser{},
	}
	for name, model := range models {
		if err := client.Create(context.Background(), model); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("%s: Create: expected ErrInvalidModel, got %v", name, err)
		}
		if _, err := client.Update(context.Background(), model); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("%s: Update: expected ErrInvalidModel, got %v", name, err)
		}
		if err := client.CreateOrUpdate(context.Background(), model); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("%s: CreateOrUpdate: expected ErrInvalidModel, got %v", name, err)
		}
		if _, err := client.Delete(context.Background(), model); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("%s: Delete: expected ErrInvalidModel, got %v", name, err)
		}
	}
	assertExpectations(t, mock)
}
