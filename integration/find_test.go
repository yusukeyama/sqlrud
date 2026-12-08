package integration

import (
	"errors"
	"slices"
	"testing"

	"github.com/yusukeyama/sqlrud"
)

func TestFindPredicates(t *testing.T) {
	tests := []struct {
		name      string
		field     string
		predicate sqlrud.Predicate
		expected  []string
	}{
		{"Eq", "Name", sqlrud.Eq("bob"), []string{"bob"}},
		{"NotEq", "Name", sqlrud.NotEq("bob"), []string{"alice", "carol", "dave"}},
		{"Gt", "Age", sqlrud.Gt(30), []string{"dave"}},
		{"Gte", "Age", sqlrud.Gte(30), []string{"bob", "carol", "dave"}},
		{"Lt", "Age", sqlrud.Lt(30), []string{"alice"}},
		{"Lte", "Age", sqlrud.Lte(30), []string{"alice", "bob", "carol"}},
		{"Like", "Email", sqlrud.Like("%@example.org"), []string{"carol", "dave"}},
		{"In with values", "Name", sqlrud.In("alice", "dave"), []string{"alice", "dave"}},
		{"In with slice", "Age", sqlrud.In([]int{20, 40}), []string{"alice", "dave"}},
		{"NotIn", "Name", sqlrud.NotIn("alice", "dave"), []string{"bob", "carol"}},
		{"IsNull", "Nickname", sqlrud.IsNull(), []string{"bob", "dave"}},
		{"IsNotNull", "Nickname", sqlrud.IsNotNull(), []string{"alice", "carol"}},
		// Eq(nil) compares with NULL, which is never true. IsNull is how to find those rows.
		{"Eq with nil", "Nickname", sqlrud.Eq(nil), nil},
		{"column name instead of field name", "email", sqlrud.Like("%@example.com"), []string{"alice", "bob"}},
	}

	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		seedUsers(t, db)

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				users := findUsers(t, db, sqlrud.Where(test.field, test.predicate), sqlrud.OrderBy("ID", sqlrud.Asc))
				if actual := userNames(users); !slices.Equal(actual, test.expected) {
					t.Fatalf("expected %v, got %v", test.expected, actual)
				}
			})
		}
	})
}

func TestFindOrdersAndPaginates(t *testing.T) {
	byName := sqlrud.OrderBy("Name", sqlrud.Asc)
	tests := []struct {
		name     string
		options  []sqlrud.QueryOption
		expected []string
	}{
		{"no options", nil, []string{"alice", "bob", "carol", "dave"}},
		{"ascending", []sqlrud.QueryOption{byName}, []string{"alice", "bob", "carol", "dave"}},
		{"descending", []sqlrud.QueryOption{sqlrud.OrderBy("Name", sqlrud.Desc)}, []string{"dave", "carol", "bob", "alice"}},
		// bob and carol share an age, so the second column decides their order.
		{"two columns", []sqlrud.QueryOption{sqlrud.OrderBy("Age", sqlrud.Desc), sqlrud.OrderBy("name", sqlrud.Asc)}, []string{"dave", "bob", "carol", "alice"}},
		{"limit", []sqlrud.QueryOption{byName, sqlrud.Limit(2)}, []string{"alice", "bob"}},
		{"limit and offset", []sqlrud.QueryOption{byName, sqlrud.Limit(2), sqlrud.Offset(1)}, []string{"bob", "carol"}},
		{"limit past the last row", []sqlrud.QueryOption{byName, sqlrud.Limit(10), sqlrud.Offset(3)}, []string{"dave"}},
		{"offset past the last row", []sqlrud.QueryOption{byName, sqlrud.Limit(2), sqlrud.Offset(4)}, nil},
		{"limit zero", []sqlrud.QueryOption{byName, sqlrud.Limit(0)}, nil},
	}

	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		seedUsers(t, db)

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				actual := userNames(findUsers(t, db, test.options...))
				if test.options == nil {
					// Without OrderBy the database may return the rows in any order.
					slices.Sort(actual)
				}
				if !slices.Equal(actual, test.expected) {
					t.Fatalf("expected %v, got %v", test.expected, actual)
				}
			})
		}

		t.Run("offset without limit", func(t *testing.T) {
			var users []user
			err := db.client.Find(db.ctx, &users, byName, sqlrud.Offset(3))

			if db.engine.dialect == sqlrud.MySQL {
				// MySQL has no OFFSET without LIMIT, so sqlrud rejects the query itself.
				if !errors.Is(err, sqlrud.ErrUnsupportedOption) {
					t.Fatalf("expected ErrUnsupportedOption, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Find returned error: %v", err)
			}
			if actual := userNames(users); !slices.Equal(actual, []string{"dave"}) {
				t.Fatalf("expected [dave], got %v", actual)
			}
		})
	})
}

