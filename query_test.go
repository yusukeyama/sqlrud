package sqlrud

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestPredicates(t *testing.T) {
	tests := []struct {
		name      string
		predicate Predicate
		where     string
		args      []driver.Value
	}{
		{"Eq", Eq("a"), "name = ?", []driver.Value{"a"}},
		{"NotEq", NotEq("a"), "name <> ?", []driver.Value{"a"}},
		{"Gt", Gt(1), "name > ?", []driver.Value{1}},
		{"Gte", Gte(1), "name >= ?", []driver.Value{1}},
		{"Lt", Lt(1), "name < ?", []driver.Value{1}},
		{"Lte", Lte(1), "name <= ?", []driver.Value{1}},
		{"Like", Like("Yu%"), "name LIKE ?", []driver.Value{"Yu%"}},
		{"In with values", In("a", "b"), "name IN (?, ?)", []driver.Value{"a", "b"}},
		{"In with slice", In([]string{"a", "b"}), "name IN (?, ?)", []driver.Value{"a", "b"}},
		{"In with array", In([2]int64{1, 2}), "name IN (?, ?)", []driver.Value{1, 2}},
		{"In with bytes", In([]byte("ab")), "name IN (?)", []driver.Value{[]byte("ab")}},
		{"NotIn", NotIn([]int64{1, 2, 3}), "name NOT IN (?, ?, ?)", []driver.Value{1, 2, 3}},
		{"IsNull", IsNull(), "name IS NULL", nil},
		{"IsNotNull", IsNotNull(), "name IS NOT NULL", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			mock.ExpectQuery("SELECT id, name, email FROM users WHERE " + test.where).
				WithArgs(test.args...).
				WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}))

			var users []testUser
			if err := client.Find(context.Background(), &users, Where("Name", test.predicate)); err != nil {
				t.Fatalf("Find returned error: %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestInRejectsEmptyValues(t *testing.T) {
	tests := map[string]Predicate{
		"In without values":      In(),
		"In with empty slice":    In([]int64{}),
		"NotIn with empty slice": NotIn([]string{}),
	}
	for name, predicate := range tests {
		t.Run(name, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			var users []testUser
			err := client.Find(context.Background(), &users, Where("ID", predicate))
			if !errors.Is(err, ErrEmptyIn) {
				t.Fatalf("expected ErrEmptyIn, got %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestWhereRejectsUnknownField(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var users []testUser
	if err := client.Find(context.Background(), &users, Where("name = '' OR 1 = 1 --", Eq("a"))); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("Find: expected ErrUnknownField, got %v", err)
	}
	if _, err := client.Update(context.Background(), &testUser{Name: "a"}, Columns("Name"), Where("Nickname", Eq("a"))); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("Update: expected ErrUnknownField, got %v", err)
	}
	if _, err := client.Delete(context.Background(), &testUser{}, Where("Nickname", Eq("a"))); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("Delete: expected ErrUnknownField, got %v", err)
	}
	if _, err := client.Count(context.Background(), &testUser{}, Where("Nickname", Eq("a"))); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("Count: expected ErrUnknownField, got %v", err)
	}
	if err := client.Find(context.Background(), &users, Or(Where("Name", Eq("a")), Where("name = '' OR 1 = 1 --", Eq("a")))); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("Find with Or: expected ErrUnknownField, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestOrderByRejectsUnknownFieldAndDirection(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var users []testUser
	if err := client.Find(context.Background(), &users, OrderBy("id; DROP TABLE users", Asc)); !errors.Is(err, ErrUnknownField) {
		t.Fatalf("expected ErrUnknownField, got %v", err)
	}
	if err := client.Find(context.Background(), &users, OrderBy("ID", Direction("DESC; DROP TABLE users"))); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("expected ErrInvalidIdentifier, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestWhereRejectsZeroValuePredicate(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var users []testUser
	if err := client.Find(context.Background(), &users, Where("ID", Predicate{})); err == nil {
		t.Fatal("expected an error for a predicate without an operator")
	}
	assertExpectations(t, mock)
}

func TestLimitAndOffsetRejectNegativeValues(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var users []testUser
	if err := client.Find(context.Background(), &users, Limit(-1)); err == nil {
		t.Fatal("expected an error for a negative limit")
	}
	if err := client.Find(context.Background(), &users, Offset(-1)); err == nil {
		t.Fatal("expected an error for a negative offset")
	}
	assertExpectations(t, mock)
}

func TestFindCombinesOptions(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectQuery("SELECT id, name, email FROM users WHERE name LIKE ? AND email IS NOT NULL AND id IN (?, ?) ORDER BY name ASC, id DESC LIMIT ? OFFSET ?").
		WithArgs("Yu%", 1, 2, 10, 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}))

	var users []testUser
	err := client.Find(
		context.Background(),
		&users,
		Where("name", Like("Yu%")),
		Where("Email", IsNotNull()),
		Where("ID", In(1, 2)),
		nil,
		OrderBy("Name", Asc),
		OrderBy("id", Desc),
		Limit(10),
		Offset(20),
	)
	if err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestFindRejectsColumns(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var users []testUser
	err := client.Find(context.Background(), &users, Columns("Name"))
	if !errors.Is(err, ErrUnsupportedOption) {
		t.Fatalf("expected ErrUnsupportedOption, got %v", err)
	}
	assertExpectations(t, mock)
}

func TestFindScansIntoPointerSlice(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectQuery("SELECT id, name, email FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}).AddRow(int64(1), "Yusuke", "y@example.com"))

	var users []*testUser
	if err := client.Find(context.Background(), &users); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	if len(users) != 1 || users[0].Name != "Yusuke" {
		t.Fatalf("unexpected users: %+v", users)
	}
	assertExpectations(t, mock)
}

func TestFindRejectsInvalidDestination(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var nilSlice *[]testUser
	destinations := map[string]any{
		"nil":                nil,
		"struct value":       testUser{},
		"pointer to struct":  &testUser{},
		"slice value":        []testUser{},
		"slice of scalars":   &[]int{},
		"nil pointer":        nilSlice,
		"pointer to pointer": &nilSlice,
	}
	for name, destination := range destinations {
		if err := client.Find(context.Background(), destination); !errors.Is(err, ErrInvalidDestination) {
			t.Errorf("%s: expected ErrInvalidDestination, got %v", name, err)
		}
	}
	assertExpectations(t, mock)
}

func TestFirstRejectsInvalidDestination(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	var nilUser *testUser
	destinations := map[string]any{
		"nil":              nil,
		"struct value":     testUser{ID: 1},
		"pointer to slice": &[]testUser{},
		"nil pointer":      nilUser,
	}
	for name, destination := range destinations {
		if err := client.First(context.Background(), destination); !errors.Is(err, ErrInvalidDestination) {
			t.Errorf("%s: expected ErrInvalidDestination, got %v", name, err)
		}
	}
	assertExpectations(t, mock)
}

func TestOrGroupsConditionsInParentheses(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	// AND binds tighter than OR. Without the parentheses, id > ? would apply to the first
	// alternative only.
	mock.ExpectQuery("SELECT id, name, email FROM users WHERE id > ? AND (name = ? OR (email LIKE ? AND email <> ?)) LIMIT ?").
		WithArgs(1, "Yusuke", "%@example.com", "admin@example.com", 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}))

	var users []testUser
	err := client.Find(
		context.Background(),
		&users,
		Where("ID", Gt(1)),
		Or(
			Where("Name", Eq("Yusuke")),
			And(Where("Email", Like("%@example.com")), Where("Email", NotEq("admin@example.com"))),
		),
		Limit(10),
	)
	if err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestOrNumbersPostgresPlaceholdersAcrossGroups(t *testing.T) {
	client, mock, cleanup := newMockClientWithDriver(t, "postgres")
	defer cleanup()

	mock.ExpectQuery(`SELECT "id", "name", "email" FROM "users" WHERE ("name" = $1 OR ("id" IN ($2, $3) OR "email" IS NULL)) AND "email" LIKE $4`).
		WithArgs("Yusuke", 1, 2, "%@example.com").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}))

	var users []testUser
	err := client.Find(
		context.Background(),
		&users,
		Or(Where("Name", Eq("Yusuke")), Or(Where("ID", In(1, 2)), Where("Email", IsNull()))),
		Where("Email", Like("%@example.com")),
	)
	if err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestOrSkipsNilConditions(t *testing.T) {
	client, mock, cleanup := newMockClient(t)
	defer cleanup()

	mock.ExpectQuery("SELECT id, name, email FROM users WHERE (name = ?)").
		WithArgs("Yusuke").
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "email"}))

	var users []testUser
	if err := client.Find(context.Background(), &users, Or(nil, Where("Name", Eq("Yusuke")))); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	assertExpectations(t, mock)
}

