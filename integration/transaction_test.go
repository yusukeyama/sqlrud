package integration

import (
	"database/sql"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/yusukeyama/sqlrud"
)

func TestTransactionCommits(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		err := db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
			alice := newUser("alice")
			if err := tx.Create(db.ctx, &alice); err != nil {
				return err
			}
			// The transaction reads its own write, which no other connection can see yet.
			if err := tx.First(db.ctx, &user{ID: alice.ID}); err != nil {
				return fmt.Errorf("First inside the transaction: %w", err)
			}
			db.assertCount(t, "users", 0)
			return nil
		})
		if err != nil {
			t.Fatalf("Transaction returned error: %v", err)
		}
		db.assertCount(t, "users", 1)
	})
}

func TestTransactionRollsBackOnError(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		err := db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
			alice := newUser("alice")
			if err := tx.Create(db.ctx, &alice); err != nil {
				return fmt.Errorf("Create inside the transaction: %w", err)
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("expected %v, got %v", errStop, err)
		}
		db.assertNoConnectionInUse(t)
		db.assertCount(t, "users", 0)
	})
}

func TestTransactionRollsBackOnPanic(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		func() {
			defer func() {
				if recovered := recover(); recovered != "stop" {
					t.Fatalf("expected panic %q, got %v", "stop", recovered)
				}
			}()
			_ = db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
				alice := newUser("alice")
				if err := tx.Create(db.ctx, &alice); err != nil {
					t.Errorf("Create returned error: %v", err)
				}
				panic("stop")
			})
		}()

		// An abandoned transaction would keep its connection and hide the row just the same,
		// so the returned connection is what shows the rollback happened.
		db.assertNoConnectionInUse(t)
		db.assertCount(t, "users", 0)
	})
}

func TestTransactionRollsBackOnGoexit(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		// t.FailNow ends the goroutine with runtime.Goexit, which is neither an error nor a panic.
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
				alice := newUser("alice")
				if err := tx.Create(db.ctx, &alice); err != nil {
					t.Errorf("Create returned error: %v", err)
				}
				runtime.Goexit()
				return nil
			})
		}()
		<-done

		db.assertNoConnectionInUse(t)
		db.assertCount(t, "users", 0)
	})
}

func TestNestedTransactionJoinsOuterTransaction(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		// insertBoth creates alice in a transaction and bob in a transaction nested in it,
		// which ends with nestedResult.
		insertBoth := func(outer *sqlrud.Client, nestedResult error) error {
			alice := newUser("alice")
			if err := outer.Create(db.ctx, &alice); err != nil {
				return fmt.Errorf("Create in the outer transaction: %w", err)
			}
			return outer.Transaction(db.ctx, func(inner *sqlrud.Client) error {
				bob := newUser("bob")
				if err := inner.Create(db.ctx, &bob); err != nil {
					return fmt.Errorf("Create in the nested transaction: %w", err)
				}
				return nestedResult
			})
		}

		// The nested transaction succeeds, but it did not commit on its own: rolling back the
		// outer one takes its insert along.
		err := db.client.Transaction(db.ctx, func(outer *sqlrud.Client) error {
			if err := insertBoth(outer, nil); err != nil {
				return err
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("expected %v, got %v", errStop, err)
		}
		db.assertCount(t, "users", 0)

		// A nested error only travels to the outer function. If that function carries on,
		// the nested insert is committed with the rest: there is no savepoint to return to.
		err = db.client.Transaction(db.ctx, func(outer *sqlrud.Client) error {
			if err := insertBoth(outer, errStop); !errors.Is(err, errStop) {
				return fmt.Errorf("expected the nested transaction to return %v, got %v", errStop, err)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Transaction returned error: %v", err)
		}
		names := userNames(findUsers(t, db, sqlrud.OrderBy("Name", sqlrud.Asc)))
		if !slices.Equal(names, []string{"alice", "bob"}) {
			t.Fatalf("expected alice and bob to be committed, got %v", names)
		}
	})
}

func TestTransactionOptionsReachTheDatabase(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)

		var found []user
		err := db.client.TransactionOptions(db.ctx, &sql.TxOptions{ReadOnly: true}, func(tx *sqlrud.Client) error {
			if err := tx.Find(db.ctx, &found, sqlrud.OrderBy("ID", sqlrud.Asc)); err != nil {
				return fmt.Errorf("Find in the read-only transaction: %w", err)
			}
			eve := newUser("eve")
			return tx.Create(db.ctx, &eve)
		})
		if !isReadOnlyViolation(err) {
			t.Fatalf("expected the database to reject a write in a read-only transaction, got %v", err)
		}
		if !slices.Equal(found, users) {
			t.Fatalf("expected the read-only transaction to read %+v, got %+v", users, found)
		}
		assertUsers(t, db, users)
	})
}

