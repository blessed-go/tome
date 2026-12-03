package tome

import (
	"encoding"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var (
	durationType        = reflect.TypeOf(time.Duration(0))
	timeType            = reflect.TypeOf(time.Time{})
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

// SchemaField represents metadata for a single configuration field.
type SchemaField struct {
	Path       string
	Key        string
	EnvVar     string
	DefaultVal string
	Separator  string
	Comment    string
	Fallback   string
	IsRequired bool
	Type       reflect.Type
	Kind       reflect.Kind
	ElemKind   reflect.Kind
}

// SchemaNode represents a hierarchical node within the configuration structure.
// Children are stored in declaration order to guarantee deterministic output.
type SchemaNode struct {
	Key        string
	Section    string
	Comment    string
	Fallback   string
	IsOptional bool
	Fields     []SchemaField
	Children   []*SchemaNode
}

// Child returns a direct child node by TOML section key, or nil if not found.
func (n *SchemaNode) Child(key string) *SchemaNode {
	if n == nil {
		return nil
	}
	for _, child := range n.Children {
		if child.Key == key {
			return child
		}
	}
	return nil
}

// isScalarType reports whether t should be treated as a leaf value rather than a nested TOML table.
// Non-structs, time.Time, and any encoding.TextUnmarshaler implementation are treated as scalars.
func isScalarType(t reflect.Type) bool {
	if t == nil {
		return true
	}
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return true
	}
	if t == timeType {
		return true
	}
	return t.Implements(textUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType)
}

// BuildSchema inspects a struct type and constructs a deterministic SchemaNode tree.
func BuildSchema(t reflect.Type, currentSection string) (*SchemaNode, error) {
	return buildSchema(t, currentSection, "", make(map[reflect.Type]bool))
}

func buildSchema(t reflect.Type, currentSection, envPrefix string, seen map[reflect.Type]bool) (*SchemaNode, error) {
	if t == nil {
		return nil, fmt.Errorf("config: schema target type cannot be nil")
	}
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("config: schema target type must be a struct, got %s", t.Kind())
	}
	if seen[t] {
		return nil, fmt.Errorf("config: recursive struct type detected at %q (%s)", currentSection, t)
	}

	seen[t] = true
	defer delete(seen, t)

	node := &SchemaNode{
		Section:  currentSection,
		Fields:   make([]SchemaField, 0),
		Children: make([]*SchemaNode, 0),
	}

	if err := parseStructToNode(t, currentSection, envPrefix, node, seen); err != nil {
		return nil, err
	}

	return node, nil
}

func shouldSkipStructField(field reflect.StructField) bool {
	if field.PkgPath == "" {
		return false
	}
	return !field.Anonymous || isScalarType(field.Type)
}

func parseStructToNode(t reflect.Type, currentSection, envPrefix string, node *SchemaNode, seen map[reflect.Type]bool) error {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if shouldSkipStructField(field) {
			continue
		}

		tomlTag := field.Tag.Get("toml")
		if tomlTag == "-" {
			continue
		}

		isPtr := field.Type.Kind() == reflect.Ptr
		fieldType := field.Type
		for fieldType.Kind() == reflect.Ptr {
			fieldType = fieldType.Elem()
		}

		childEnvPrefix := envPrefix + field.Tag.Get("env-prefix")

		if field.Anonymous && !isScalarType(fieldType) {
			if seen[fieldType] {
				return fmt.Errorf("config: recursive embedded struct type detected at %q (%s)", currentSection, fieldType)
			}
			seen[fieldType] = true
			err := parseStructToNode(fieldType, currentSection, childEnvPrefix, node, seen)
			delete(seen, fieldType)
			if err != nil {
				return err
			}
			continue
		}

		key := strings.Split(tomlTag, ",")[0]
		if key == "" {
			key = field.Name
		}

		fullPath := key
		if currentSection != "" {
			fullPath = currentSection + "." + key
		}

		comment := field.Tag.Get("comment")
		fallback := field.Tag.Get("fallback")
		envDefault := field.Tag.Get("env-default")
		required := field.Tag.Get("env-required") == "true"
		sep := field.Tag.Get("env-separator")
		if sep == "" {
			sep = ","
		}

		envVar := ""
		if rawEnv := firstCSVItem(field.Tag.Get("env")); rawEnv != "" {
			envVar = envPrefix + rawEnv
		}

		if !isScalarType(fieldType) {
			childNode, err := buildSchema(fieldType, fullPath, childEnvPrefix, seen)
			if err != nil {
				return err
			}
			childNode.Key = key
			childNode.Comment = comment
			childNode.Fallback = fallback
			childNode.IsOptional = isPtr
			node.Children = append(node.Children, childNode)
			continue
		}

		if envDefault != "" && fallback != "" {
			return fmt.Errorf("field %s: mutual exclusivity violation: cannot define both env-default and fallback", fullPath)
		}

		var elemKind reflect.Kind
		if fieldType.Kind() == reflect.Slice {
			elemType := fieldType.Elem()
			for elemType.Kind() == reflect.Ptr {
				elemType = elemType.Elem()
			}
			elemKind = elemType.Kind()
		}

		node.Fields = append(node.Fields, SchemaField{
			Path:       fullPath,
			Key:        key,
			EnvVar:     envVar,
			DefaultVal: envDefault,
			Separator:  sep,
			Comment:    comment,
			Fallback:   fallback,
			IsRequired: required,
			Type:       fieldType,
			Kind:       fieldType.Kind(),
			ElemKind:   elemKind,
		})
	}
	return nil
}

func firstCSVItem(raw string) string {
	if raw == "" {
		return ""
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			return part
		}
	}
	return ""
}

// GetZeroValueString returns a TOML-valid zero placeholder literal for the given kind.
func GetZeroValueString(kind reflect.Kind) string {
	switch kind {
	case reflect.Bool:
		return "false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "0"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "0"
	case reflect.Float32, reflect.Float64:
		return "0.0"
	case reflect.Slice:
		return "[]"
	case reflect.Map:
		return "{}"
	default:
		return `""`
	}
}
