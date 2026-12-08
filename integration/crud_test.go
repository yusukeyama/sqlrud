package integration

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yusukeyama/sqlrud"
)

func TestCreateWritesBackGeneratedKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		// PostgreSQL hands the key back through INSERT ... RETURNING, MySQL through LastInsertId.
		alice := newUser("alice")
		bob := newUser("bob")
		for _, model := range []*user{&alice, &bob} {
			if err := db.client.Create(db.ctx, model); err != nil {
				t.Fatalf("Create returned error: %v", err)
			}
		}
		if alice.ID <= 0 || bob.ID <= alice.ID {
			t.Fatalf("expected increasing generated keys, got %d then %d", alice.ID, bob.ID)
		}

		// Read the key the database assigned without going through sqlrud.
		var stored int64
		if err := db.pool.GetContext(db.ctx, &stored, "SELECT id FROM users WHERE name = 'bob'"); err != nil {
			t.Fatalf("failed to read the stored key: %v", err)
		}
		if bob.ID != stored {
			t.Fatalf("expected the stored key %d to be written back, got %d", stored, bob.ID)
		}
	})
}

func TestCreateKeepsExplicitPrimaryKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		alice := newUser("alice")
		alice.ID = 42
		if err := db.client.Create(db.ctx, &alice); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if alice.ID != 42 {
			t.Fatalf("expected the explicit key 42 to be kept, got %d", alice.ID)
		}
		if loaded := loadUser(t, db, 42); loaded != alice {
			t.Fatalf("expected %+v, got %+v", alice, loaded)
		}
	})
}

func TestCreateAcceptsStructValue(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		// A struct value cannot receive the generated key, so PostgreSQL gets a plain INSERT
		// without RETURNING.
		if err := db.client.Create(db.ctx, newUser("alice")); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}

		users := findUsers(t, db)
		if len(users) != 1 || users[0].ID == 0 || users[0].Name != "alice" {
			t.Fatalf("unexpected users: %+v", users)
		}
	})
}

func TestCreateFailureLeavesModelUntouched(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		alice := newUser("alice")
		if err := db.client.Create(db.ctx, &alice); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}

		duplicate := user{Name: "impostor", Email: alice.Email}
		if err := db.client.Create(db.ctx, &duplicate); !isUniqueViolation(err) {
			t.Fatalf("expected a unique constraint violation, got %v", err)
		}
		if duplicate.ID != 0 {
			t.Fatalf("expected the key to stay zero after a failed insert, got %d", duplicate.ID)
		}
		assertUsers(t, db, []user{alice})
	})
}

func TestCreateWritesBackNonIntegerPostgresKey(t *testing.T) {
	eachPostgres(t, func(t *testing.T, db *testDB) {
		db.createTable(t, documentsTable)

		// RETURNING hands back whatever the database generated, here a UUID, which LastInsertId cannot.
		created := document{Title: "spec"}
		if err := db.client.Create(db.ctx, &created); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if len(created.ID) != len("00000000-0000-0000-0000-000000000000") {
			t.Fatalf("expected a generated UUID to be written back, got %q", created.ID)
		}

		loaded := document{ID: created.ID}
		if err := db.client.First(db.ctx, &loaded); err != nil {
			t.Fatalf("First returned error: %v", err)
		}
		if loaded != created {
			t.Fatalf("expected %+v, got %+v", created, loaded)
		}
	})
}

func TestFirst(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)

		// The seed covers both a nickname and NULL.
		for _, expected := range users {
			if loaded := loadUser(t, db, expected.ID); loaded != expected {
				t.Fatalf("expected %+v, got %+v", expected, loaded)
			}
		}

		missing := user{ID: users[len(users)-1].ID + 1}
		if err := db.client.First(db.ctx, &missing); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("expected sql.ErrNoRows for a missing row, got %v", err)
		}
	})
}

