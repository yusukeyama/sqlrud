package integration

import (
	"errors"
	"testing"

	"github.com/yusukeyama/sqlrud"
)

func TestWithDialectOnUnrecognizedDriver(t *testing.T) {
	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			// The same driver and database, but under a name that says nothing about the dialect.
			db := connect(t, engine, engine.aliasDriver, engine.dsn(t))
			db.createTable(t, usersTable)

			// Without a dialect sqlrud has no upsert syntax to offer.
			undetected := newUser("alice")
			undetected.ID = 1
			if err := db.client.CreateOrUpdate(db.ctx, &undetected); !errors.Is(err, sqlrud.ErrUnsupportedDialect) {
				t.Fatalf("expected ErrUnsupportedDialect, got %v", err)
			}
			db.assertCount(t, "users", 0)

			// With the dialect named, everything works as it does for a recognized driver:
			// placeholders, quoting, the generated key, and the upsert.
			client := sqlrud.New(db.pool, sqlrud.WithDialect(engine.dialect))

			alice := newUser("alice")
			if err := client.Create(db.ctx, &alice); err != nil {
				t.Fatalf("Create returned error: %v", err)
			}
			if alice.ID == 0 {
				t.Fatal("expected the generated key to be written back")
			}

			alice.Age = 21
			if err := client.CreateOrUpdate(db.ctx, &alice); err != nil {
				t.Fatalf("CreateOrUpdate returned error: %v", err)
			}
			loaded := user{ID: alice.ID}
			if err := client.First(db.ctx, &loaded); err != nil {
				t.Fatalf("First returned error: %v", err)
			}
			if loaded != alice {
				t.Fatalf("expected %+v, got %+v", alice, loaded)
			}

			// NewTx takes the same option for a transaction the caller owns.
			tx, err := db.pool.BeginTxx(db.ctx, nil)
			if err != nil {
				t.Fatalf("BeginTxx returned error: %v", err)
			}
			defer func() { _ = tx.Rollback() }()

			txClient := sqlrud.NewTx(tx, sqlrud.WithDialect(engine.dialect))
			alice.Age = 22
			if err := txClient.CreateOrUpdate(db.ctx, &alice); err != nil {
				t.Fatalf("CreateOrUpdate returned error: %v", err)
			}
			affected, err := txClient.Delete(db.ctx, &alice)
			assertAffected(t, "Delete", affected, err, 1)
			if err := tx.Commit(); err != nil {
				t.Fatalf("Commit returned error: %v", err)
			}
			db.assertCount(t, "users", 0)
		})
	}
}