func TestFindCombinesOptions(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		seedUsers(t, db)

		// Conditions are joined with AND. bob, carol, and dave are 30 or older; of those, bob and
		// dave have no nickname; of those, only bob is not excluded by name.
		var users []*user
		err := db.client.Find(
			db.ctx,
			&users,
			sqlrud.Where("Age", sqlrud.Gte(30)),
			sqlrud.Where("nickname", sqlrud.IsNull()),
			sqlrud.Where("Name", sqlrud.NotIn([]string{"dave", "erin"})),
			sqlrud.OrderBy("Age", sqlrud.Asc),
			sqlrud.OrderBy("ID", sqlrud.Desc),
			sqlrud.Limit(5),
			sqlrud.Offset(0),
		)
		if err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if len(users) != 1 || users[0].Name != "bob" || users[0].Age != 30 {
			t.Fatalf("expected only bob, got %d users", len(users))
		}
	})
}

func TestFindWithOr(t *testing.T) {
	tests := []struct {
		name     string
		options  []sqlrud.QueryOption
		expected []string
	}{
		{"either condition", []sqlrud.QueryOption{sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("alice")), sqlrud.Where("Age", sqlrud.Eq(40)))}, []string{"alice", "dave"}},
		// Without the parentheses, AND would bind first, and alice, who is under 30, would match
		// on her nickname.
		{"next to another condition", []sqlrud.QueryOption{sqlrud.Where("Age", sqlrud.Gte(30)), sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("alice")), sqlrud.Where("Nickname", sqlrud.IsNotNull()))}, []string{"carol"}},
		{"And inside Or", []sqlrud.QueryOption{sqlrud.Or(sqlrud.And(sqlrud.Where("Age", sqlrud.Eq(30)), sqlrud.Where("Email", sqlrud.Like("%@example.org"))), sqlrud.Where("Name", sqlrud.Eq("alice")))}, []string{"alice", "carol"}},
		{"Or inside Or", []sqlrud.QueryOption{sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("bob")), sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("dave")), sqlrud.Where("Age", sqlrud.Eq(20))))}, []string{"alice", "bob", "dave"}},
		{"no match", []sqlrud.QueryOption{sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("erin")), sqlrud.Where("Age", sqlrud.Gt(99)))}, nil},
	}

	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		seedUsers(t, db)

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				options := append(slices.Clone(test.options), sqlrud.OrderBy("ID", sqlrud.Asc))
				if actual := userNames(findUsers(t, db, options...)); !slices.Equal(actual, test.expected) {
					t.Fatalf("expected %v, got %v", test.expected, actual)
				}
			})
		}
	})
}

func TestCount(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		countUsers := func(t *testing.T, options ...sqlrud.QueryOption) int64 {
			t.Helper()
			count, err := db.client.Count(db.ctx, &user{}, options...)
			if err != nil {
				t.Fatalf("Count returned error: %v", err)
			}
			return count
		}

		if count := countUsers(t); count != 0 {
			t.Fatalf("expected 0 users in an empty table, got %d", count)
		}
		seedUsers(t, db)

		tests := []struct {
			name     string
			options  []sqlrud.QueryOption
			expected int64
		}{
			{"every record", nil, int64(db.count(t, "users"))},
			{"Where", []sqlrud.QueryOption{sqlrud.Where("Age", sqlrud.Eq(30))}, 2},
			// alice is under 30 and has a nickname, and is counted once.
			{"Or", []sqlrud.QueryOption{sqlrud.Or(sqlrud.Where("Age", sqlrud.Lt(30)), sqlrud.Where("Nickname", sqlrud.IsNotNull()))}, 2},
			{"no match", []sqlrud.QueryOption{sqlrud.Where("Name", sqlrud.Eq("erin"))}, 0},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				if count := countUsers(t, test.options...); count != test.expected {
					t.Fatalf("expected %d, got %d", test.expected, count)
				}
			})
		}
	})
}
