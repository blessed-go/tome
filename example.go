package tome

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// GenerateExample renders a deterministic, commented-out TOML configuration template.
// Uncommenting any key or section yields valid TOML syntax.
func GenerateExample(schema *SchemaNode) string {
	if schema == nil {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("# Automatically generated configuration template\n")

	var traverse func(node *SchemaNode)
	traverse = func(node *SchemaNode) {
		if node.Section != "" {
			sb.WriteString("\n")
			if header := formatSectionComment(node); header != "" {
				sb.WriteString(fmt.Sprintf("# # %s\n", header))
			}
			sb.WriteString(fmt.Sprintf("# [%s]\n", node.Section))
		}

		for _, field := range node.Fields {
			if comment := formatFieldComment(field); comment != "" {
				sb.WriteString(fmt.Sprintf("# # %s\n", comment))
			}
			sb.WriteString(fmt.Sprintf("# %s = %s\n", field.Key, formatTOMLLiteral(field)))
		}

		for _, child := range node.Children {
			traverse(child)
		}
	}

	traverse(schema)
	return sb.String()
}

func formatSectionComment(node *SchemaNode) string {
	var parts []string
	if node.Comment != "" {
		parts = append(parts, node.Comment)
	}
	if node.IsOptional {
		parts = append(parts, "(optional)")
	}
	if node.Fallback != "" {
		parts = append(parts, fmt.Sprintf("(fallback: %s)", node.Fallback))
	}
	return strings.Join(parts, " ")
}

func formatFieldComment(field SchemaField) string {
	var parts []string
	if field.IsRequired {
		parts = append(parts, formatRequiredComment(field.Comment))
	} else if field.Comment != "" {
		parts = append(parts, field.Comment)
	}
	if field.Fallback != "" {
		parts = append(parts, fmt.Sprintf("(fallback: %s)", field.Fallback))
	}
	if field.EnvVar != "" {
		parts = append(parts, fmt.Sprintf("(env: %s)", field.EnvVar))
	}
	return strings.Join(parts, " ")
}

func formatTOMLLiteral(field SchemaField) string {
	if field.Kind == reflect.Slice {
		if field.DefaultVal == "" {
			return "[]"
		}
		parts := splitList(field.DefaultVal, field.Separator)
		if len(parts) == 0 {
			return "[]"
		}
		var elemType reflect.Type
		if field.Type != nil {
			elemType = field.Type.Elem()
			for elemType.Kind() == reflect.Ptr {
				elemType = elemType.Elem()
			}
		}
		formatted := make([]string, len(parts))
		for i, p := range parts {
			formatted[i] = formatScalarTOMLLiteral(p, elemType, field.ElemKind)
		}
		return "[" + strings.Join(formatted, ", ") + "]"
	}

	if field.Kind == reflect.Map {
		return "{}"
	}

	if field.DefaultVal == "" {
		if field.Type == durationType {
			return `"0s"`
		}
		if field.Type == timeType {
			return "0001-01-01T00:00:00Z"
		}
		return GetZeroValueString(field.Kind)
	}

	return formatScalarTOMLLiteral(field.DefaultVal, field.Type, field.Kind)
}

func formatScalarTOMLLiteral(val string, t reflect.Type, kind reflect.Kind) string {
	if t == durationType {
		return strconv.Quote(val)
	}
	if t == timeType {
		if parsed, err := time.Parse(time.RFC3339, val); err == nil {
			return parsed.Format(time.RFC3339)
		}
		return strconv.Quote(val)
	}
	if t != nil && kind == reflect.Struct {
		return strconv.Quote(val)
	}

	switch kind {
	case reflect.Bool:
		if b, err := strconv.ParseBool(val); err == nil {
			return strconv.FormatBool(b)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if i, err := strconv.ParseInt(val, 10, 64); err == nil {
			return strconv.FormatInt(i, 10)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if u, err := strconv.ParseUint(val, 10, 64); err == nil {
			return strconv.FormatUint(u, 10)
		}
	case reflect.Float32, reflect.Float64:
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			s := strconv.FormatFloat(f, 'f', -1, 64)
			if !strings.Contains(s, ".") {
				s += ".0"
			}
			return s
		}
	}

	return strconv.Quote(val)
}
