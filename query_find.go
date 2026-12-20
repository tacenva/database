package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

var (
	ErrRecordNotFound = errors.New("Record Not Found")
	ErrNullID         = errors.New("id cannot be empty")
)

type Query struct {
	db     *DatabaseFile
	dest   any
	orders []OrderClause
	Error  error
}

type OrderClause struct {
	Field string
	Desc  bool
}

// Find finds a single record by its ID and decodes it into dest.
//
// dest must be a pointer to a struct.
//
// Example:
//
//	var environment entity.Environment
//	err := file.Find("01JABC123", &environment)
//	if err != nil {
//	    return err
//	}
//
//	fmt.Println(environment.Name)
func (f *DatabaseFile) Find(
	id string,
	dest any,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if id == "" {
		return ErrNullID
	}

	raw, exists := f.data[id]
	if !exists {
		return ErrRecordNotFound
	}

	if err := validateDestination(dest); err != nil {
		return err
	}

	if err := json.Unmarshal(raw, dest); err != nil {
		return err
	}

	return setDestinationID(dest, id)
}

// FindAll finds all records and decodes them into dest.
//
// dest must be a pointer to a slice of structs or pointers to structs.
//
// The returned Query can be chained with Order().
// Check Query.Error after executing the query.
//
// Example:
//
//	var environments []entity.Environment
//	err := file.FindAll(&environments).
//	    Order("Name ASC").
//	    Error
//	if err != nil {
//	    return err
//	}
//
//	for _, environment := range environments {
//	    fmt.Println(environment.Name)
//	}
//
// FindAll also supports pointer slices:
//
//	var environments []*entity.Environment
//	err := file.FindAll(&environments).Error
//	if err != nil {
//	    return err
//	}
func (f *DatabaseFile) FindAll(dest any) *Query {
	q := &Query{
		db:   f,
		dest: dest,
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	v, err := validateSliceDestination(dest)
	if err != nil {
		q.Error = err
		return q
	}

	slice := v.Elem()
	slice.Set(reflect.MakeSlice(slice.Type(), 0, len(f.data)))

	for id, raw := range f.data {
		item := newSliceItem(slice.Type().Elem())

		if err := json.Unmarshal(raw, item.Interface()); err != nil {
			q.Error = err
			return q
		}

		if err := setDestinationID(item.Interface(), id); err != nil {
			q.Error = err
			return q
		}

		slice.Set(appendSliceItem(slice, item))
	}

	return q
}

// Order sorts query results using one or more fields.
//
// Supported directions are ASC and DESC.
// Multiple fields can be separated by commas.
// If no direction is specified, ASC is used.
//
// Order must be called after FindAll() or FindWhere().
//
// Supported field types are:
//   - string
//   - signed integers
//   - unsigned integers
//   - floating-point numbers
//   - time.Time
//
// Example:
//
//	var environments []entity.Environment
//	err := file.FindAll(&environments).
//	    Order("Name ASC, CreatedAt DESC").
//	    Error
//	if err != nil {
//	    return err
//	}
//
// Descending order:
//
//	err := file.FindAll(&environments).
//	    Order("CreatedAt DESC").
//	    Error
func (q *Query) Order(clause string) *Query {
	if q.Error != nil {
		return q
	}

	for _, part := range strings.Split(clause, ",") {
		fields := strings.Fields(strings.TrimSpace(part))

		if len(fields) < 1 || len(fields) > 2 {
			q.Error = fmt.Errorf("invalid order clause: %q", part)
			return q
		}

		order := OrderClause{
			Field: fields[0],
		}

		if len(fields) == 2 {
			switch strings.ToUpper(fields[1]) {
			case "ASC":
			case "DESC":
				order.Desc = true
			default:
				q.Error = fmt.Errorf(
					"invalid order direction: %q",
					fields[1],
				)
				return q
			}
		}

		q.orders = append(q.orders, order)
	}

	if err := q.applyOrders(); err != nil {
		q.Error = err
	}

	return q
}

func (q *Query) applyOrders() error {
	v := reflect.ValueOf(q.dest)

	if v.Kind() != reflect.Pointer ||
		v.IsNil() ||
		v.Elem().Kind() != reflect.Slice {
		return errors.New("destination must be a pointer to a slice")
	}

	slice := v.Elem()
	elemType := slice.Type().Elem()

	if elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}

	timeType := reflect.TypeOf(time.Time{})

	for _, order := range q.orders {
		if order.Field == "id" || order.Field == "ID" {
			field, exists := elemType.FieldByName("ID")
			if !exists || field.Type.Kind() != reflect.String {
				return errors.New(
					"destination struct must contain a string ID field",
				)
			}

			continue
		}

		if _, exists := elemType.FieldByName(order.Field); !exists {
			return fmt.Errorf("field %q not found", order.Field)
		}
	}

	sort.SliceStable(slice.Interface(), func(i, j int) bool {
		a := structValue(slice.Index(i))
		b := structValue(slice.Index(j))

		if !a.IsValid() || !b.IsValid() {
			return a.IsValid()
		}

		for _, order := range q.orders {
			var cmp int

			if order.Field == "id" || order.Field == "ID" {
				cmp = strings.Compare(
					a.FieldByName("ID").String(),
					b.FieldByName("ID").String(),
				)
			} else {
				fa := a.FieldByName(order.Field)
				fb := b.FieldByName(order.Field)

				cmp = compareOrderValues(fa, fb, timeType)
			}

			if cmp == 0 {
				continue
			}

			if order.Desc {
				return cmp > 0
			}

			return cmp < 0
		}

		return false
	})

	return nil
}

