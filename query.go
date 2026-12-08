package sqlrud

import (
	"fmt"
	"reflect"
	"strings"
)

// Direction controls ORDER BY direction.
type Direction string

const (
	// Asc sorts results in ascending order.
	Asc Direction = "ASC"
	// Desc sorts results in descending order.
	Desc Direction = "DESC"
)

// Predicate represents a safe field comparison used by Where.
type Predicate struct {
	operator string
	values   []any
	noValue  bool
}

// Eq builds an equality predicate.
func Eq(value any) Predicate {
	return Predicate{operator: "=", values: []any{value}}
}

// NotEq builds an inequality predicate.
func NotEq(value any) Predicate {
	return Predicate{operator: "<>", values: []any{value}}
}

// Gt builds a greater-than predicate.
func Gt(value any) Predicate {
	return Predicate{operator: ">", values: []any{value}}
}

// Gte builds a greater-than-or-equal predicate.
func Gte(value any) Predicate {
	return Predicate{operator: ">=", values: []any{value}}
}

// Lt builds a less-than predicate.
func Lt(value any) Predicate {
	return Predicate{operator: "<", values: []any{value}}
}

// Lte builds a less-than-or-equal predicate.
func Lte(value any) Predicate {
	return Predicate{operator: "<=", values: []any{value}}
}

// Like builds a LIKE predicate.
func Like(value any) Predicate {
	return Predicate{operator: "LIKE", values: []any{value}}
}

// In builds an IN predicate.
func In(values ...any) Predicate {
	return Predicate{operator: "IN", values: expandValues(values)}
}

// NotIn builds a NOT IN predicate.
func NotIn(values ...any) Predicate {
	return Predicate{operator: "NOT IN", values: expandValues(values)}
}

// IsNull builds an IS NULL predicate.
func IsNull() Predicate {
	return Predicate{operator: "IS NULL", noValue: true}
}

// IsNotNull builds an IS NOT NULL predicate.
func IsNotNull() Predicate {
	return Predicate{operator: "IS NOT NULL", noValue: true}
}

// QueryOption configures CRUD queries.
type QueryOption interface {
	applyQuery(*queryOptions) error
}

type queryOptionFunc func(*queryOptions) error

func (function queryOptionFunc) applyQuery(options *queryOptions) error {
	return function(options)
}

// filter is one condition of a WHERE clause: a predicate on one field, or a group of filters that
// And or Or joins.
type filter struct {
	field     string
	predicate Predicate
	// operator is the AND or OR that joins filters. It is empty for a predicate on a field.
	operator string
	filters  []filter
}

type order struct {
	field     string
	direction Direction
}

type queryOptions struct {
	filters   []filter
	orders    []order
	columns   []string
	limit     *int
	offset    *int
	forUpdate bool
}

// condition is the QueryOption that Where, And, and Or return. And and Or recognize the
// conditions they join by this type.
type condition struct {
	filter filter
	// err is a mistake found while building the condition. Where, And, and Or cannot return an
	// error, so it is reported when the condition is applied.
	err error
}

func (condition condition) applyQuery(options *queryOptions) error {
	if condition.err != nil {
		return condition.err
	}
	options.filters = append(options.filters, condition.filter)
	return nil
}

// Where adds a condition on field, which can be either a struct field name or db column name.
// The conditions passed to one call are joined with AND; use Or to join them with OR.
func Where(field string, predicate Predicate) QueryOption {
	return condition{filter: filter{field: field, predicate: predicate}}
}

// Or matches the records that satisfy at least one of conditions, each of which is a Where, an
// And, or another Or. An Or without conditions fails with ErrNoConditions, and one given any other
// option fails with ErrUnsupportedOption.
func Or(conditions ...QueryOption) QueryOption {
	return group("Or", "OR", conditions)
}

// And matches the records that satisfy all of conditions, each of which is a Where, an Or, or
// another And. The conditions passed to one call are already joined with AND, so And is needed
// only to group conditions inside Or. It fails the way Or does.
func And(conditions ...QueryOption) QueryOption {
	return group("And", "AND", conditions)
}

// group joins conditions with operator. name is the function that called it, for error messages.
func group(name, operator string, conditions []QueryOption) QueryOption {
	filters := make([]filter, 0, len(conditions))
	for _, option := range conditions {
		if option == nil {
			continue
		}
		member, ok := option.(condition)
		if !ok {
			return condition{err: fmt.Errorf("%w: %s accepts only Where, And, and Or", ErrUnsupportedOption, name)}
		}
		if member.err != nil {
			return member
		}
		filters = append(filters, member.filter)
	}
	// SQL has no empty group. Reading one as true or false would let a list of conditions that
	// happens to be empty select every record or none without saying so.
	if len(filters) == 0 {
		return condition{err: ErrNoConditions}
	}
	return condition{filter: filter{operator: operator, filters: filters}}
}

