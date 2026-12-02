package integration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/lib/pq/pqerror"

	"github.com/yusukeyama/sqlrud"
)

const (
	// A database is tested only when its DSN is set. Both PostgreSQL drivers share one.
	mysqlDSNEnv    = "SQLRUD_TEST_MYSQL_DSN"
	postgresDSNEnv = "SQLRUD_TEST_POSTGRES_DSN"

	// requireDSNEnv turns a missing DSN into a failure instead of a skip. CI sets it so that a
	// misconfigured job cannot pass without running a single query.
	requireDSNEnv = "SQLRUD_TEST_REQUIRE_DSN"

	// The stock drivers registered a second time under names sqlrud does not recognize, the way
	// an instrumented or wrapped driver is. sqlrud cannot detect a dialect from these names.
	mysqlAliasDriver    = "sqlrud-integration-mysql"
	postgresAliasDriver = "sqlrud-integration-postgres"
	pgxAliasDriver      = "sqlrud-integration-pgx"

	// SQLSTATE codes of the PostgreSQL errors the tests expect, the way pgx reports them.
	pgUniqueViolation        = "23505"
	pgReadOnlySQLTransaction = "25006"
	pgLockNotAvailable       = "55P03"

	testTimeout    = time.Minute
	cleanupTimeout = 30 * time.Second
)

var errStop = errors.New("stop")

func init() {
	sql.Register(mysqlAliasDriver, &mysql.MySQLDriver{})
	sql.Register(postgresAliasDriver, &pq.Driver{})
	sql.Register(pgxAliasDriver, stdlib.GetDefaultDriver())
}

// engine is one database, reached through one driver, that the tests run against.
type engine struct {
	// name labels the subtest.
	name string
	// driver is the sqlx driver name, which sqlrud detects the dialect from.
	driver      string
	dialect     sqlrud.Dialect
	aliasDriver string
	dsn         func(t *testing.T) string
}

var (
	mysqlEngine = engine{
		name:        "mysql",
		driver:      "mysql",
		dialect:     sqlrud.MySQL,
		aliasDriver: mysqlAliasDriver,
		dsn:         func(t *testing.T) string { return mysqlDSN(t, false) },
	}
	// postgresEngine reaches PostgreSQL through lib/pq.
	postgresEngine = engine{
		name:        "postgres",
		driver:      "postgres",
		dialect:     sqlrud.Postgres,
		aliasDriver: postgresAliasDriver,
		dsn:         postgresDSN,
	}
	// pgxEngine reaches the same PostgreSQL server through pgx. pgx registers itself as "pgx"
	// and as "pgx/v5". sqlx knows the placeholder style of the first name only, so the second
	// is the one that works only because sqlrud detects the dialect itself.
	pgxEngine = engine{
		name:        "pgx",
		driver:      "pgx/v5",
		dialect:     sqlrud.Postgres,
		aliasDriver: pgxAliasDriver,
		dsn:         postgresDSN,
	}

	engines         = []engine{mysqlEngine, postgresEngine, pgxEngine}
	postgresEngines = []engine{postgresEngine, pgxEngine}
)

// testDB is a connection to one real database.
type testDB struct {
	engine engine
	ctx    context.Context
	// pool is the *sqlx.DB behind client. Tests use it for setup and to check results without
	// going through sqlrud.
	pool   *sqlx.DB
	client *sqlrud.Client
}

// eachDatabase runs test against every engine whose database has a DSN.
func eachDatabase(t *testing.T, test func(t *testing.T, db *testDB)) {
	t.Helper()
	eachEngine(t, engines, test)
}

// eachPostgres runs a test of something only PostgreSQL has, through each of its drivers.
func eachPostgres(t *testing.T, test func(t *testing.T, db *testDB)) {
	t.Helper()
	eachEngine(t, postgresEngines, test)
}

func eachEngine(t *testing.T, engines []engine, test func(t *testing.T, db *testDB)) {
	t.Helper()
	for _, engine := range engines {
		t.Run(engine.name, func(t *testing.T) {
			test(t, open(t, engine))
		})
	}
}

// open connects to engine under the driver name sqlrud detects its dialect from.
func open(t *testing.T, engine engine) *testDB {
	t.Helper()
	return connect(t, engine, engine.driver, engine.dsn(t))
}

func openMySQL(t *testing.T) *testDB {
	t.Helper()
	return open(t, mysqlEngine)
}