func compareOrderValues(
	a, b reflect.Value,
	timeType reflect.Type,
) int {
	if !a.IsValid() || !b.IsValid() || a.Type() != b.Type() {
		return 0
	}

	switch a.Kind() {
	case reflect.String:
		return strings.Compare(a.String(), b.String())

	case reflect.Int, reflect.Int8, reflect.Int16,
		reflect.Int32, reflect.Int64:
		if a.Int() < b.Int() {
			return -1
		}
		if a.Int() > b.Int() {
			return 1
		}

	case reflect.Uint, reflect.Uint8, reflect.Uint16,
		reflect.Uint32, reflect.Uint64:
		if a.Uint() < b.Uint() {
			return -1
		}
		if a.Uint() > b.Uint() {
			return 1
		}

	case reflect.Float32, reflect.Float64:
		if a.Float() < b.Float() {
			return -1
		}
		if a.Float() > b.Float() {
			return 1
		}

	case reflect.Struct:
		if a.Type() == timeType {
			ta := a.Interface().(time.Time)
			tb := b.Interface().(time.Time)

			if ta.Before(tb) {
				return -1
			}
			if ta.After(tb) {
				return 1
			}
		}
	}

	return 0
}

// FindWhere finds all records that match the given predicate.
//
// The predicate receives each record as map[string]any.
// Only records for which the predicate returns true are included.
//
// dest must be a pointer to a slice of structs or pointers to structs.
//
// The returned Query can be chained with Order().
// Check Query.Error after executing the query.
//
// Example:
//
//	var environments []entity.Environment
//	err := file.FindWhere(
//	    &environments,
//	    func(record map[string]any) bool {
//	        return record["service_id"] == "service-123"
//	    },
//	).Order("Name ASC").Error
//	if err != nil {
//	    return err
//	}
//
// FindWhere also supports pointer slices:
//
//	var environments []*entity.Environment
//	err := file.FindWhere(
//	    &environments,
//	    func(record map[string]any) bool {
//	        return record["service_id"] == "service-123"
//	    },
//	).Error
func (f *DatabaseFile) FindWhere(
	dest any,
	predicate func(map[string]any) bool,
) *Query {
	q := &Query{
		db:   f,
		dest: dest,
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if predicate == nil {
		q.Error = errors.New("predicate cannot be nil")
		return q
	}

	v, err := validateSliceDestination(dest)
	if err != nil {
		q.Error = err
		return q
	}

	slice := v.Elem()
	slice.Set(reflect.MakeSlice(slice.Type(), 0, 0))

	for id, raw := range f.data {
		var data map[string]any

		if err := json.Unmarshal(raw, &data); err != nil {
			q.Error = err
			return q
		}

		if !predicate(data) {
			continue
		}

		item := newSliceItem(slice.Type().Elem())

		if err := json.Unmarshal(raw, item.Interface()); err != nil {
			q.Error = err
			return q
		}

		if err := setDestinationID(item.Interface(), id); err != nil {
			q.Error = err
			return q
		}

		slice.Set(appendSliceItem(slice, item))
	}

	return q
}

// FindFirstWhere finds the first record matching the predicate.
//
// The predicate receives each record as map[string]any.
// dest must be a pointer to a struct.
//
// Returns ErrRecordNotFound if no matching record exists.
//
// Example:
//
//	var environment entity.Environment
//	err := file.FindFirstWhere(
//	    &environment,
//	    func(record map[string]any) bool {
//	        return record["name"] == "Development"
//	    },
//	)
//	if err != nil {
//	    return err
//	}
//
//	fmt.Println(environment.ID, environment.Name)
func (f *DatabaseFile) FindFirstWhere(
	dest any,
	predicate func(map[string]any) bool,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if predicate == nil {
		return errors.New("predicate cannot be nil")
	}

	if err := validateDestination(dest); err != nil {
		return err
	}

	for id, raw := range f.data {
		var data map[string]any

		if err := json.Unmarshal(raw, &data); err != nil {
			return err
		}

		if !predicate(data) {
			continue
		}

		if err := json.Unmarshal(raw, dest); err != nil {
			return err
		}

		return setDestinationID(dest, id)
	}

	return ErrRecordNotFound
}

// validateDestination validates that dest is a non-nil pointer to a struct.
func validateDestination(dest any) error {
	if dest == nil {
		return errors.New("destination cannot be nil")
	}

	v := reflect.ValueOf(dest)

	if v.Kind() != reflect.Pointer || v.IsNil() {
		return errors.New(
			"destination must be a non-nil pointer",
		)
	}

	if v.Elem().Kind() != reflect.Struct {
		return errors.New(
			"destination must point to a struct",
		)
	}

	return nil
}

// validateSliceDestination validates a pointer to a slice containing
// structs or pointers to structs.
func validateSliceDestination(dest any) (reflect.Value, error) {
	if dest == nil {
		return reflect.Value{}, errors.New(
			"destination cannot be nil",
		)
	}

	v := reflect.ValueOf(dest)

	if v.Kind() != reflect.Pointer || v.IsNil() {
		return reflect.Value{}, errors.New(
			"destination must be a non-nil pointer",
		)
	}

	if v.Elem().Kind() != reflect.Slice {
		return reflect.Value{}, errors.New(
			"destination must point to a slice",
		)
	}

	elemType := v.Elem().Type().Elem()

	if elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}

	if elemType.Kind() != reflect.Struct {
		return reflect.Value{}, errors.New(
			"destination slice must contain structs or pointers to structs",
		)
	}

	return v, nil
}