func TestFirstWithWhere(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)
		alice, bob, carol, dave := users[0], users[1], users[2], users[3]

		tests := []struct {
			name     string
			options  []sqlrud.QueryOption
			expected user
		}{
			{"one match", []sqlrud.QueryOption{sqlrud.Where("Email", sqlrud.Eq("bob@example.com"))}, bob},
			// bob and carol are both 30.
			{"first in order", []sqlrud.QueryOption{sqlrud.Where("Age", sqlrud.Eq(30)), sqlrud.OrderBy("Name", sqlrud.Desc)}, carol},
			// MySQL accepts this OFFSET because First always adds a LIMIT.
			{"offset", []sqlrud.QueryOption{sqlrud.Where("Age", sqlrud.Gte(30)), sqlrud.OrderBy("Name", sqlrud.Asc), sqlrud.Offset(2)}, dave},
			{"Or", []sqlrud.QueryOption{sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("dave")), sqlrud.Where("Age", sqlrud.Lt(30))), sqlrud.OrderBy("Age", sqlrud.Asc)}, alice},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				var loaded user
				if err := db.client.First(db.ctx, &loaded, test.options...); err != nil {
					t.Fatalf("First returned error: %v", err)
				}
				if loaded != test.expected {
					t.Fatalf("expected %+v, got %+v", test.expected, loaded)
				}
			})
		}

		t.Run("no match", func(t *testing.T) {
			var loaded user
			if err := db.client.First(db.ctx, &loaded, sqlrud.Where("Name", sqlrud.Eq("erin"))); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("expected sql.ErrNoRows, got %v", err)
			}
		})
	})
}

func TestNullableColumns(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, profilesTable)

		load := func(id int64) profile {
			t.Helper()
			loaded := profile{ID: id}
			if err := db.client.First(db.ctx, &loaded); err != nil {
				t.Fatalf("First returned error: %v", err)
			}
			return loaded
		}
		assertAllNull := func(loaded profile) {
			t.Helper()
			if loaded.Bio.Valid || loaded.Age.Valid || loaded.Active != nil || loaded.BirthDate.Valid {
				t.Fatalf("expected every nullable column to be NULL, got %+v", loaded)
			}
		}

		// The zero value of each nullable type is stored as NULL.
		created := profile{}
		if err := db.client.Create(db.ctx, &created); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		assertAllNull(load(created.ID))

		active := true
		birthDate := time.Date(2000, time.January, 2, 3, 4, 5, 0, time.UTC)
		filled := profile{
			ID:        created.ID,
			Bio:       sql.NullString{String: "gopher", Valid: true},
			Age:       sql.Null[int64]{V: 42, Valid: true},
			Active:    &active,
			BirthDate: sql.NullTime{Time: birthDate, Valid: true},
		}
		affected, err := db.client.Update(db.ctx, &filled)
		assertAffected(t, "Update", affected, err, 1)

		loaded := load(created.ID)
		if loaded.Bio != filled.Bio || loaded.Age != filled.Age {
			t.Fatalf("expected bio %+v and age %+v, got %+v", filled.Bio, filled.Age, loaded)
		}
		if loaded.Active == nil || !*loaded.Active {
			t.Fatalf("expected active to be true, got %v", loaded.Active)
		}
		if !loaded.BirthDate.Valid || !loaded.BirthDate.Time.Equal(birthDate) {
			t.Fatalf("expected birth date %v, got %+v", birthDate, loaded.BirthDate)
		}

		var withBio, withoutBio []profile
		if err := db.client.Find(db.ctx, &withBio, sqlrud.Where("Bio", sqlrud.IsNotNull())); err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if err := db.client.Find(db.ctx, &withoutBio, sqlrud.Where("Bio", sqlrud.IsNull())); err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if len(withBio) != 1 || len(withoutBio) != 0 {
			t.Fatalf("expected 1 profile with a bio and 0 without, got %d and %d", len(withBio), len(withoutBio))
		}

		// Columns writes the zero values back, which turns the columns into NULL again.
		affected, err = db.client.Update(db.ctx, &profile{ID: created.ID}, sqlrud.Columns("Bio", "Age", "Active", "BirthDate"))
		assertAffected(t, "Update", affected, err, 1)
		assertAllNull(load(created.ID))
	})
}

func TestUpdateWritesEveryColumnByPrimaryKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)
		alice, bob := users[0], users[1]

		// Zero values are written as well: age becomes 0 and nickname becomes NULL.
		updated := user{ID: alice.ID, Name: "alicia", Email: "alicia@example.com"}
		affected, err := db.client.Update(db.ctx, &updated)
		assertAffected(t, "Update", affected, err, 1)
		if loaded := loadUser(t, db, alice.ID); loaded != updated {
			t.Fatalf("expected %+v, got %+v", updated, loaded)
		}
		if loaded := loadUser(t, db, bob.ID); loaded != bob {
			t.Fatalf("expected bob to be untouched, got %+v", loaded)
		}

		missing := user{ID: users[len(users)-1].ID + 1, Name: "nobody", Email: "nobody@example.com"}
		affected, err = db.client.Update(db.ctx, &missing)
		assertAffected(t, "Update of a missing row", affected, err, 0)
	})
}

