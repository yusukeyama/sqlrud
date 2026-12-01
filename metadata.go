package sqlrud

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"unicode"
)

// TableNamer overrides the table name for a model.
type TableNamer interface {
	TableName() string
}

type fieldInfo struct {
	name       string
	column     string
	index      []int
	typ        reflect.Type
	primary    bool
	auto       bool
	readOnly   bool
	createOnly bool
	updateOnly bool
	omitEmpty  bool
}

// updatable reports whether Update may write the field.
func (field fieldInfo) updatable() bool {
	return !field.primary && !field.readOnly && !field.createOnly
}

type modelInfo struct {
	typ     reflect.Type
	table   string
	fields  []fieldInfo
	primary []fieldInfo
	byName  map[string]fieldInfo
}

var modelCache sync.Map

func modelInfoForValue(model any) (*modelInfo, reflect.Value, error) {
	value := reflect.ValueOf(model)
	if !value.IsValid() {
		return nil, reflect.Value{}, ErrInvalidModel
	}

	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, reflect.Value{}, ErrInvalidModel
		}
		value = value.Elem()
	}

	if value.Kind() != reflect.Struct {
		return nil, reflect.Value{}, ErrInvalidModel
	}

	info, err := modelInfoForType(value.Type())
	if err != nil {
		return nil, reflect.Value{}, err
	}
	return info, value, nil
}

func modelInfoForStructDestination(destination any) (*modelInfo, error) {
	typ, err := destinationStructType(destination)
	if err != nil {
		return nil, err
	}
	return modelInfoForType(typ)
}

func modelInfoForStructDestinationValue(destination any) (*modelInfo, reflect.Value, error) {
	value := reflect.ValueOf(destination)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return nil, reflect.Value{}, ErrInvalidDestination
	}

	value = value.Elem()
	if value.Kind() != reflect.Struct {
		return nil, reflect.Value{}, ErrInvalidDestination
	}

	info, err := modelInfoForType(value.Type())
	if err != nil {
		return nil, reflect.Value{}, err
	}
	return info, value, nil
}

func modelInfoForSliceDestination(destination any) (*modelInfo, error) {
	value := reflect.ValueOf(destination)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return nil, ErrInvalidDestination
	}

	value = value.Elem()
	if value.Kind() != reflect.Slice {
		return nil, ErrInvalidDestination
	}

	typ := value.Type().Elem()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil, ErrInvalidDestination
	}

	return modelInfoForType(typ)
}

func destinationStructType(destination any) (reflect.Type, error) {
	value := reflect.ValueOf(destination)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return nil, ErrInvalidDestination
	}

	value = value.Elem()
	if value.Kind() != reflect.Struct {
		return nil, ErrInvalidDestination
	}
	return value.Type(), nil
}

func modelInfoForType(typ reflect.Type) (*modelInfo, error) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil, ErrInvalidModel
	}

	if cached, ok := modelCache.Load(typ); ok {
		return cached.(*modelInfo), nil
	}

	info, err := buildModelInfo(typ)
	if err != nil {
		return nil, err
	}
	modelCache.Store(typ, info)
	return info, nil
}

func buildModelInfo(typ reflect.Type) (*modelInfo, error) {
	table := tableNameForType(typ)
	if !validIdentifierPath(table) {
		return nil, fmt.Errorf("%w: table %q", ErrInvalidIdentifier, table)
	}

	info := &modelInfo{
		typ:    typ,
		table:  table,
		byName: make(map[string]fieldInfo),
	}
	columns := make(map[string]fieldInfo)

	if err := appendModelFields(info, typ, nil, columns, make(map[reflect.Type]bool)); err != nil {
		return nil, err
	}

	if len(info.primary) == 0 {
		for index := range info.fields {
			if isDefaultPrimary(info.fields[index]) {
				info.fields[index].primary = true
				info.fields[index].auto = true
				info.primary = append(info.primary, info.fields[index])
				break
			}
		}
	}

	for _, field := range info.fields {
		for _, name := range []string{field.name, strings.ToLower(field.name), field.column, strings.ToLower(field.column)} {
			if err := info.addFieldName(name, field); err != nil {
				return nil, err
			}
		}
	}

	return info, nil
}

