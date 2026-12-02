package integration

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/yusukeyama/sqlrud"
)

// authorPostCount is one row of the join in TestExecAndQueryRunRawSQL.
type authorPostCount struct {
	Author    string `db:"author"`
	PostCount int    `db:"post_count"`
}

func TestExecAndQueryRunRawSQL(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable, postsTable)
		users := seedUsers(t, db)
		alice, bob := users[0], users[1]
		for _, model := range []post{
			{UserID: alice.ID, Title: "first"},
			{UserID: alice.ID, Title: "second"},
			{UserID: bob.ID, Title: "third"},
		} {
			if err := db.client.Create(db.ctx, &model); err != nil {
				t.Fatalf("Create returned error: %v", err)
			}
		}

		// Raw SQL reaches the database as written, so it uses the database's own placeholders.
		placeholder := db.pick("?", "$1")

		result, err := db.client.Exec(db.ctx, "UPDATE users SET age = age + 1 WHERE age < "+placeholder, 30)
		if err != nil {
			t.Fatalf("Exec returned error: %v", err)
		}
		affected, err := result.RowsAffected()
		assertAffected(t, "Exec", affected, err, 1)
		if loaded := loadUser(t, db, alice.ID); loaded.Age != 21 {
			t.Fatalf("expected alice to be 21 after the update, got %d", loaded.Age)
		}

		rows, err := db.client.Query(db.ctx, `
			SELECT u.name AS author, COUNT(p.id) AS post_count
			FROM users u
			LEFT JOIN posts p ON p.user_id = u.id
			WHERE u.age <= `+placeholder+`
			GROUP BY u.name
			ORDER BY u.name`, 30)
		if err != nil {
			t.Fatalf("Query returned error: %v", err)
		}
		defer rows.Close()

		var counts []authorPostCount
		for rows.Next() {
			var count authorPostCount
			if err := rows.StructScan(&count); err != nil {
				t.Fatalf("StructScan returned error: %v", err)
			}
			counts = append(counts, count)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("rows returned error: %v", err)
		}
		expected := []authorPostCount{
			{Author: "alice", PostCount: 2},
			{Author: "bob", PostCount: 1},
			{Author: "carol", PostCount: 0},
		}
		if !slices.Equal(counts, expected) {
			t.Fatalf("expected %+v, got %+v", expected, counts)
		}
	})
}

func TestExecAndQueryUseTransaction(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)

		err := db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
			if _, err := tx.Exec(db.ctx, "DELETE FROM users"); err != nil {
				return fmt.Errorf("Exec inside the transaction: %w", err)
			}

			rows, err := tx.Query(db.ctx, "SELECT COUNT(*) FROM users")
			if err != nil {
				return fmt.Errorf("Query inside the transaction: %w", err)
			}
			defer rows.Close()

			if !rows.Next() {
				return fmt.Errorf("expected one row, rows returned error: %v", rows.Err())
			}
			var remaining int
			if err := rows.Scan(&remaining); err != nil {
				return fmt.Errorf("Scan: %w", err)
			}
			if remaining != 0 {
				return fmt.Errorf("expected Query to see the delete made by Exec in the same transaction, got %d rows", remaining)
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("expected %v, got %v", errStop, err)
		}

		// The delete ran inside the transaction, so rolling back restores every row.
		assertUsers(t, db, users)
	})
}

func TestQueryKeepsPostgresQuestionMarkOperator(t *testing.T) {
	eachPostgres(t, func(t *testing.T, db *testDB) {
		// Here "?" is the jsonb operator that tests for a key. sqlrud turns "?" into "$1" in the SQL
		// it generates; doing the same to raw SQL would break this statement.
		rows, err := db.client.Query(db.ctx, `SELECT '{"admin": true}'::jsonb ? $1`, "admin")
		if err != nil {
			t.Fatalf("Query returned error: %v", err)
		}
		defer rows.Close()

		if !rows.Next() {
			t.Fatalf("expected one row, rows returned error: %v", rows.Err())
		}
		var hasKey bool
		if err := rows.Scan(&hasKey); err != nil {
			t.Fatalf("Scan returned error: %v", err)
		}
		if !hasKey {
			t.Fatal("expected the jsonb operator to find the key")
		}
	})
}