func TestForUpdateLocksTheRecordsItReads(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)
		users := seedUsers(t, db)
		alice, bob := users[0], users[1]

		// tryLock asks for the lock on a row from outside the transaction, through the pool,
		// and gives up at once instead of waiting.
		tryLock := func(id int64) error {
			var locked int64
			query := db.pick(
				"SELECT id FROM users WHERE id = ? FOR UPDATE NOWAIT",
				"SELECT id FROM users WHERE id = $1 FOR UPDATE NOWAIT",
			)
			return db.pool.GetContext(db.ctx, &locked, query, id)
		}

		err := db.client.Transaction(db.ctx, func(tx *sqlrud.Client) error {
			// A plain read takes no lock, so the lock found below comes from ForUpdate.
			if err := tx.First(db.ctx, &user{ID: alice.ID}); err != nil {
				return fmt.Errorf("First: %w", err)
			}
			if err := tryLock(alice.ID); err != nil {
				return fmt.Errorf("expected alice's row to be free after a plain read, got %w", err)
			}

			if err := tx.First(db.ctx, &user{ID: alice.ID}, sqlrud.ForUpdate()); err != nil {
				return fmt.Errorf("First with ForUpdate: %w", err)
			}
			if err := tryLock(alice.ID); !isLockNotAvailable(err) {
				return fmt.Errorf("expected First to lock alice's row, got %v", err)
			}

			var found []user
			if err := tx.Find(db.ctx, &found, sqlrud.Where("ID", sqlrud.Eq(bob.ID)), sqlrud.ForUpdate()); err != nil {
				return fmt.Errorf("Find with ForUpdate: %w", err)
			}
			if err := tryLock(bob.ID); !isLockNotAvailable(err) {
				return fmt.Errorf("expected Find to lock bob's row, got %v", err)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Transaction returned error: %v", err)
		}

		// The locks end with the transaction.
		for _, locked := range []user{alice, bob} {
			if err := tryLock(locked.ID); err != nil {
				t.Fatalf("expected %s's row to be free after the transaction, got %v", locked.Name, err)
			}
		}
	})
}

func TestNewTxRunsInsideCallerTransaction(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, usersTable)

		countInside := func(tx *sqlx.Tx) int {
			t.Helper()
			var count int
			if err := tx.GetContext(db.ctx, &count, "SELECT COUNT(*) FROM users"); err != nil {
				t.Fatalf("failed to count rows inside the transaction: %v", err)
			}
			return count
		}

		tx, err := db.pool.BeginTxx(db.ctx, nil)
		if err != nil {
			t.Fatalf("BeginTxx returned error: %v", err)
		}
		// Rollback after a commit only reports that the transaction is done.
		defer func() { _ = tx.Rollback() }()
		client := sqlrud.NewTx(tx)

		alice := newUser("alice")
		if err := client.Create(db.ctx, &alice); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if alice.ID == 0 {
			t.Fatal("expected the generated key to be written back inside the transaction")
		}
		if err := client.First(db.ctx, &user{ID: alice.ID}); err != nil {
			t.Fatalf("First returned error: %v", err)
		}
		db.assertCount(t, "users", 0)

		// Transaction on this client joins the caller's transaction. Whatever the function
		// returns, sqlrud neither rolls back nor commits a transaction it did not start.
		err = client.Transaction(db.ctx, func(inner *sqlrud.Client) error {
			bob := newUser("bob")
			if err := inner.Create(db.ctx, &bob); err != nil {
				return fmt.Errorf("Create in the joined transaction: %w", err)
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("expected %v, got %v", errStop, err)
		}
		if count := countInside(tx); count != 2 {
			t.Fatalf("expected the transaction to still hold 2 rows after the error, got %d", count)
		}
		err = client.Transaction(db.ctx, func(inner *sqlrud.Client) error {
			carol := newUser("carol")
			return inner.Create(db.ctx, &carol)
		})
		if err != nil {
			t.Fatalf("Transaction returned error: %v", err)
		}
		db.assertCount(t, "users", 0)

		if err := tx.Commit(); err != nil {
			t.Fatalf("Commit returned error: %v", err)
		}
		db.assertCount(t, "users", 3)

		// The caller's rollback discards what sqlrud wrote.
		rolledBack, err := db.pool.BeginTxx(db.ctx, nil)
		if err != nil {
			t.Fatalf("BeginTxx returned error: %v", err)
		}
		defer func() { _ = rolledBack.Rollback() }()
		affected, err := sqlrud.NewTx(rolledBack).Delete(db.ctx, &user{ID: alice.ID})
		assertAffected(t, "Delete", affected, err, 1)
		if count := countInside(rolledBack); count != 2 {
			t.Fatalf("expected the transaction to see 2 rows after the delete, got %d", count)
		}
		if err := rolledBack.Rollback(); err != nil {
			t.Fatalf("Rollback returned error: %v", err)
		}
		db.assertCount(t, "users", 3)
	})
}