func appendModelFields(info *modelInfo, typ reflect.Type, prefix []int, columns map[string]fieldInfo, ancestors map[reflect.Type]bool) error {
	if ancestors[typ] {
		return nil
	}
	ancestors[typ] = true
	defer delete(ancestors, typ)

	for index := 0; index < typ.NumField(); index++ {
		field := typ.Field(index)
		if field.Anonymous && !field.IsExported() && field.Tag.Get("db") == "" && field.Tag.Get("sqlrud") == "" {
			embeddedType := field.Type
			for embeddedType.Kind() == reflect.Pointer {
				embeddedType = embeddedType.Elem()
			}
			if embeddedType.Kind() == reflect.Struct {
				return fmt.Errorf("%w: embedded field %s must be exported", ErrInvalidModel, field.Name)
			}
		}
		if !field.IsExported() {
			continue
		}

		if field.Anonymous && field.Tag.Get("db") == "" && field.Tag.Get("sqlrud") == "" {
			embeddedType := field.Type
			for embeddedType.Kind() == reflect.Pointer {
				embeddedType = embeddedType.Elem()
			}
			if embeddedType.Kind() == reflect.Struct {
				if err := appendModelFields(info, embeddedType, appendFieldIndex(prefix, field.Index), columns, ancestors); err != nil {
					return err
				}
			}
			continue
		}

		rawDBTag, hasDBTag := field.Tag.Lookup("db")
		dbTag := parseDBTag(rawDBTag)
		compatOptions := parseTagOptions(field.Tag.Get("sqlrud"))
		if dbTag.ignored || compatOptions.has("-") {
			continue
		}
		// sqlx takes the column name from the db tag as written. Falling back to the field name here
		// would make sqlrud write a column that sqlx cannot scan back.
		if hasDBTag && dbTag.name == "" {
			return fmt.Errorf("%w: field %s has a db tag without a column name; name it explicitly, such as db:%q", ErrInvalidIdentifier, field.Name, toSnakeCase(field.Name))
		}

		column := columnNameForField(field, dbTag)
		if !validIdentifier(column) {
			return fmt.Errorf("%w: column %q", ErrInvalidIdentifier, column)
		}
		columnKey := strings.ToLower(column)
		if existing, ok := columns[columnKey]; ok {
			return fmt.Errorf("%w: %s used by %s and %s", ErrDuplicateColumn, column, existing.name, field.Name)
		}

		options := dbTag.options.merge(compatOptions)
		fieldInfo := fieldInfo{
			name:       field.Name,
			column:     column,
			index:      appendFieldIndex(prefix, field.Index),
			typ:        field.Type,
			primary:    options.has("pk", "primary", "primary_key"),
			auto:       options.has("auto", "auto_increment"),
			readOnly:   options.has("readonly", "read_only"),
			createOnly: options.has("createonly", "create_only"),
			updateOnly: options.has("updateonly", "update_only"),
			omitEmpty:  options.has("omitempty", "omit_empty"),
		}

		columns[columnKey] = fieldInfo
		info.fields = append(info.fields, fieldInfo)
		if fieldInfo.primary {
			info.primary = append(info.primary, fieldInfo)
		}
	}

	return nil
}

func appendFieldIndex(prefix []int, index []int) []int {
	fieldIndex := make([]int, 0, len(prefix)+len(index))
	fieldIndex = append(fieldIndex, prefix...)
	fieldIndex = append(fieldIndex, index...)
	return fieldIndex
}

func tableNameForType(typ reflect.Type) string {
	value := reflect.New(typ).Interface()
	if namer, ok := value.(TableNamer); ok {
		return namer.TableName()
	}
	return toSnakeCase(typ.Name()) + "s"
}

func columnNameForField(field reflect.StructField, tag dbTag) string {
	if tag.name != "" {
		return tag.name
	}
	return toSnakeCase(field.Name)
}

func isDefaultPrimary(field fieldInfo) bool {
	return strings.EqualFold(field.name, "id") || field.column == "id"
}

func (info *modelInfo) selectColumns() []string {
	columns := make([]string, 0, len(info.fields))
	for _, field := range info.fields {
		columns = append(columns, field.column)
	}
	return columns
}