// OrderBy adds an ORDER BY clause.
func OrderBy(field string, direction Direction) QueryOption {
	return queryOptionFunc(func(options *queryOptions) error {
		if direction != Asc && direction != Desc {
			return fmt.Errorf("%w: order direction %q", ErrInvalidIdentifier, direction)
		}
		options.orders = append(options.orders, order{field: field, direction: direction})
		return nil
	})
}

// Columns limits Update to the named fields. Each name can be a struct field name or db column name.
// Named fields are written even when they hold the zero value, including fields tagged omitempty.
// Update requires Columns when Where is used.
func Columns(fields ...string) QueryOption {
	return queryOptionFunc(func(options *queryOptions) error {
		if len(fields) == 0 {
			return fmt.Errorf("%w: Columns requires at least one field", ErrNoColumns)
		}
		options.columns = append(options.columns, fields...)
		return nil
	})
}

// Limit adds a LIMIT clause to Find.
func Limit(limit int) QueryOption {
	return queryOptionFunc(func(options *queryOptions) error {
		if limit < 0 {
			return fmt.Errorf("sqlrud: limit must be greater than or equal to zero")
		}
		options.limit = &limit
		return nil
	})
}

// Offset adds an OFFSET clause to First or Find. On MySQL, Find requires Limit as well;
// First always reads one record, so it does not.
func Offset(offset int) QueryOption {
	return queryOptionFunc(func(options *queryOptions) error {
		if offset < 0 {
			return fmt.Errorf("sqlrud: offset must be greater than or equal to zero")
		}
		options.offset = &offset
		return nil
	})
}

// ForUpdate locks the records First or Find reads until the transaction ends, so that other
// transactions wait to update, delete, or lock them. It requires a transaction, because outside
// one the lock would end with the statement, and it is supported on PostgreSQL and MySQL.
// On MySQL the table must use a transactional storage engine such as InnoDB: MyISAM tables do
// not support transactions, so ForUpdate does not protect them.
func ForUpdate() QueryOption {
	return queryOptionFunc(func(options *queryOptions) error {
		options.forUpdate = true
		return nil
	})
}

func collectOptions(queryOptionsList []QueryOption) (queryOptions, error) {
	var options queryOptions
	for _, queryOption := range queryOptionsList {
		if queryOption == nil {
			continue
		}
		if err := queryOption.applyQuery(&options); err != nil {
			return queryOptions{}, err
		}
	}
	return options, nil
}

func (options queryOptions) validateFind() error {
	if len(options.columns) > 0 {
		return fmt.Errorf("%w: Columns is only supported by Update", ErrUnsupportedOption)
	}
	return nil
}

// validateFirst rejects options that First would otherwise silently ignore. First reads one
// record, so it has no use for Limit, and without Where it reads the record the primary key
// identifies, which leaves OrderBy and Offset nothing to choose from.
func (options queryOptions) validateFirst() error {
	if len(options.columns) > 0 {
		return fmt.Errorf("%w: Columns is only supported by Update", ErrUnsupportedOption)
	}
	if options.limit != nil {
		return fmt.Errorf("%w: Limit is only supported by Find", ErrUnsupportedOption)
	}
	if len(options.filters) == 0 && (len(options.orders) > 0 || options.offset != nil) {
		return fmt.Errorf("%w: First takes OrderBy and Offset only with Where", ErrUnsupportedOption)
	}
	return nil
}

// validateCount rejects every option but conditions. Count returns one number, which ordering,
// pagination, and locking have nothing to apply to.
func (options queryOptions) validateCount() error {
	if len(options.columns) > 0 || len(options.orders) > 0 || options.limit != nil || options.offset != nil || options.forUpdate {
		return fmt.Errorf("%w: Count accepts only Where, And, and Or", ErrUnsupportedOption)
	}
	return nil
}

// validateMutation rejects options that Update and Delete would otherwise silently ignore.
func (options queryOptions) validateMutation() error {
	if len(options.orders) > 0 {
		return fmt.Errorf("%w: OrderBy is only supported by First and Find", ErrUnsupportedOption)
	}
	if options.limit != nil {
		return fmt.Errorf("%w: Limit is only supported by Find", ErrUnsupportedOption)
	}
	if options.offset != nil {
		return fmt.Errorf("%w: Offset is only supported by First and Find", ErrUnsupportedOption)
	}
	if options.forUpdate {
		return fmt.Errorf("%w: ForUpdate is only supported by First and Find", ErrUnsupportedOption)
	}
	return nil
}

