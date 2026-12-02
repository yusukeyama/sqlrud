package sqlrud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/jmoiron/sqlx/reflectx"
)

// snakeCaseMapper maps struct fields to columns the same way model metadata does.
// Every Client shares it so sqlx builds its reflection cache once per model type.
var snakeCaseMapper = reflectx.NewMapperFunc("db", toSnakeCase)

// Client runs CRUD operations through sqlx.
type Client struct {
	db       *sqlx.DB
	ext      sqlx.ExtContext
	bindType int
	dialect  Dialect
}

// New creates a Client that executes queries through db.
// The SQL dialect is detected from the sqlx driver name unless WithDialect is given.
func New(db *sqlx.DB, options ...Option) *Client {
	if db == nil {
		panic("sqlrud: nil *sqlx.DB")
	}
	driverName := db.DriverName()
	dialect := resolveDialect(driverName, options)
	// Use a private sqlx wrapper so sqlrud's field mapping does not mutate the caller's DB.
	mappedDB := sqlx.NewDb(db.DB, driverName)
	mappedDB.Mapper = snakeCaseMapper
	return &Client{
		db:       mappedDB,
		ext:      mappedDB,
		bindType: dialect.bindType(driverName),
		dialect:  dialect,
	}
}

// NewTx creates a Client that executes queries inside tx.
// The caller keeps ownership of tx and must commit or roll it back.
// Transaction and TransactionOptions called on the returned Client join tx.
func NewTx(tx *sqlx.Tx, options ...Option) *Client {
	if tx == nil || tx.Tx == nil {
		panic("sqlrud: nil *sqlx.Tx")
	}
	driverName := tx.DriverName()
	dialect := resolveDialect(driverName, options)
	// Use a private sqlx wrapper so sqlrud's field mapping does not mutate the caller's Tx.
	mappedTx := &sqlx.Tx{Tx: tx.Tx, Mapper: snakeCaseMapper}
	return &Client{
		ext:      mappedTx,
		bindType: dialect.bindType(driverName),
		dialect:  dialect,
	}
}

// First loads one record into destination, which must be a pointer to a struct.
// It reads the record identified by the primary key values set on destination. With Where it reads
// the first record matching the conditions instead, and the primary key must be left zero; OrderBy
// then decides which record comes first, and Offset skips records. ForUpdate locks the record.
// First returns sql.ErrNoRows when no record matches.
func (client *Client) First(ctx context.Context, destination any, options ...QueryOption) error {
	info, value, err := modelInfoForStructDestinationValue(destination)
	if err != nil {
		return err
	}

	queryOptions, err := collectOptions(options)
	if err != nil {
		return err
	}
	if err := queryOptions.validateFirst(); err != nil {
		return err
	}
	if err := client.validateLock(queryOptions); err != nil {
		return err
	}

	if len(queryOptions.filters) > 0 {
		// A key set on destination could be meant as one more condition, or be left over from an
		// earlier read into the same struct. Guessing either way could load the wrong record.
		if hasPrimaryValue(info, value) {
			return ErrPrimaryKeyWithWhere
		}
	} else {
		filters, ok, err := primaryKeyFilters(info, value)
		if err != nil {
			return err
		}
		if !ok {
			return ErrMissingPrimaryValue
		}
		queryOptions.filters = filters
	}

	one := 1
	queryOptions.limit = &one
	query, args, err := buildSelect(info, queryOptions, client.dialect)
	if err != nil {
		return err
	}

	return sqlx.GetContext(ctx, client.ext, destination, client.rebind(query), args...)
}

// Find loads all matching records into destination. ForUpdate locks them.
func (client *Client) Find(ctx context.Context, destination any, options ...QueryOption) error {
	info, err := modelInfoForSliceDestination(destination)
	if err != nil {
		return err
	}

	queryOptions, err := collectOptions(options)
	if err != nil {
		return err
	}
	if err := queryOptions.validateFind(); err != nil {
		return err
	}
	if err := client.validateLock(queryOptions); err != nil {
		return err
	}

	query, args, err := buildSelect(info, queryOptions, client.dialect)
	if err != nil {
		return err
	}

	return sqlx.SelectContext(ctx, client.ext, destination, client.rebind(query), args...)
}

