package sqlrud

import "errors"

var (
	ErrInvalidModel        = errors.New("sqlrud: model must be a struct or a pointer to struct")
	ErrInvalidDestination  = errors.New("sqlrud: destination must be a pointer to struct or slice")
	ErrInvalidIdentifier   = errors.New("sqlrud: invalid identifier")
	ErrDuplicateColumn     = errors.New("sqlrud: duplicate column")
	ErrAmbiguousField      = errors.New("sqlrud: ambiguous field")
	ErrMissingPrimaryKey   = errors.New("sqlrud: model has no primary key")
	ErrMissingPrimaryValue = errors.New("sqlrud: primary key value is empty")
	ErrMissingWhere        = errors.New("sqlrud: update or delete requires conditions or a primary key value")
	ErrPrimaryKeyWithWhere = errors.New("sqlrud: a primary key value cannot be combined with Where conditions")
	ErrMissingColumns      = errors.New("sqlrud: update with Where requires Columns")
	ErrColumnNotUpdatable  = errors.New("sqlrud: column cannot be updated")
	ErrNoColumns           = errors.New("sqlrud: no writable columns")
	ErrUnknownField        = errors.New("sqlrud: unknown field")
	ErrEmptyIn             = errors.New("sqlrud: IN predicate requires at least one value")
	ErrNoConditions        = errors.New("sqlrud: Or and And require at least one condition")
	ErrUnsupportedOption   = errors.New("sqlrud: unsupported option")
	ErrUnsupportedDialect  = errors.New("sqlrud: unsupported dialect")
)