func openMySQLWithClientFoundRows(t *testing.T) *testDB {
	t.Helper()
	return connect(t, mysqlEngine, mysqlEngine.driver, mysqlDSN(t, true))
}

func openPostgres(t *testing.T) *testDB {
	t.Helper()
	return open(t, postgresEngine)
}

func openPgx(t *testing.T) *testDB {
	t.Helper()
	return open(t, pgxEngine)
}

// connect opens dsn with the named driver and puts a sqlrud client on top.
func connect(t *testing.T, engine engine, driverName, dsn string) *testDB {
	t.Helper()

	// Cleanups run last in, first out, so the context outlives every cleanup registered after it.
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	t.Cleanup(cancel)

	pool, err := sqlx.Open(driverName, dsn)
	if err != nil {
		t.Fatalf("failed to open %s: %v", engine.name, err)
	}
	t.Cleanup(func() {
		// Every sqlrud call must hand its connection back, rolled-back transactions included.
		if inUse := pool.Stats().InUse; inUse != 0 {
			t.Errorf("%d connections are still in use at the end of the test", inUse)
		}
		if err := pool.Close(); err != nil {
			t.Errorf("failed to close %s: %v", engine.name, err)
		}
	})
	if err := pool.PingContext(ctx); err != nil {
		t.Fatalf("failed to connect to %s: %v", engine.name, err)
	}

	db := &testDB{engine: engine, ctx: ctx, pool: pool, client: sqlrud.New(pool)}
	db.requireDisposableDatabase(t)
	return db
}

// dsnFromEnv returns the DSN in the named variable and skips the test when it is not set.
func dsnFromEnv(t *testing.T, name string) string {
	t.Helper()

	dsn := os.Getenv(name)
	if dsn == "" {
		if required, _ := strconv.ParseBool(os.Getenv(requireDSNEnv)); required {
			t.Fatalf("%s is not set, and %s requires it", name, requireDSNEnv)
		}
		t.Skipf("%s is not set", name)
	}
	return dsn
}

// mysqlDSN returns the MySQL DSN with the parameters the tests depend on, set here rather than
// trusting the environment to carry them. clientFoundRows makes an UPDATE report the rows it
// matched; MySQL's default, which every test but one runs with, is the rows it changed.
func mysqlDSN(t *testing.T, clientFoundRows bool) string {
	t.Helper()

	config, err := mysql.ParseDSN(dsnFromEnv(t, mysqlDSNEnv))
	if err != nil {
		t.Fatalf("%s is not a valid DSN: %v", mysqlDSNEnv, err)
	}
	config.ParseTime = true // scan DATETIME columns into time.Time
	config.ClientFoundRows = clientFoundRows
	return config.FormatDSN()
}

func postgresDSN(t *testing.T) string {
	t.Helper()
	return dsnFromEnv(t, postgresDSNEnv)
}

// requireDisposableDatabase stops the test unless the database looks like a throwaway one,
// because the tests drop and recreate tables with everyday names such as users.
func (db *testDB) requireDisposableDatabase(t *testing.T) {
	t.Helper()

	var name sql.NullString
	query := db.pick("SELECT DATABASE()", "SELECT current_database()")
	if err := db.pool.GetContext(db.ctx, &name, query); err != nil {
		t.Fatalf("failed to read the database name: %v", err)
	}
	if !strings.Contains(strings.ToLower(name.String), "test") {
		t.Fatalf("refusing to run against database %q: the tests drop tables, so its name must contain \"test\"", name.String)
	}
}

// pick returns the variant written for the database under test.
func (db *testDB) pick(forMySQL, forPostgres string) string {
	if db.engine.dialect == sqlrud.MySQL {
		return forMySQL
	}
	return forPostgres
}

// quote quotes a table name, schema-qualified or not, the way the database expects.
func (db *testDB) quote(name string) string {
	mark := db.pick("`", `"`)
	parts := strings.Split(name, ".")
	for index, part := range parts {
		parts[index] = mark + part + mark
	}
	return strings.Join(parts, ".")
}

// exec runs a setup statement directly on the pool.
func (db *testDB) exec(t *testing.T, query string) {
	t.Helper()
	if _, err := db.pool.ExecContext(db.ctx, query); err != nil {
		t.Fatalf("setup statement failed: %v\n%s", err, query)
	}
}