func TestUpdateColumnsWritesOnlyNamedColumns(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)
		expected := users[0]

		// Email and Age differ from the stored row, but only Name is named.
		change := user{ID: expected.ID, Name: "alicia", Email: "unused@example.com", Age: 99}
		affected, err := db.client.Update(db.ctx, &change, sqlrud.Columns("Name"))
		assertAffected(t, "Update", affected, err, 1)
		expected.Name = "alicia"
		if loaded := loadUser(t, db, expected.ID); loaded != expected {
			t.Fatalf("expected %+v, got %+v", expected, loaded)
		}

		// A named column is written even when it holds the zero value.
		affected, err = db.client.Update(db.ctx, &user{ID: expected.ID}, sqlrud.Columns("Age", "nickname"))
		assertAffected(t, "Update", affected, err, 1)
		expected.Age = 0
		expected.Nickname = sql.NullString{}
		if loaded := loadUser(t, db, expected.ID); loaded != expected {
			t.Fatalf("expected %+v, got %+v", expected, loaded)
		}
	})
}

func TestUpdateColumnsWithWhere(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)

		change := user{Nickname: nickname("org")}
		atExampleOrg := sqlrud.Where("Email", sqlrud.Like("%@example.org"))

		// Without Columns the zero name, email, and age would overwrite every matching row.
		if _, err := db.client.Update(db.ctx, &change, atExampleOrg); !errors.Is(err, sqlrud.ErrMissingColumns) {
			t.Fatalf("expected ErrMissingColumns, got %v", err)
		}
		assertUsers(t, db, users)

		affected, err := db.client.Update(db.ctx, &change, sqlrud.Columns("Nickname"), atExampleOrg)
		assertAffected(t, "Update", affected, err, 2)

		expected := slices.Clone(users)
		expected[2].Nickname = nickname("org")
		expected[3].Nickname = nickname("org")
		assertUsers(t, db, expected)
	})
}

// MySQL reports the rows an UPDATE changed unless the DSN sets clientFoundRows=true, in which
// case it reports the rows the WHERE clause matched, as PostgreSQL always does.
func TestUpdateRowsAffectedForUnchangedRows(t *testing.T) {
	tests := []struct {
		name string
		open func(t *testing.T) *testDB
		// sameValues is the count for one matching row that already holds the new values.
		sameValues int64
		// oneOfThree is the count for three matching rows of which one changes.
		oneOfThree int64
	}{
		{"postgres", openPostgres, 1, 3},
		{"pgx", openPgx, 1, 3},
		{"mysql", openMySQL, 0, 1},
		{"mysql with clientFoundRows", openMySQLWithClientFoundRows, 1, 3},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := test.open(t)
			db.createTable(t, usersTable)
			users := seedUsers(t, db)

			alice := users[0]
			affected, err := db.client.Update(db.ctx, &alice)
			assertAffected(t, "Update with the stored values", affected, err, test.sameValues)

			// bob and carol are 30 already; only dave changes.
			affected, err = db.client.Update(db.ctx, &user{Age: 30}, sqlrud.Columns("Age"), sqlrud.Where("Age", sqlrud.Gte(30)))
			assertAffected(t, "Update of three rows", affected, err, test.oneOfThree)

			expected := slices.Clone(users)
			expected[3].Age = 30
			assertUsers(t, db, expected)
		})
	}
}

func TestDelete(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)
		alice, dave := users[0], users[3]

		affected, err := db.client.Delete(db.ctx, &user{ID: alice.ID})
		assertAffected(t, "Delete", affected, err, 1)
		affected, err = db.client.Delete(db.ctx, &user{ID: alice.ID})
		assertAffected(t, "Delete of a row that is already gone", affected, err, 0)

		// bob and carol are 30.
		affected, err = db.client.Delete(db.ctx, &user{}, sqlrud.Where("Age", sqlrud.Eq(30)))
		assertAffected(t, "Delete with Where", affected, err, 2)
		assertUsers(t, db, []user{dave})

		// Neither a key nor a condition: nothing may reach the database.
		if _, err := db.client.Delete(db.ctx, &user{}); !errors.Is(err, sqlrud.ErrMissingWhere) {
			t.Fatalf("expected ErrMissingWhere, got %v", err)
		}
		assertUsers(t, db, []user{dave})
	})
}

