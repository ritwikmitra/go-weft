package config

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// validate checks required and enum fields, then calls Validate on every
// struct in root that implements Validator. All failures are joined into
// one WEFT1004 error.
func validate(root reflect.Value, fields []field) error {
	var errs []error
	for _, f := range fields {
		v := f.value(root)
		if f.Required && v.IsZero() {
			errs = append(errs, fmt.Errorf("%s is required", f.Key))
		}
		if len(f.Enum) > 0 && v.Kind() == reflect.String && v.String() != "" && !slices.Contains(f.Enum, v.String()) {
			errs = append(errs, fmt.Errorf("%s: %q is not one of %s", f.Key, v.String(), strings.Join(f.Enum, ", ")))
		}
	}
	errs = append(errs, runValidators(root)...)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("config: validation failed (WEFT1004):\n%w", err)
	}
	return nil
}

// runValidators calls Validate on v, if it implements Validator, and on
// every exported nested struct, parents first, returning each error.
func runValidators(v reflect.Value) []error {
	var errs []error
	if v.CanAddr() {
		if val, ok := v.Addr().Interface().(Validator); ok {
			if err := val.Validate(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if v.Kind() != reflect.Struct || isLeafType(v.Type()) {
		return errs
	}
	for i := range v.NumField() {
		if v.Type().Field(i).IsExported() {
			errs = append(errs, runValidators(v.Field(i))...)
		}
	}
	return errs
}
