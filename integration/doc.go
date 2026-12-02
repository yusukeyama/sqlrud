// Package integration runs sqlrud's public API against real MySQL and PostgreSQL servers.
//
// It is a module of its own, so the database drivers it needs never become dependencies of
// sqlrud. That also lets it follow the current driver releases, which need a newer Go than
// sqlrud itself supports. PostgreSQL is tested through both lib/pq and pgx, on the same server.
// Each database is tested only when its DSN is set:
//
//	SQLRUD_TEST_MYSQL_DSN='root:sqlrud@tcp(127.0.0.1:3306)/sqlrud_test'
//	SQLRUD_TEST_POSTGRES_DSN='postgres://postgres:sqlrud@127.0.0.1:5432/sqlrud_test?sslmode=disable'
//
// The tests drop and recreate tables such as users and order, so they refuse to run unless the
// database name contains "test". Set SQLRUD_TEST_REQUIRE_DSN=1 to fail instead of skip when a
// DSN is missing.
package integration