// newSliceItem creates a pointer to the struct represented by elemType.
func newSliceItem(elemType reflect.Type) reflect.Value {
	if elemType.Kind() == reflect.Pointer {
		return reflect.New(elemType.Elem())
	}

	return reflect.New(elemType)
}

// appendSliceItem appends the decoded item using the destination slice type.
func appendSliceItem(
	slice reflect.Value,
	item reflect.Value,
) reflect.Value {
	if slice.Type().Elem().Kind() == reflect.Pointer {
		return reflect.Append(slice, item)
	}

	return reflect.Append(slice, item.Elem())
}

// structValue returns the underlying struct value.
// A nil pointer produces an invalid reflect.Value.
func structValue(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}
		}

		return v.Elem()
	}

	return v
}

// setDestinationID sets the record ID from the database map key.
//
// The destination must be a non-nil pointer to a struct containing
// a settable string field named ID.
func setDestinationID(
	dest any,
	id string,
) error {
	if id == "" {
		return ErrNullID
	}

	v := reflect.ValueOf(dest)

	if v.Kind() != reflect.Pointer || v.IsNil() {
		return errors.New(
			"destination must be a non-nil pointer",
		)
	}

	v = v.Elem()

	if v.Kind() != reflect.Struct {
		return errors.New(
			"destination must point to a struct",
		)
	}

	field := v.FieldByName("ID")

	if !field.IsValid() {
		return errors.New(
			"destination must contain an ID field",
		)
	}

	if !field.CanSet() {
		return errors.New(
			"ID field cannot be set",
		)
	}

	if field.Kind() != reflect.String {
		return errors.New(
			"ID field must be a string",
		)
	}

	field.SetString(id)

	return nil
}
