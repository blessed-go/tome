package tome

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2/unstable/edit"
)

// RepairTOMLFile patches missing non-fallback, non-optional keys into path without
// destroying existing user comments or formatting.
func RepairTOMLFile(path string, schema *SchemaNode) (bool, error) {
	return repairTOMLFile(path, schema, io.Discard)
}

func repairTOMLFile(path string, schema *SchemaNode, logger io.Writer) (bool, error) {
	if schema == nil {
		return false, fmt.Errorf("config: schema cannot be nil")
	}
	if logger == nil {
		logger = io.Discard
	}

	fileBytes, err := os.ReadFile(path)
	isNotExist := errors.Is(err, fs.ErrNotExist)
	if err != nil && !isNotExist {
		return false, fmt.Errorf("failed to read existing config: %w", err)
	}

	if isNotExist {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, fmt.Errorf("failed to create config dir: %w", err)
		}
		fileBytes = []byte{}
	}

	doc, err := edit.Parse(fileBytes)
	if err != nil {
		return false, fmt.Errorf("invalid TOML syntax in configuration file: %w", err)
	}

	patched := false
	var applySchema func(node *SchemaNode, pathAcc []string) error
	applySchema = func(node *SchemaNode, pathAcc []string) error {
		// Never materialize defaults inside fallback sections: active keys would override inheritance.
		if node.Fallback != "" {
			if _, exists := doc.Get(pathAcc); !exists {
				fmt.Fprintf(logger, "auto-repair: skipped fallback section [%s] (inherits from %s; see .example)\n", node.Section, node.Fallback)
			}
			return nil
		}

		// Do not force-create optional *Struct sections; patch them only if already present on disk.
		if node.IsOptional {
			if _, exists := doc.Get(pathAcc); !exists {
				fmt.Fprintf(logger, "auto-repair: skipped optional section [%s] (disabled when absent; see .example)\n", node.Section)
				return nil
			}
		}

		for _, field := range node.Fields {
			fieldPath := append(append([]string(nil), pathAcc...), field.Key)
			if _, ok := doc.Get(fieldPath); ok {
				continue
			}

			// Do not write fallback fields to disk; writing a static value breaks fallback resolution.
			if field.Fallback != "" {
				fmt.Fprintf(logger, "auto-repair: skipped fallback key %q (inherits from %s)\n", field.Path, field.Fallback)
				continue
			}

			var valToSet any
			comment := field.Comment
			if field.IsRequired && field.DefaultVal == "" {
				valToSet = zeroEditValue(field)
				comment = formatRequiredComment(comment)
			} else {
				valToSet = parseEditValue(field)
			}

			if err := doc.Set(fieldPath, valToSet); err != nil {
				return fmt.Errorf("failed to set missing field %v: %w", fieldPath, err)
			}
			if comment != "" {
				doc.SetComment(fieldPath, comment)
			}
			patched = true
		}

		for _, child := range node.Children {
			childPath := append(append([]string(nil), pathAcc...), child.Key)
			if err := applySchema(child, childPath); err != nil {
				return err
			}
		}
		return nil
	}

	if err := applySchema(schema, nil); err != nil {
		return false, err
	}

	if patched || isNotExist {
		updatedBytes := doc.Bytes()
		if err := writeFileInPlace(path, updatedBytes, 0o600); err != nil {
			return false, err
		}
	}

	return patched, nil
}

func formatRequiredComment(comment string) string {
	if strings.Contains(comment, "[REQUIRED]") {
		return comment
	}
	if comment == "" {
		return "[REQUIRED]"
	}
	return "[REQUIRED] " + comment
}

func parseEditValue(field SchemaField) any {
	if field.DefaultVal == "" {
		return zeroEditValue(field)
	}
	if field.Type == durationType {
		return field.DefaultVal
	}
	if field.Type == timeType {
		if t, err := time.Parse(time.RFC3339, field.DefaultVal); err == nil {
			return t
		}
		return field.DefaultVal
	}
	if field.Type != nil && field.Kind == reflect.Struct {
		// TextUnmarshaler scalar struct.
		return field.DefaultVal
	}
	if field.Kind == reflect.Slice {
		parts := splitList(field.DefaultVal, field.Separator)
		res := make([]any, len(parts))
		var elemType reflect.Type
		if field.Type != nil {
			elemType = field.Type.Elem()
			for elemType.Kind() == reflect.Ptr {
				elemType = elemType.Elem()
			}
		}
		for i, p := range parts {
			res[i] = parseScalarEditValue(p, elemType, field.ElemKind)
		}
		return res
	}
	return parseScalarEditValue(field.DefaultVal, field.Type, field.Kind)
}

func parseScalarEditValue(val string, t reflect.Type, kind reflect.Kind) any {
	if t == durationType {
		return val
	}
	if t == timeType {
		if parsed, err := time.Parse(time.RFC3339, val); err == nil {
			return parsed
		}
		return val
	}
	switch kind {
	case reflect.Bool:
		if b, err := strconv.ParseBool(val); err == nil {
			return b
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if i, err := strconv.ParseInt(val, 10, 64); err == nil {
			return i
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if u, err := strconv.ParseUint(val, 10, 64); err == nil {
			if u <= math.MaxInt64 {
				return int64(u)
			}
			return u
		}
	case reflect.Float32, reflect.Float64:
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f
		}
	}
	return val
}

func zeroEditValue(field SchemaField) any {
	if field.Type == durationType {
		return "0s"
	}
	if field.Type == timeType {
		return time.Time{}
	}
	return GetZeroValueByType(field.Kind)
}

// GetZeroValueByType returns a TOML-editable Go zero value for the given kind.
func GetZeroValueByType(kind reflect.Kind) any {
	switch kind {
	case reflect.Bool:
		return false
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int64(0)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(0)
	case reflect.Float32, reflect.Float64:
		return float64(0.0)
	case reflect.Slice:
		return []any{}
	case reflect.Map:
		return map[string]any{}
	default:
		return ""
	}
}

// writeFileInPlace preserves the existing inode (for Docker bind-mounts) and existing permissions.
// New files are created with defaultPerm (0600 for config files).
func writeFileInPlace(path string, data []byte, defaultPerm fs.FileMode) error {
	perm := defaultPerm
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("failed to open config file for writing: %w", err)
	}

	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("failed to write config file: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("failed to sync config file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("failed to close config file: %w", err)
	}
	return nil
}

func writeFileIfChanged(path string, data []byte, perm fs.FileMode) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	return os.WriteFile(path, data, perm)
}