func TestUpdateAndDeleteWithOr(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)

		aliceOrDave := sqlrud.Or(sqlrud.Where("Name", sqlrud.Eq("alice")), sqlrud.Where("Name", sqlrud.Eq("dave")))
		affected, err := db.client.Update(db.ctx, &user{Age: 50}, sqlrud.Columns("Age"), aliceOrDave)
		assertAffected(t, "Update", affected, err, 2)
		expected := slices.Clone(users)
		expected[0].Age = 50
		expected[3].Age = 50
		assertUsers(t, db, expected)

		// Only dave is 50 without a nickname. Read without the parentheses around the Or, the
		// condition would delete bob as well.
		affected, err = db.client.Delete(
			db.ctx,
			&user{},
			sqlrud.Where("Age", sqlrud.Eq(50)),
			sqlrud.Or(sqlrud.Where("Nickname", sqlrud.IsNull()), sqlrud.Where("Name", sqlrud.Eq("bob"))),
		)
		assertAffected(t, "Delete", affected, err, 1)
		db.assertCount(t, "users", 3)
		assertUsers(t, db, expected[:3])
	})
}

func TestCompositePrimaryKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, membershipsTable)

		assertMemberships := func(expected ...membership) {
			t.Helper()
			var actual []membership
			err := db.client.Find(db.ctx, &actual, sqlrud.OrderBy("OrgID", sqlrud.Asc), sqlrud.OrderBy("UserID", sqlrud.Asc))
			if err != nil {
				t.Fatalf("Find returned error: %v", err)
			}
			if !slices.Equal(actual, expected) {
				t.Fatalf("unexpected memberships:\nexpected %+v\ngot      %+v", expected, actual)
			}
		}

		// Each row shares one key column with another, so only both columns together identify it.
		for _, model := range []membership{
			{OrgID: 10, UserID: 20, Role: "guest"},
			{OrgID: 10, UserID: 21, Role: "guest"},
			{OrgID: 11, UserID: 20, Role: "guest"},
		} {
			if err := db.client.Create(db.ctx, &model); err != nil {
				t.Fatalf("Create returned error: %v", err)
			}
		}

		loaded := membership{OrgID: 10, UserID: 20}
		if err := db.client.First(db.ctx, &loaded); err != nil {
			t.Fatalf("First returned error: %v", err)
		}
		if loaded.Role != "guest" {
			t.Fatalf("unexpected membership: %+v", loaded)
		}

		affected, err := db.client.Update(db.ctx, &membership{OrgID: 10, UserID: 20, Role: "owner"})
		assertAffected(t, "Update", affected, err, 1)
		assertMemberships(
			membership{OrgID: 10, UserID: 20, Role: "owner"},
			membership{OrgID: 10, UserID: 21, Role: "guest"},
			membership{OrgID: 11, UserID: 20, Role: "guest"},
		)

		// The first call finds the row and updates it, the second inserts a new one.
		// On PostgreSQL the conflict target names both key columns.
		for _, model := range []membership{
			{OrgID: 10, UserID: 20, Role: "admin"},
			{OrgID: 12, UserID: 20, Role: "member"},
		} {
			if err := db.client.CreateOrUpdate(db.ctx, &model); err != nil {
				t.Fatalf("CreateOrUpdate returned error: %v", err)
			}
		}
		assertMemberships(
			membership{OrgID: 10, UserID: 20, Role: "admin"},
			membership{OrgID: 10, UserID: 21, Role: "guest"},
			membership{OrgID: 11, UserID: 20, Role: "guest"},
			membership{OrgID: 12, UserID: 20, Role: "member"},
		)

		affected, err = db.client.Delete(db.ctx, &membership{OrgID: 10, UserID: 21})
		assertAffected(t, "Delete", affected, err, 1)
		assertMemberships(
			membership{OrgID: 10, UserID: 20, Role: "admin"},
			membership{OrgID: 11, UserID: 20, Role: "guest"},
			membership{OrgID: 12, UserID: 20, Role: "member"},
		)
	})
}