func (options queryOptions) validateDelete() error {
	if err := options.validateMutation(); err != nil {
		return err
	}
	if len(options.columns) > 0 {
		return fmt.Errorf("%w: Columns is only supported by Update", ErrUnsupportedOption)
	}
	return nil
}

func buildSelect(info *modelInfo, options queryOptions, dialect Dialect) (string, []any, error) {
	if dialect == MySQL && options.offset != nil && options.limit == nil {
		return "", nil, fmt.Errorf("%w: Offset without Limit is not supported by MySQL", ErrUnsupportedOption)
	}

	query := fmt.Sprintf("SELECT %s FROM %s", strings.Join(dialect.quoteAll(info.selectColumns()), ", "), dialect.quotePath(info.table))
	where, args, err := buildWhere(info, options.filters, dialect)
	if err != nil {
		return "", nil, err
	}
	if where != "" {
		query += " WHERE " + where
	}

	if len(options.orders) > 0 {
		orders := make([]string, 0, len(options.orders))
		for _, order := range options.orders {
			column, err := info.resolveColumn(order.field)
			if err != nil {
				return "", nil, err
			}
			orders = append(orders, fmt.Sprintf("%s %s", dialect.quote(column), order.direction))
		}
		query += " ORDER BY " + strings.Join(orders, ", ")
	}

	if options.limit != nil {
		query += " LIMIT ?"
		args = append(args, *options.limit)
	}
	if options.offset != nil {
		query += " OFFSET ?"
		args = append(args, *options.offset)
	}
	// Both PostgreSQL and MySQL take the locking clause after LIMIT and OFFSET.
	if options.forUpdate {
		query += " FOR UPDATE"
	}

	return query, args, nil
}

func buildWhere(info *modelInfo, filters []filter, dialect Dialect) (string, []any, error) {
	if len(filters) == 0 {
		return "", nil, nil
	}
	return joinFilters(info, filters, "AND", dialect)
}

// joinFilters builds each of filters and joins them with operator.
func joinFilters(info *modelInfo, filters []filter, operator string, dialect Dialect) (string, []any, error) {
	parts := make([]string, 0, len(filters))
	args := make([]any, 0, len(filters))
	for _, filter := range filters {
		clause, values, err := filter.build(info, dialect)
		if err != nil {
			return "", nil, err
		}
		parts = append(parts, clause)
		args = append(args, values...)
	}

	return strings.Join(parts, " "+operator+" "), args, nil
}

func (filter filter) build(info *modelInfo, dialect Dialect) (string, []any, error) {
	if filter.operator != "" {
		clause, args, err := joinFilters(info, filter.filters, filter.operator, dialect)
		if err != nil {
			return "", nil, err
		}
		// AND binds tighter than OR, so a group keeps its own parentheses wherever it ends up.
		return "(" + clause + ")", args, nil
	}

	column, err := info.resolveColumn(filter.field)
	if err != nil {
		return "", nil, err
	}
	return filter.predicate.build(dialect.quote(column))
}

func (predicate Predicate) build(column string) (string, []any, error) {
	if predicate.operator == "" {
		return "", nil, fmt.Errorf("sqlrud: predicate operator is empty")
	}

	if predicate.noValue {
		return fmt.Sprintf("%s %s", column, predicate.operator), nil, nil
	}

	if predicate.operator == "IN" || predicate.operator == "NOT IN" {
		if len(predicate.values) == 0 {
			return "", nil, ErrEmptyIn
		}
		placeholders := make([]string, len(predicate.values))
		for index := range placeholders {
			placeholders[index] = "?"
		}
		return fmt.Sprintf("%s %s (%s)", column, predicate.operator, strings.Join(placeholders, ", ")), predicate.values, nil
	}

	if len(predicate.values) != 1 {
		return "", nil, fmt.Errorf("sqlrud: predicate %s requires one value", predicate.operator)
	}

	return fmt.Sprintf("%s %s ?", column, predicate.operator), predicate.values, nil
}

func expandValues(values []any) []any {
	if len(values) != 1 || values[0] == nil {
		return values
	}

	value := reflect.ValueOf(values[0])
	if value.Kind() != reflect.Slice && value.Kind() != reflect.Array {
		return values
	}
	if value.Type().Elem().Kind() == reflect.Uint8 {
		return values
	}

	expanded := make([]any, 0, value.Len())
	for index := 0; index < value.Len(); index++ {
		expanded = append(expanded, value.Index(index).Interface())
	}
	return expanded
}