// Count returns the number of records in the table of model that match Where, or of every record
// in it without Where. Only the type of model is used, so pass a zero value such as &User{}.
func (client *Client) Count(ctx context.Context, model any, options ...QueryOption) (int64, error) {
	info, _, err := modelInfoForValue(model)
	if err != nil {
		return 0, err
	}

	queryOptions, err := collectOptions(options)
	if err != nil {
		return 0, err
	}
	if err := queryOptions.validateCount(); err != nil {
		return 0, err
	}

	where, args, err := buildWhere(info, queryOptions.filters, client.dialect)
	if err != nil {
		return 0, err
	}
	query := "SELECT COUNT(*) FROM " + client.table(info)
	if where != "" {
		query += " WHERE " + where
	}

	var count int64
	if err := sqlx.GetContext(ctx, client.ext, &count, client.rebind(query), args...); err != nil {
		return 0, err
	}
	return count, nil
}

// Query executes query exactly as provided and returns its rows.
// The caller must close the returned rows. Placeholders must use the database's native syntax.
func (client *Client) Query(ctx context.Context, query string, args ...any) (*sqlx.Rows, error) {
	return client.ext.QueryxContext(ctx, query, args...)
}

// Exec executes query exactly as provided and returns its result.
// Use it for writes the model CRUD API does not cover. Placeholders must use the database's native syntax.
func (client *Client) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return client.ext.ExecContext(ctx, query, args...)
}

// Create inserts model.
// When model is a pointer and its auto-generated primary key is zero, Create writes the generated key back to model.
func (client *Client) Create(ctx context.Context, model any) error {
	info, value, err := modelInfoForValue(model)
	if err != nil {
		return err
	}

	columns, args := createColumns(info, value)
	if len(columns) == 0 {
		return ErrNoColumns
	}

	query := client.insertQuery(info, columns)
	generated := generatedKeyFields(info, value)
	if client.dialect == Postgres && len(generated) > 0 {
		return client.createReturning(ctx, query, args, value, generated)
	}

	result, err := client.ext.ExecContext(ctx, client.rebind(query), args...)
	if err != nil {
		return err
	}
	// LastInsertId reports a single generated key, so it cannot fill a composite one.
	if len(generated) == 1 {
		setLastInsertID(value, generated[0], result)
	}
	return nil
}

// Update updates model by its primary key and returns the number of rows affected.
// With Columns it writes only the named fields. With Where it updates every matching row instead of
// the row identified by the primary key, and Columns is required.
// If the driver cannot report affected rows, its error is returned even though the statement ran.
func (client *Client) Update(ctx context.Context, model any, options ...QueryOption) (int64, error) {
	info, value, err := modelInfoForValue(model)
	if err != nil {
		return 0, err
	}

	queryOptions, err := collectOptions(options)
	if err != nil {
		return 0, err
	}
	if err := queryOptions.validateMutation(); err != nil {
		return 0, err
	}

	where, whereArgs, err := client.mutationWhere(info, value, queryOptions)
	if err != nil {
		return 0, err
	}
	// Without Columns the model's zero values would overwrite every column of every matching row.
	if len(queryOptions.filters) > 0 && len(queryOptions.columns) == 0 {
		return 0, ErrMissingColumns
	}

	columns, args, err := updateColumns(info, value, queryOptions.columns)
	if err != nil {
		return 0, err
	}
	if len(columns) == 0 {
		return 0, ErrNoColumns
	}

	query := fmt.Sprintf("UPDATE %s SET %s WHERE %s", client.table(info), client.assignments(columns), where)
	args = append(args, whereArgs...)
	return client.execRowsAffected(ctx, query, args)
}