func TestCreateOrUpdate(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		// No row has this key yet, so the upsert inserts.
		alice := newUser("alice")
		alice.ID = 1000
		if err := db.client.CreateOrUpdate(db.ctx, &alice); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		assertUsers(t, db, []user{alice})

		// The same key again updates the row in place.
		alice.Name = "alicia"
		alice.Email = "alicia@example.com"
		alice.Age = 21
		alice.Nickname = nickname("al")
		if err := db.client.CreateOrUpdate(db.ctx, &alice); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		assertUsers(t, db, []user{alice})

		// With a zero key it is a plain Create, generated key included.
		bob := newUser("bob")
		if err := db.client.CreateOrUpdate(db.ctx, &bob); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		if bob.ID == 0 || bob.ID == alice.ID {
			t.Fatalf("expected a newly generated key, got %d", bob.ID)
		}
		if loaded := loadUser(t, db, bob.ID); loaded != bob {
			t.Fatalf("expected %+v, got %+v", bob, loaded)
		}
		db.assertCount(t, "users", 2)
	})
}

// PostgreSQL resolves a conflict on the primary key only. MySQL's ON DUPLICATE KEY UPDATE also
// fires for any other unique key, and then updates the row that owns that key.
func TestCreateOrUpdateOnUniqueKeyConflict(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		alice := newUser("alice")
		if err := db.client.Create(db.ctx, &alice); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}

		// Another primary key, but the email alice already has.
		other := user{ID: alice.ID + 100, Name: "alicia", Email: alice.Email, Age: 21}
		err := db.client.CreateOrUpdate(db.ctx, &other)

		if db.engine.dialect == sqlrud.Postgres {
			if !isUniqueViolation(err) {
				t.Fatalf("expected a unique constraint violation, got %v", err)
			}
			assertUsers(t, db, []user{alice})
			return
		}

		if err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		expected := alice
		expected.Name = "alicia"
		expected.Age = 21
		assertUsers(t, db, []user{expected})
	})
}

func TestCreateOrUpdateWithoutUpdatableColumns(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, labelsTable)

		// There is nothing to update on conflict: PostgreSQL gets DO NOTHING and MySQL an
		// assignment of the key to itself. Either way the second call must not fail.
		for range 2 {
			if err := db.client.CreateOrUpdate(db.ctx, &label{Name: "go"}); err != nil {
				t.Fatalf("CreateOrUpdate returned error: %v", err)
			}
		}
		db.assertCount(t, "labels", 1)
	})
}

func TestWriteOptionTags(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, articlesTable)

		assertArticle := func(expected article) {
			t.Helper()
			loaded := article{ID: expected.ID}
			if err := db.client.First(db.ctx, &loaded); err != nil {
				t.Fatalf("First returned error: %v", err)
			}
			if loaded != expected {
				t.Fatalf("unexpected article:\nexpected %+v\ngot      %+v", expected, loaded)
			}
		}

		// Create skips updateonly, readonly, and empty omitempty fields, so their defaults apply.
		created := article{ID: 1, Title: "draft", CreatedBy: "alice", UpdatedBy: "unused", Revision: 99}
		if err := db.client.Create(db.ctx, &created); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		assertArticle(article{ID: 1, Title: "draft", CreatedBy: "alice", UpdatedBy: "nobody", Revision: 7, Summary: "none"})

		// Update skips createonly, readonly, and empty omitempty fields.
		updated := article{ID: 1, Title: "final", CreatedBy: "unused", UpdatedBy: "bob", Revision: 99}
		affected, err := db.client.Update(db.ctx, &updated)
		assertAffected(t, "Update", affected, err, 1)
		assertArticle(article{ID: 1, Title: "final", CreatedBy: "alice", UpdatedBy: "bob", Revision: 7, Summary: "none"})

		// An upsert that hits the existing row follows the update rules.
		upserted := article{ID: 1, Title: "revised", CreatedBy: "unused", UpdatedBy: "carol", Revision: 99, Summary: "short"}
		if err := db.client.CreateOrUpdate(db.ctx, &upserted); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		assertArticle(article{ID: 1, Title: "revised", CreatedBy: "alice", UpdatedBy: "carol", Revision: 7, Summary: "short"})

		// An upsert that inserts follows the create rules.
		inserted := article{ID: 2, Title: "new", CreatedBy: "dave", UpdatedBy: "unused", Revision: 99}
		if err := db.client.CreateOrUpdate(db.ctx, &inserted); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		assertArticle(article{ID: 2, Title: "new", CreatedBy: "dave", UpdatedBy: "nobody", Revision: 7, Summary: "none"})
	})
}
