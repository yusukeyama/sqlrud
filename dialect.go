package sqlrud

import (
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

// Dialect selects the SQL syntax a Client generates.
type Dialect string

const (
	// Postgres generates PostgreSQL syntax.
	Postgres Dialect = "postgres"
	// MySQL generates MySQL syntax.
	MySQL Dialect = "mysql"

	// dialectUnknown generates portable SQL: identifiers are not quoted and upserts are not supported.
	dialectUnknown Dialect = ""
)

// Option configures a Client created by New or NewTx.
type Option func(*clientOptions)

type clientOptions struct {
	dialect    Dialect
	hasDialect bool
}

// WithDialect sets the SQL dialect instead of detecting it from the sqlx driver name.
// Use it when the driver is registered under a name sqlrud does not recognize,
// such as an instrumented or wrapped driver.
func WithDialect(dialect Dialect) Option {
	return func(options *clientOptions) {
		options.dialect = dialect
		options.hasDialect = true
	}
}

func resolveDialect(driverName string, options []Option) Dialect {
	var config clientOptions
	for _, option := range options {
		if option != nil {
			option(&config)
		}
	}
	if !config.hasDialect {
		return dialectForDriver(driverName)
	}

	switch config.dialect {
	case Postgres, MySQL:
		return config.dialect
	default:
		panic(fmt.Sprintf("sqlrud: unsupported dialect %q", string(config.dialect)))
	}
}

func dialectForDriver(driverName string) Dialect {
	switch strings.ToLower(driverName) {
	case "postgres", "pgx", "pgx/v5", "pq-timeouts", "cloudsqlpostgres", "nrpostgres":
		return Postgres
	case "mysql", "nrmysql":
		return MySQL
	default:
		return dialectUnknown
	}
}

// bindType returns the placeholder style for dialect.
// An unknown dialect falls back to what sqlx knows about driverName.
func (dialect Dialect) bindType(driverName string) int {
	switch dialect {
	case Postgres:
		return sqlx.DOLLAR
	case MySQL:
		return sqlx.QUESTION
	default:
		return sqlx.BindType(driverName)
	}
}

// quote quotes one identifier for dialect.
// Identifiers pass validIdentifier before they reach a query, so they never contain a quote character.
func (dialect Dialect) quote(identifier string) string {
	switch dialect {
	case Postgres:
		return `"` + identifier + `"`
	case MySQL:
		return "`" + identifier + "`"
	default:
		return identifier
	}
}

func (dialect Dialect) quoteAll(identifiers []string) []string {
	quoted := make([]string, len(identifiers))
	for index, identifier := range identifiers {
		quoted[index] = dialect.quote(identifier)
	}
	return quoted
}

// quotePath quotes each part of a dotted identifier such as schema.table.
func (dialect Dialect) quotePath(path string) string {
	return strings.Join(dialect.quoteAll(strings.Split(path, ".")), ".")
}
