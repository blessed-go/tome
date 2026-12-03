package tome

import (
	"encoding"
	"encoding/csv"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// ApplyEnv populates struct fields from explicitly set environment variables
// honoring `env`, `env-prefix`, and `env-separator` tags.
// Optional nil struct pointers are allocated lazily only if at least one child env var is set.
func ApplyEnv(cfg any) error {
	root, err := unwrapConfigStructPtr(cfg, "ApplyEnv")
	if err != nil {
		return err
	}
	_, err = applyEnvStruct(root, "")
	return err
}

func applyEnvStruct(v reflect.Value, envPrefix string) (bool, error) {
	if v.Kind() != reflect.Struct {
		return false, nil
	}

	t := v.Type()
	matchedAny := false

	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		if shouldSkipStructField(field) {
			continue
		}

		fieldVal := v.Field(i)
		childPrefix := envPrefix + field.Tag.Get("env-prefix")

		// Nested struct (named or anonymous, value or pointer), excluding scalar structs like time.Time.
		if !isScalarType(field.Type) {
			if fieldVal.Kind() == reflect.Ptr {
				if fieldVal.IsNil() {
					if !fieldVal.CanSet() {
						continue
					}
					tmp := reflect.New(fieldVal.Type().Elem())
					matched, err := applyEnvStruct(tmp.Elem(), childPrefix)
					if err != nil {
						return false, err
					}
					if matched && fieldVal.CanSet() {
						fieldVal.Set(tmp)
						matchedAny = true
					}
				} else {
					matched, err := applyEnvStruct(fieldVal.Elem(), childPrefix)
					if err != nil {
						return false, err
					}
					if matched {
						matchedAny = true
					}
				}
			} else {
				matched, err := applyEnvStruct(fieldVal, childPrefix)
				if err != nil {
					return false, err
				}
				if matched {
					matchedAny = true
				}
			}
			continue
		}

		envTag := field.Tag.Get("env")
		if envTag == "" {
			continue
		}

		envName, rawVal, ok := lookupEnvTag(envTag, envPrefix)
		if !ok {
			continue
		}

		sep := field.Tag.Get("env-separator")
		if err := parseStringIntoValue(rawVal, sep, fieldVal); err != nil {
			return false, fmt.Errorf("env %s: %w", envName, err)
		}
		matchedAny = true
	}

	return matchedAny, nil
}

// ApplyEnvDefaults applies `env-default` tags to fields that currently hold zero values.
// Nil struct pointers (optional disabled sections) are left nil.
func ApplyEnvDefaults(cfg any) error {
	root, err := unwrapConfigStructPtr(cfg, "ApplyEnvDefaults")
	if err != nil {
		return err
	}
	return applyEnvDefaultsValue(root, "")
}

func applyEnvDefaultsValue(v reflect.Value, path string) error {
	if !v.IsValid() {
		return nil
	}
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}

	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if err := applyEnvDefaultsValue(v.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		for _, key := range v.MapKeys() {
			elem := v.MapIndex(key)
			elemPath := fmt.Sprintf("%s[%v]", path, key.Interface())
			if elem.Kind() == reflect.Struct {
				copyVal := reflect.New(elem.Type()).Elem()
				copyVal.Set(elem)
				if err := applyEnvDefaultsValue(copyVal, elemPath); err != nil {
					return err
				}
				v.SetMapIndex(key, copyVal)
			} else if elem.Kind() == reflect.Ptr || elem.Kind() == reflect.Slice || elem.Kind() == reflect.Map {
				if err := applyEnvDefaultsValue(elem, elemPath); err != nil {
					return err
				}
			}
		}
		return nil
	case reflect.Struct:
		if isScalarType(v.Type()) {
			return nil
		}
	default:
		return nil
	}

	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		if shouldSkipStructField(field) {
			continue
		}

		fieldVal := v.Field(i)
		fieldPath := joinFieldPath(path, field)

		if !isScalarType(field.Type) {
			if err := applyEnvDefaultsValue(fieldVal, fieldPath); err != nil {
				return err
			}
			continue
		}

		// Recurse into slices/maps of structs (e.g. []ServerConfig) even without env-default.
		if fieldVal.Kind() == reflect.Slice || fieldVal.Kind() == reflect.Array || fieldVal.Kind() == reflect.Map {
			if err := applyEnvDefaultsValue(fieldVal, fieldPath); err != nil {
				return err
			}
		}

		defVal := field.Tag.Get("env-default")
		if defVal == "" || !isZeroValue(fieldVal) {
			continue
		}

		sep := field.Tag.Get("env-separator")
		if err := parseStringIntoValue(defVal, sep, fieldVal); err != nil {
			return fmt.Errorf("default for %q: %w", fieldPath, err)
		}
	}

	return nil
}

// CheckRequired verifies that all fields marked `env-required:"true"` are non-zero.
// Nil optional struct pointers are skipped unless the pointer field itself is marked required.
func CheckRequired(cfg any) error {
	root, err := unwrapConfigStructPtr(cfg, "CheckRequired")
	if err != nil {
		return err
	}
	return checkRequiredValue(root, "", "")
}