func (info *modelInfo) resolveField(name string) (fieldInfo, error) {
	field, ok := info.byName[name]
	if !ok {
		field, ok = info.byName[strings.ToLower(name)]
	}
	if !ok {
		return fieldInfo{}, fmt.Errorf("%w: %s", ErrUnknownField, name)
	}
	return field, nil
}

func (info *modelInfo) resolveColumn(name string) (string, error) {
	field, err := info.resolveField(name)
	if err != nil {
		return "", err
	}
	return field.column, nil
}

func (info *modelInfo) addFieldName(name string, field fieldInfo) error {
	existing, ok := info.byName[name]
	if ok {
		if reflect.DeepEqual(existing.index, field.index) {
			return nil
		}
		return fmt.Errorf("%w: %s resolves to both %s and %s", ErrAmbiguousField, name, existing.name, field.name)
	}
	info.byName[name] = field
	return nil
}

type dbTag struct {
	name    string
	options tagOptions
	ignored bool
}

type tagOptions []string

func parseDBTag(tag string) dbTag {
	if tag == "" {
		return dbTag{}
	}

	parts := strings.Split(tag, ",")
	// The name is used as written, without trimming, because sqlx scans rows by the same string.
	name := parts[0]
	if name == "-" {
		return dbTag{ignored: true}
	}

	return dbTag{
		name:    name,
		options: parseTagOptions(strings.Join(parts[1:], ",")),
	}
}

func parseTagOptions(tag string) tagOptions {
	if tag == "" {
		return nil
	}

	options := make(tagOptions, 0)
	for _, option := range strings.Split(tag, ",") {
		option = strings.ToLower(strings.TrimSpace(option))
		if option != "" {
			options = append(options, option)
		}
	}
	return options
}

func (options tagOptions) merge(other tagOptions) tagOptions {
	if len(options) == 0 {
		return other
	}
	if len(other) == 0 {
		return options
	}

	merged := make(tagOptions, 0, len(options)+len(other))
	merged = append(merged, options...)
	merged = append(merged, other...)
	return merged
}

func (options tagOptions) has(names ...string) bool {
	for _, option := range options {
		for _, name := range names {
			if option == name {
				return true
			}
		}
	}
	return false
}

func validIdentifier(identifier string) bool {
	if identifier == "" {
		return false
	}
	for index, char := range identifier {
		if index == 0 {
			if char != '_' && !unicode.IsLetter(char) {
				return false
			}
			continue
		}
		if char != '_' && !unicode.IsLetter(char) && !unicode.IsDigit(char) {
			return false
		}
	}
	return true
}

func validIdentifierPath(identifier string) bool {
	parts := strings.Split(identifier, ".")
	for _, part := range parts {
		if !validIdentifier(part) {
			return false
		}
	}
	return true
}

func toSnakeCase(value string) string {
	if value == "" {
		return ""
	}

	runes := []rune(value)
	var builder strings.Builder
	for index, char := range runes {
		if unicode.IsUpper(char) {
			if index > 0 {
				previous := runes[index-1]
				nextIsLower := index+1 < len(runes) && unicode.IsLower(runes[index+1])
				if unicode.IsLower(previous) || unicode.IsDigit(previous) || nextIsLower {
					builder.WriteByte('_')
				}
			}
			builder.WriteRune(unicode.ToLower(char))
			continue
		}
		builder.WriteRune(char)
	}
	return builder.String()
}

func isZero(value reflect.Value) bool {
	return value.IsZero()
}

func fieldValueForModel(value reflect.Value, field fieldInfo) reflect.Value {
	for _, index := range field.index {
		for value.Kind() == reflect.Pointer {
			if value.IsNil() {
				return reflect.Zero(field.typ)
			}
			value = value.Elem()
		}
		value = value.Field(index)
	}
	return value
}

// settableFieldForModel returns field of an addressable model value so it can be assigned,
// allocating nil embedded struct pointers on the way.
func settableFieldForModel(value reflect.Value, field fieldInfo) reflect.Value {
	for _, index := range field.index {
		for value.Kind() == reflect.Pointer {
			if value.IsNil() {
				value.Set(reflect.New(value.Type().Elem()))
			}
			value = value.Elem()
		}
		value = value.Field(index)
	}
	return value
}
