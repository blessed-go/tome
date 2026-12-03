package tome

import (
	"fmt"
	"reflect"
)

// Defaulter enables a configuration struct to set dynamic defaults or normalize values.
type Defaulter interface {
	SetDefaults()
}

// Validator enables a configuration struct to validate invariants post-loading.
type Validator interface {
	Validate() error
}

// SetDefaultsRecursive traverses the configuration tree and invokes SetDefaults once per node.
func SetDefaultsRecursive(cfg any) error {
	v := reflect.ValueOf(cfg)
	if !v.IsValid() || v.Kind() != reflect.Ptr || v.IsNil() {
		return fmt.Errorf("config: SetDefaultsRecursive requires a non-nil pointer")
	}
	applyDefaultsNode(v)
	return nil
}

func applyDefaultsNode(v reflect.Value) {
	if !v.IsValid() {
		return
	}

	// Unwrap all pointer indirections before invoking Defaulter once.
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}

	if v.CanAddr() && v.Addr().CanInterface() {
		if defaulter, ok := v.Addr().Interface().(Defaulter); ok {
			defaulter.SetDefaults()
		}
	} else if v.CanInterface() {
		if defaulter, ok := v.Interface().(Defaulter); ok {
			defaulter.SetDefaults()
		}
	}

	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if shouldSkipStructField(field) || field.Tag.Get("toml") == "-" {
				continue
			}

			applyDefaultsNode(v.Field(i))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			applyDefaultsNode(v.Index(i))
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elem := v.MapIndex(key)
			switch elem.Kind() {
			case reflect.Ptr, reflect.Slice, reflect.Map:
				applyDefaultsNode(elem)
			case reflect.Struct:
				copyVal := reflect.New(elem.Type()).Elem()
				copyVal.Set(elem)
				applyDefaultsNode(copyVal)
				v.SetMapIndex(key, copyVal)
			}
		}
	}
}

// ValidateRecursive traverses the configuration tree and invokes Validate once per node.
func ValidateRecursive(cfg any) error {
	val := reflect.ValueOf(cfg)
	return validateNode(val, "")
}

func validateNode(v reflect.Value, path string) error {
	if !v.IsValid() {
		return nil
	}

	// Unwrap all pointer indirections before invoking Validator once.
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}

	var validator Validator
	var ok bool
	if v.CanAddr() && v.Addr().CanInterface() {
		validator, ok = v.Addr().Interface().(Validator)
	}
	if !ok && v.CanInterface() {
		validator, ok = v.Interface().(Validator)
	}
	if ok {
		if err := validator.Validate(); err != nil {
			return formatValidationError(path, err)
		}
	}

	switch v.Kind() {
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if shouldSkipStructField(field) || field.Tag.Get("toml") == "-" {
				continue
			}
			fieldPath := joinFieldPath(path, field)
			if err := validateNode(v.Field(i), fieldPath); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			if err := validateNode(v.Index(i), elemPath); err != nil {
				return err
			}
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elemPath := fmt.Sprintf("%s[%v]", path, key.Interface())
			if err := validateNode(v.MapIndex(key), elemPath); err != nil {
				return err
			}
		}
	}

	return nil
}

func formatValidationError(path string, err error) error {
	if path == "" {
		return fmt.Errorf("config validation failed: %w", err)
	}
	return fmt.Errorf("config validation failed at %q: %w", path, err)
}