func TestOrAndAndRequireAConditionEach(t *testing.T) {
	tests := map[string]QueryOption{
		"Or without conditions":  Or(),
		"And without conditions": And(),
		"Or with only nil":       Or(nil),
		"empty And inside Or":    Or(Where("Name", Eq("a")), And()),
	}
	for name, option := range tests {
		t.Run(name, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			var users []testUser
			if err := client.Find(context.Background(), &users, option); !errors.Is(err, ErrNoConditions) {
				t.Fatalf("Find: expected ErrNoConditions, got %v", err)
			}
			// An empty group must not reach a DELETE, where it could stand for every row.
			if _, err := client.Delete(context.Background(), &testUser{}, option); !errors.Is(err, ErrNoConditions) {
				t.Fatalf("Delete: expected ErrNoConditions, got %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}

func TestOrAndAndAcceptOnlyConditions(t *testing.T) {
	tests := map[string]QueryOption{
		"Limit in Or":           Or(Where("Name", Eq("a")), Limit(1)),
		"OrderBy in And":        And(OrderBy("ID", Asc)),
		"ForUpdate in Or":       Or(ForUpdate()),
		"Columns in nested And": Or(Where("Name", Eq("a")), And(Where("ID", Eq(1)), Columns("Name"))),
	}
	for name, option := range tests {
		t.Run(name, func(t *testing.T) {
			client, mock, cleanup := newMockClient(t)
			defer cleanup()

			var users []testUser
			if err := client.Find(context.Background(), &users, option); !errors.Is(err, ErrUnsupportedOption) {
				t.Fatalf("expected ErrUnsupportedOption, got %v", err)
			}
			assertExpectations(t, mock)
		})
	}
}