// CreateOrUpdate inserts model or atomically updates it on primary key conflict.
func (client *Client) CreateOrUpdate(ctx context.Context, model any) error {
	info, value, err := modelInfoForValue(model)
	if err != nil {
		return err
	}

	_, ok, err := primaryKeyFilters(info, value)
	if err != nil {
		return err
	}
	if !ok {
		return client.Create(ctx, model)
	}

	insertColumns, insertArgs := createColumns(info, value)
	if len(insertColumns) == 0 {
		return ErrNoColumns
	}

	setColumns, updateArgs, err := updateColumns(info, value, nil)
	if err != nil {
		return err
	}
	query, args, err := client.buildUpsert(info, insertColumns, insertArgs, setColumns, updateArgs)
	if err != nil {
		return err
	}

	_, err = client.ext.ExecContext(ctx, client.rebind(query), args...)
	return err
}

// Delete deletes model by its primary key, or every row matching Where, and returns the number of rows affected.
// If the driver cannot report affected rows, its error is returned even though the statement ran.
func (client *Client) Delete(ctx context.Context, model any, options ...QueryOption) (int64, error) {
	info, value, err := modelInfoForValue(model)
	if err != nil {
		return 0, err
	}

	queryOptions, err := collectOptions(options)
	if err != nil {
		return 0, err
	}
	if err := queryOptions.validateDelete(); err != nil {
		return 0, err
	}

	where, args, err := client.mutationWhere(info, value, queryOptions)
	if err != nil {
		return 0, err
	}

	query := fmt.Sprintf("DELETE FROM %s WHERE %s", client.table(info), where)
	return client.execRowsAffected(ctx, query, args)
}

// Transaction runs fn in a transaction. Returning an error from fn rolls back the transaction.
func (client *Client) Transaction(ctx context.Context, fn func(*Client) error) error {
	return client.TransactionOptions(ctx, nil, fn)
}

// TransactionOptions runs fn in a transaction using options.
// When called on a client that is already in a transaction, fn joins that transaction and options are ignored.
func (client *Client) TransactionOptions(ctx context.Context, options *sql.TxOptions, fn func(*Client) error) (err error) {
	if fn == nil {
		return fmt.Errorf("sqlrud: transaction function is nil")
	}
	if client.inTransaction() {
		return fn(client)
	}

	tx, err := client.db.BeginTxx(ctx, options)
	if err != nil {
		return err
	}

	txClient := &Client{
		db:       client.db,
		ext:      tx,
		bindType: client.bindType,
		dialect:  client.dialect,
	}

	// returned stays false when fn panics or calls runtime.Goexit, so every exit path
	// other than a successful commit rolls the transaction back.
	returned := false
	defer func() {
		if returned && err == nil {
			return
		}
		rollbackErr := tx.Rollback()
		if returned && rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, rollbackErr)
		}
	}()

	err = fn(txClient)
	returned = true
	if err != nil {
		return err
	}
	return tx.Commit()
}

// inTransaction reports whether client runs its queries in a transaction, its own or the caller's.
func (client *Client) inTransaction() bool {
	_, ok := client.ext.(*sqlx.Tx)
	return ok
}

// validateLock rejects ForUpdate where it would lock nothing: outside a transaction, where the
// lock would end with the statement, and in an unknown dialect, since some databases, such as
// SQLite, have no FOR UPDATE.
func (client *Client) validateLock(options queryOptions) error {
	if !options.forUpdate {
		return nil
	}
	if client.dialect != Postgres && client.dialect != MySQL {
		return fmt.Errorf("%w: ForUpdate is supported on PostgreSQL and MySQL", ErrUnsupportedDialect)
	}
	if !client.inTransaction() {
		return fmt.Errorf("%w: ForUpdate requires a transaction", ErrUnsupportedOption)
	}
	return nil
}

func (client *Client) rebind(query string) string {
	if client.bindType == sqlx.UNKNOWN {
		return query
	}
	return sqlx.Rebind(client.bindType, query)
}