func checkRequiredValue(v reflect.Value, path, envPrefix string) error {
	if !v.IsValid() {
		return nil
	}
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}

	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if err := checkRequiredValue(v.Index(i), fmt.Sprintf("%s[%d]", path, i), envPrefix); err != nil {
				return err
			}
		}
		return nil
	case reflect.Map:
		for _, key := range v.MapKeys() {
			if err := checkRequiredValue(v.MapIndex(key), fmt.Sprintf("%s[%v]", path, key.Interface()), envPrefix); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		if isScalarType(v.Type()) {
			return nil
		}
	default:
		return nil
	}

	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		field := t.Field(i)
		if shouldSkipStructField(field) {
			continue
		}

		fieldVal := v.Field(i)
		fieldPath := joinFieldPath(path, field)
		childPrefix := envPrefix + field.Tag.Get("env-prefix")

		if field.Tag.Get("env-required") == "true" && isZeroValue(fieldVal) {
			if envName := firstCSVItem(field.Tag.Get("env")); envName != "" {
				return fmt.Errorf("missing required config field %q (env: %s)", fieldPath, envPrefix+envName)
			}
			return fmt.Errorf("missing required config field %q", fieldPath)
		}

		if !isScalarType(field.Type) || fieldVal.Kind() == reflect.Slice || fieldVal.Kind() == reflect.Array || fieldVal.Kind() == reflect.Map {
			if err := checkRequiredValue(fieldVal, fieldPath, childPrefix); err != nil {
				return err
			}
		}
	}

	return nil
}

func lookupEnvTag(envTag, prefix string) (string, string, bool) {
	for _, name := range strings.Split(envTag, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		fullName := prefix + name
		if val, ok := os.LookupEnv(fullName); ok {
			return fullName, val, true
		}
	}
	return "", "", false
}

func parseStringIntoValue(raw, sep string, dst reflect.Value) error {
	if !dst.CanSet() {
		return fmt.Errorf("cannot set field of type %s", dst.Type())
	}

	if dst.Kind() == reflect.Ptr {
		elem := reflect.New(dst.Type().Elem())
		if err := parseStringIntoValue(raw, sep, elem.Elem()); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	}

	if dst.Type() == durationType {
		d, err := time.ParseDuration(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", raw, err)
		}
		dst.SetInt(int64(d))
		return nil
	}

	if dst.CanAddr() {
		if u, ok := dst.Addr().Interface().(encoding.TextUnmarshaler); ok {
			if err := u.UnmarshalText([]byte(raw)); err != nil {
				return fmt.Errorf("cannot unmarshal %q into %s: %w", raw, dst.Type(), err)
			}
			return nil
		}
	}

	switch dst.Kind() {
	case reflect.String:
		dst.SetString(raw)
		return nil
	case reflect.Bool:
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("invalid bool %q: %w", raw, err)
		}
		dst.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, dst.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid int %q: %w", raw, err)
		}
		dst.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u, err := strconv.ParseUint(strings.TrimSpace(raw), 10, dst.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid uint %q: %w", raw, err)
		}
		dst.SetUint(u)
		return nil
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(strings.TrimSpace(raw), dst.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid float %q: %w", raw, err)
		}
		dst.SetFloat(f)
		return nil
	case reflect.Slice:
		parts := splitList(raw, sep)
		sliceVal := reflect.MakeSlice(dst.Type(), len(parts), len(parts))
		for i, part := range parts {
			if err := parseStringIntoValue(part, sep, sliceVal.Index(i)); err != nil {
				return fmt.Errorf("slice element [%d]: %w", i, err)
			}
		}
		dst.Set(sliceVal)
		return nil
	case reflect.Map:
		parts := splitList(raw, sep)
		mapVal := reflect.MakeMapWithSize(dst.Type(), len(parts))
		for _, part := range parts {
			kv := strings.SplitN(part, ":", 2)
			if len(kv) != 2 {
				return fmt.Errorf("invalid map entry %q: expected key:value", part)
			}
			k := reflect.New(dst.Type().Key()).Elem()
			v := reflect.New(dst.Type().Elem()).Elem()
			if err := parseStringIntoValue(strings.TrimSpace(kv[0]), sep, k); err != nil {
				return fmt.Errorf("map key %q: %w", kv[0], err)
			}
			if err := parseStringIntoValue(strings.TrimSpace(kv[1]), sep, v); err != nil {
				return fmt.Errorf("map value for %q: %w", kv[0], err)
			}
			mapVal.SetMapIndex(k, v)
		}
		dst.Set(mapVal)
		return nil
	default:
		return fmt.Errorf("unsupported type %s", dst.Type())
	}
}

func splitList(raw, sep string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if sep == "" {
		sep = ","
	}
	if sep == "," {
		r := csv.NewReader(strings.NewReader(raw))
		r.TrimLeadingSpace = true
		if records, err := r.Read(); err == nil {
			for i := range records {
				records[i] = strings.TrimSpace(records[i])
			}
			return records
		}
	}
	parts := strings.Split(raw, sep)
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func unwrapConfigStructPtr(cfg any, fnName string) (reflect.Value, error) {
	v := reflect.ValueOf(cfg)
	if !v.IsValid() || v.Kind() != reflect.Ptr || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("config: %s requires a non-nil pointer to struct", fnName)
	}
	return v.Elem(), nil
}

func joinFieldPath(parent string, field reflect.StructField) string {
	if field.Anonymous {
		return parent
	}
	name := strings.Split(field.Tag.Get("toml"), ",")[0]
	if name == "" || name == "-" {
		name = field.Name
	}
	if parent == "" {
		return name
	}
	return parent + "." + name
}