// cleanup runs a teardown statement with a deadline of its own, so it still runs after the
// test used up its time.
func (db *testDB) cleanup(t *testing.T, query string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if _, err := db.pool.ExecContext(ctx, query); err != nil {
		t.Errorf("cleanup statement failed: %v\n%s", err, query)
	}
}

// createTable creates the tables from scratch and drops them when the test ends.
func (db *testDB) createTable(t *testing.T, tables ...table) {
	t.Helper()
	for _, table := range tables {
		drop := "DROP TABLE IF EXISTS " + db.quote(table.name)
		db.exec(t, drop)
		db.exec(t, db.pick(table.mysql, table.postgres))
		t.Cleanup(func() { db.cleanup(t, drop) })
	}
}

// count returns the number of rows in a table, read on the pool and so outside any transaction.
func (db *testDB) count(t *testing.T, tableName string) int {
	t.Helper()
	var count int
	if err := db.pool.GetContext(db.ctx, &count, "SELECT COUNT(*) FROM "+db.quote(tableName)); err != nil {
		t.Fatalf("failed to count rows in %s: %v", tableName, err)
	}
	return count
}

func (db *testDB) assertCount(t *testing.T, tableName string, expected int) {
	t.Helper()
	if actual := db.count(t, tableName); actual != expected {
		t.Fatalf("expected %d rows in %s, got %d", expected, tableName, actual)
	}
}

// assertNoConnectionInUse fails when a connection has not come back to the pool, which is how a
// transaction that was neither committed nor rolled back shows up.
func (db *testDB) assertNoConnectionInUse(t *testing.T) {
	t.Helper()
	if inUse := db.pool.Stats().InUse; inUse != 0 {
		t.Fatalf("expected every connection to be back in the pool, %d still in use", inUse)
	}
}

// assertAffected checks the result of an Update or Delete.
func assertAffected(t *testing.T, operation string, affected int64, err error, expected int64) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s returned error: %v", operation, err)
	}
	if affected != expected {
		t.Fatalf("%s: expected %d rows affected, got %d", operation, expected, affected)
	}
}

// findUsers returns the users matching options.
func findUsers(t *testing.T, db *testDB, options ...sqlrud.QueryOption) []user {
	t.Helper()
	var users []user
	if err := db.client.Find(db.ctx, &users, options...); err != nil {
		t.Fatalf("Find returned error: %v", err)
	}
	return users
}

// loadUser reads one user by primary key.
func loadUser(t *testing.T, db *testDB, id int64) user {
	t.Helper()
	loaded := user{ID: id}
	if err := db.client.First(db.ctx, &loaded); err != nil {
		t.Fatalf("First returned error: %v", err)
	}
	return loaded
}

// assertUsers checks that the users table holds exactly expected, in primary key order.
func assertUsers(t *testing.T, db *testDB, expected []user) {
	t.Helper()
	actual := findUsers(t, db, sqlrud.OrderBy("ID", sqlrud.Asc))
	if !slices.Equal(actual, expected) {
		t.Fatalf("unexpected users:\nexpected %+v\ngot      %+v", expected, actual)
	}
}

func userNames(users []user) []string {
	names := make([]string, 0, len(users))
	for _, user := range users {
		names = append(names, user.Name)
	}
	return names
}

// isUniqueViolation reports whether err is the database rejecting a duplicate key.
func isUniqueViolation(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062 // ER_DUP_ENTRY
	}
	var pgxErr *pgconn.PgError
	if errors.As(err, &pgxErr) {
		return pgxErr.Code == pgUniqueViolation
	}
	return pq.As(err, pqerror.UniqueViolation) != nil
}

// isReadOnlyViolation reports whether err is the database rejecting a write in a read-only transaction.
func isReadOnlyViolation(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1792 // ER_CANT_EXECUTE_IN_READ_ONLY_TRANSACTION
	}
	var pgxErr *pgconn.PgError
	if errors.As(err, &pgxErr) {
		return pgxErr.Code == pgReadOnlySQLTransaction
	}
	return pq.As(err, pqerror.ReadOnlySQLTransaction) != nil
}

// isLockNotAvailable reports whether err is the database refusing, as NOWAIT asks it to, to wait
// for a row lock another transaction holds.
func isLockNotAvailable(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 3572 // ER_LOCK_NOWAIT
	}
	var pgxErr *pgconn.PgError
	if errors.As(err, &pgxErr) {
		return pgxErr.Code == pgLockNotAvailable
	}
	return pq.As(err, pqerror.LockNotAvailable) != nil
}