func (client *Client) table(info *modelInfo) string {
	return client.dialect.quotePath(info.table)
}

func (client *Client) columnList(columns []string) string {
	return strings.Join(client.dialect.quoteAll(columns), ", ")
}

func (client *Client) insertQuery(info *modelInfo, columns []string) string {
	placeholders := make([]string, len(columns))
	for index := range placeholders {
		placeholders[index] = "?"
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", client.table(info), client.columnList(columns), strings.Join(placeholders, ", "))
}

func (client *Client) assignments(columns []string) string {
	sets := make([]string, 0, len(columns))
	for _, column := range columns {
		sets = append(sets, client.dialect.quote(column)+" = ?")
	}
	return strings.Join(sets, ", ")
}

func (client *Client) execRowsAffected(ctx context.Context, query string, args []any) (int64, error) {
	result, err := client.ext.ExecContext(ctx, client.rebind(query), args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// createReturning runs an INSERT with RETURNING and writes the generated keys back to the model.
func (client *Client) createReturning(ctx context.Context, query string, args []any, value reflect.Value, generated []fieldInfo) error {
	columns := make([]string, len(generated))
	scanned := make([]reflect.Value, len(generated))
	destinations := make([]any, len(generated))
	for index, field := range generated {
		columns[index] = field.column
		// Scan into temporaries so a failed insert leaves the model untouched.
		scanned[index] = reflect.New(field.typ)
		destinations[index] = scanned[index].Interface()
	}

	query += " RETURNING " + client.columnList(columns)
	err := client.ext.QueryRowxContext(ctx, client.rebind(query), args...).Scan(destinations...)
	if errors.Is(err, sql.ErrNoRows) {
		// The statement ran but returned no row, for example when a trigger skipped the insert.
		return nil
	}
	if err != nil {
		return err
	}

	for index, field := range generated {
		settableFieldForModel(value, field).Set(scanned[index].Elem())
	}
	return nil
}

func (client *Client) buildUpsert(info *modelInfo, insertColumns []string, insertArgs []any, setColumns []string, updateArgs []any) (string, []any, error) {
	query := client.insertQuery(info, insertColumns)

	switch client.dialect {
	case Postgres:
		query += fmt.Sprintf(" ON CONFLICT (%s)", client.columnList(primaryColumns(info)))
		if len(setColumns) == 0 {
			return query + " DO NOTHING", insertArgs, nil
		}
		return query + " DO UPDATE SET " + client.assignments(setColumns), appendArgs(insertArgs, updateArgs), nil
	case MySQL:
		if len(setColumns) == 0 {
			column := client.dialect.quote(info.primary[0].column)
			return query + fmt.Sprintf(" ON DUPLICATE KEY UPDATE %s = %s", column, column), insertArgs, nil
		}
		return query + " ON DUPLICATE KEY UPDATE " + client.assignments(setColumns), appendArgs(insertArgs, updateArgs), nil
	default:
		return "", nil, ErrUnsupportedDialect
	}
}

func (client *Client) mutationWhere(info *modelInfo, value reflect.Value, options queryOptions) (string, []any, error) {
	filters := options.filters
	if len(filters) > 0 {
		// Reject a set primary key so Where never silently widens a mutation meant for one row.
		if hasPrimaryValue(info, value) {
			return "", nil, ErrPrimaryKeyWithWhere
		}
	} else {
		primary, ok, err := primaryKeyFilters(info, value)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, ErrMissingWhere
		}
		filters = primary
	}
	return buildWhere(info, filters, client.dialect)
}

// primaryKeyFilters returns an equality condition for each primary key field of value. It reports
// false when any of them is zero, because a partial key could match more than one record.
func primaryKeyFilters(info *modelInfo, value reflect.Value) ([]filter, bool, error) {
	if len(info.primary) == 0 {
		return nil, false, ErrMissingPrimaryKey
	}

	filters := make([]filter, 0, len(info.primary))
	for _, field := range info.primary {
		fieldValue := fieldValueForModel(value, field)
		if isZero(fieldValue) {
			return nil, false, nil
		}
		filters = append(filters, filter{field: field.column, predicate: Eq(fieldValue.Interface())})
	}

	return filters, true, nil
}

func appendArgs(first []any, second []any) []any {
	args := make([]any, 0, len(first)+len(second))
	args = append(args, first...)
	args = append(args, second...)
	return args
}

func primaryColumns(info *modelInfo) []string {
	columns := make([]string, 0, len(info.primary))
	for _, field := range info.primary {
		columns = append(columns, field.column)
	}
	return columns
}

func createColumns(info *modelInfo, value reflect.Value) ([]string, []any) {
	columns := make([]string, 0, len(info.fields))
	args := make([]any, 0, len(info.fields))
	for _, field := range info.fields {
		if field.readOnly || field.updateOnly {
			continue
		}

		fieldValue := fieldValueForModel(value, field)
		if field.auto && isZero(fieldValue) {
			continue
		}
		if field.omitEmpty && isZero(fieldValue) {
			continue
		}

		columns = append(columns, field.column)
		args = append(args, fieldValue.Interface())
	}
	return columns, args
}

// updateColumns returns the columns and values Update writes.
// With no selection it writes every updatable field, skipping omitempty fields that are zero.
// With a selection it writes exactly the named fields, zero values included.
func updateColumns(info *modelInfo, value reflect.Value, selected []string) ([]string, []any, error) {
	if len(selected) == 0 {
		columns := make([]string, 0, len(info.fields))
		args := make([]any, 0, len(info.fields))
		for _, field := range info.fields {
			if !field.updatable() {
				continue
			}

			fieldValue := fieldValueForModel(value, field)
			if field.omitEmpty && isZero(fieldValue) {
				continue
			}

			columns = append(columns, field.column)
			args = append(args, fieldValue.Interface())
		}
		return columns, args, nil
	}

	columns := make([]string, 0, len(selected))
	args := make([]any, 0, len(selected))
	seen := make(map[string]bool, len(selected))
	for _, name := range selected {
		field, err := info.resolveField(name)
		if err != nil {
			return nil, nil, err
		}
		if !field.updatable() {
			return nil, nil, fmt.Errorf("%w: %s", ErrColumnNotUpdatable, name)
		}
		if seen[field.column] {
			continue
		}
		seen[field.column] = true

		columns = append(columns, field.column)
		args = append(args, fieldValueForModel(value, field).Interface())
	}
	return columns, args, nil
}

// generatedKeyFields returns the auto-generated primary key fields Create leaves to the database
// and can write back. Writing back requires model to be passed as a pointer.
func generatedKeyFields(info *modelInfo, value reflect.Value) []fieldInfo {
	if !value.CanAddr() {
		return nil
	}

	var fields []fieldInfo
	for _, field := range info.primary {
		if field.auto && isZero(fieldValueForModel(value, field)) {
			fields = append(fields, field)
		}
	}
	return fields
}

// setLastInsertID writes result's last insert ID to field.
// It does nothing when the driver reports no ID or the field cannot hold it.
func setLastInsertID(value reflect.Value, field fieldInfo, result sql.Result) {
	id, err := result.LastInsertId()
	if err != nil || id <= 0 {
		return
	}

	key := reflect.New(field.typ).Elem()
	switch key.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if key.OverflowInt(id) {
			return
		}
		key.SetInt(id)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if key.OverflowUint(uint64(id)) {
			return
		}
		key.SetUint(uint64(id))
	default:
		return
	}
	settableFieldForModel(value, field).Set(key)
}

func hasPrimaryValue(info *modelInfo, value reflect.Value) bool {
	for _, field := range info.primary {
		if !isZero(fieldValueForModel(value, field)) {
			return true
		}
	}
	return false
}
