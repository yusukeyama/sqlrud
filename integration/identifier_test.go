package integration

import (
	"slices"
	"testing"

	"github.com/yusukeyama/sqlrud"
)

func TestReservedWordIdentifiers(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, reservedWordOrdersTable)

		load := func(key int64) reservedWordOrder {
			t.Helper()
			loaded := reservedWordOrder{Select: key}
			if err := db.client.First(db.ctx, &loaded); err != nil {
				t.Fatalf("First returned error: %v", err)
			}
			return loaded
		}

		// The generated key is itself a reserved word: RETURNING "select" on PostgreSQL.
		first := reservedWordOrder{Order: 1, Group: "a", User: "alice", Key: "k1", CamelCase: "x"}
		second := reservedWordOrder{Order: 2, Group: "a", User: "bob", Key: "k2", CamelCase: "y"}
		third := reservedWordOrder{Order: 3, Group: "b", User: "carol", Key: "k3", CamelCase: "z"}
		for _, model := range []*reservedWordOrder{&first, &second, &third} {
			if err := db.client.Create(db.ctx, model); err != nil {
				t.Fatalf("Create returned error: %v", err)
			}
			if model.Select == 0 {
				t.Fatalf("expected the generated key to be written back for %+v", *model)
			}
		}
		if loaded := load(second.Select); loaded != second {
			t.Fatalf("expected %+v, got %+v", second, loaded)
		}

		var found []reservedWordOrder
		err := db.client.Find(
			db.ctx,
			&found,
			sqlrud.Where("Order", sqlrud.Gte(2)),
			sqlrud.Where("user", sqlrud.NotEq("nobody")),
			sqlrud.OrderBy("Key", sqlrud.Desc),
			sqlrud.Limit(5),
		)
		if err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if !slices.Equal(found, []reservedWordOrder{third, second}) {
			t.Fatalf("expected the third and second rows, got %+v", found)
		}

		second.User = "bobby"
		second.CamelCase = "yy"
		affected, err := db.client.Update(db.ctx, &second)
		assertAffected(t, "Update", affected, err, 1)
		if loaded := load(second.Select); loaded != second {
			t.Fatalf("expected %+v, got %+v", second, loaded)
		}

		affected, err = db.client.Update(
			db.ctx,
			&reservedWordOrder{Group: "c"},
			sqlrud.Columns("Group"),
			sqlrud.Where("User", sqlrud.In("alice", "carol")),
		)
		assertAffected(t, "Update with Where", affected, err, 2)

		// The upsert names the reserved key as its conflict target and assigns every other column.
		second.Order = 20
		if err := db.client.CreateOrUpdate(db.ctx, &second); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		if loaded := load(second.Select); loaded != second {
			t.Fatalf("expected %+v, got %+v", second, loaded)
		}

		affected, err = db.client.Delete(db.ctx, &reservedWordOrder{}, sqlrud.Where("Group", sqlrud.Eq("c")))
		assertAffected(t, "Delete with Where", affected, err, 2)
		affected, err = db.client.Delete(db.ctx, &second)
		assertAffected(t, "Delete", affected, err, 1)
		db.assertCount(t, "order", 0)
	})
}

func TestReservedWordCompositePrimaryKey(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		db.createTable(t, reservedWordGroupsTable)

		// Inserts, then updates through ON CONFLICT ("from", "to") or ON DUPLICATE KEY UPDATE.
		edge := reservedWordGroup{From: 1, To: 2, Limit: 10}
		if err := db.client.CreateOrUpdate(db.ctx, &edge); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		edge.Limit = 20
		if err := db.client.CreateOrUpdate(db.ctx, &edge); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}
		if err := db.client.Create(db.ctx, &reservedWordGroup{From: 1, To: 3, Limit: 30}); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}

		loaded := reservedWordGroup{From: 1, To: 2}
		if err := db.client.First(db.ctx, &loaded); err != nil {
			t.Fatalf("First returned error: %v", err)
		}
		if loaded != edge {
			t.Fatalf("expected %+v, got %+v", edge, loaded)
		}

		edge.Limit = 25
		affected, err := db.client.Update(db.ctx, &edge)
		assertAffected(t, "Update", affected, err, 1)
		affected, err = db.client.Delete(db.ctx, &reservedWordGroup{From: 1, To: 3})
		assertAffected(t, "Delete", affected, err, 1)

		var remaining []reservedWordGroup
		if err := db.client.Find(db.ctx, &remaining); err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if !slices.Equal(remaining, []reservedWordGroup{edge}) {
			t.Fatalf("expected only %+v to remain, got %+v", edge, remaining)
		}
	})
}

func TestSchemaQualifiedTableName(t *testing.T) {
	eachDatabase(t, func(t *testing.T, db *testDB) {
		// CREATE SCHEMA makes a schema on PostgreSQL and, being a synonym there, a database on MySQL.
		// Either way the table is addressed as schema.table, with each part quoted on its own.
		db.exec(t, "CREATE SCHEMA IF NOT EXISTS "+qualifiedSchema)
		t.Cleanup(func() { db.cleanup(t, "DROP SCHEMA IF EXISTS "+qualifiedSchema) })
		db.createTable(t, qualifiedUsersTable)

		alice := qualifiedUser{Name: "alice"}
		if err := db.client.Create(db.ctx, &alice); err != nil {
			t.Fatalf("Create returned error: %v", err)
		}
		if alice.ID == 0 {
			t.Fatal("expected the generated key to be written back")
		}

		loaded := qualifiedUser{ID: alice.ID}
		if err := db.client.First(db.ctx, &loaded); err != nil {
			t.Fatalf("First returned error: %v", err)
		}
		if loaded != alice {
			t.Fatalf("expected %+v, got %+v", alice, loaded)
		}

		alice.Name = "alicia"
		affected, err := db.client.Update(db.ctx, &alice)
		assertAffected(t, "Update", affected, err, 1)

		alice.Name = "ali"
		if err := db.client.CreateOrUpdate(db.ctx, &alice); err != nil {
			t.Fatalf("CreateOrUpdate returned error: %v", err)
		}

		var found []qualifiedUser
		err = db.client.Find(db.ctx, &found, sqlrud.Where("Name", sqlrud.Eq("ali")), sqlrud.OrderBy("ID", sqlrud.Asc))
		if err != nil {
			t.Fatalf("Find returned error: %v", err)
		}
		if !slices.Equal(found, []qualifiedUser{alice}) {
			t.Fatalf("expected only %+v, got %+v", alice, found)
		}

		affected, err = db.client.Delete(db.ctx, &alice)
		assertAffected(t, "Delete", affected, err, 1)
		db.assertCount(t, qualifiedUsersTable.name, 0)
	})
}
