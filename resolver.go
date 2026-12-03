package tome

import (
	"fmt"
	"reflect"
	"strings"
)

// FallbackResolver resolves `fallback:"path"` tags across a configuration struct as a DAG.
type FallbackResolver struct {
	root            reflect.Value
	visited         map[string]bool
	visiting        map[string]bool
	resolvedSubtree map[string]bool
}

// NewFallbackResolver constructs a resolver for a non-nil pointer to a configuration struct.
func NewFallbackResolver(root reflect.Value) (*FallbackResolver, error) {
	if !root.IsValid() || root.Kind() != reflect.Ptr || root.IsNil() || root.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("root must be a non-nil pointer to struct")
	}
	return &FallbackResolver{
		root:            root.Elem(),
		visited:         make(map[string]bool),
		visiting:        make(map[string]bool),
		resolvedSubtree: make(map[string]bool),
	}, nil
}

// Resolve evaluates all fallback tags in dependency order.
func (r *FallbackResolver) Resolve() error {
	return r.resolveValue("", r.root)
}

func (r *FallbackResolver) resolveValue(prefix string, current reflect.Value) error {
	if !current.IsValid() {
		return nil
	}
	if current.Kind() == reflect.Ptr {
		if current.IsNil() {
			return nil
		}
		current = current.Elem()
	}

	if current.Kind() == reflect.Slice || current.Kind() == reflect.Array {
		for i := 0; i < current.Len(); i++ {
			elemPath := fmt.Sprintf("%s[%d]", prefix, i)
			if err := r.resolveValue(elemPath, current.Index(i)); err != nil {
				return err
			}
		}
		return nil
	}

	if current.Kind() == reflect.Map {
		for _, key := range current.MapKeys() {
			val := current.MapIndex(key)
			elemPath := fmt.Sprintf("%s[%v]", prefix, key.Interface())

			if val.Kind() == reflect.Struct {
				copyVal := reflect.New(val.Type()).Elem()
				copyVal.Set(val)
				if err := r.resolveValue(elemPath, copyVal); err != nil {
					return err
				}
				current.SetMapIndex(key, copyVal)
			} else {
				if err := r.resolveValue(elemPath, val); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if current.Kind() != reflect.Struct || isScalarType(current.Type()) {
		return nil
	}

	if prefix != "" && r.resolvedSubtree[prefix] {
		return nil
	}

	t := current.Type()
	for i := 0; i < current.NumField(); i++ {
		fieldVal := current.Field(i)
		fieldType := t.Field(i)
		if shouldSkipStructField(fieldType) {
			continue
		}

		tomlRaw := fieldType.Tag.Get("toml")
		if tomlRaw == "-" {
			continue
		}

		if fieldType.Anonymous && !isScalarType(fieldType.Type) {
			if err := r.resolveValue(prefix, fieldVal); err != nil {
				return err
			}
			continue
		}

		tomlTag := strings.Split(tomlRaw, ",")[0]
		if tomlTag == "" {
			tomlTag = fieldType.Name
		}

		fieldPath := tomlTag
		if prefix != "" {
			fieldPath = prefix + "." + tomlTag
		}

		fallbackPath := fieldType.Tag.Get("fallback")
		if fallbackPath != "" {
			if err := r.resolveFieldWithPath(fieldPath, fieldVal, fallbackPath); err != nil {
				return err
			}
		}

		if fieldVal.Kind() == reflect.Ptr && fieldVal.IsNil() {
			continue
		}
		if err := r.resolveValue(fieldPath, fieldVal); err != nil {
			return err
		}
	}

	if prefix != "" {
		r.resolvedSubtree[prefix] = true
	}
	return nil
}

func (r *FallbackResolver) hasActiveCycle(path string) bool {
	if r.visiting[path] {
		return true
	}
	for active := range r.visiting {
		if !r.visiting[active] {
			continue
		}
		if strings.HasPrefix(path, active+".") || strings.HasPrefix(active, path+".") {
			return true
		}
	}
	return false
}

func (r *FallbackResolver) resolveFieldWithPath(fieldPath string, fieldVal reflect.Value, fallbackPath string) error {
	if r.visited[fieldPath] {
		return nil
	}
	if r.hasActiveCycle(fieldPath) {
		return fmt.Errorf("circular fallback dependency detected at path: %s", fieldPath)
	}

	r.visiting[fieldPath] = true
	defer delete(r.visiting, fieldPath)

	srcVal, srcField, exists := getFieldAndTypeByPath(r.root, fallbackPath)
	if !exists {
		return fmt.Errorf("fallback source path %q for field %q does not exist", fallbackPath, fieldPath)
	}

	if r.hasActiveCycle(fallbackPath) {
		return fmt.Errorf("circular fallback dependency detected at path: %s", fallbackPath)
	}

	// Resolve source's own fallback chain first.
	srcFallback := srcField.Tag.Get("fallback")
	if srcFallback != "" && !r.visited[fallbackPath] {
		if err := r.resolveFieldWithPath(fallbackPath, srcVal, srcFallback); err != nil {
			return err
		}
	}

	// Ensure any nested fallbacks inside srcVal are resolved regardless of field declaration order.
	if !isScalarType(srcVal.Type()) && !r.resolvedSubtree[fallbackPath] {
		if err := r.resolveValue(fallbackPath, srcVal); err != nil {
			return err
		}
	}

	if srcVal.Kind() == reflect.Ptr && srcVal.IsNil() {
		r.visited[fieldPath] = true
		return nil
	}

	destType := fieldVal.Type()
	for destType.Kind() == reflect.Ptr {
		destType = destType.Elem()
	}

	sourceVal := srcVal
	for sourceVal.Kind() == reflect.Ptr {
		if sourceVal.IsNil() {
			r.visited[fieldPath] = true
			return nil
		}
		sourceVal = sourceVal.Elem()
	}
	srcType := sourceVal.Type()

	if !isSafeConvertible(srcType, destType) {
		return fmt.Errorf("fallback type mismatch: cannot convert %s to %s for path %s", srcType, destType, fieldPath)
	}

	if !isScalarType(destType) && !isScalarType(srcType) {
		mergeStructs(fieldVal, srcVal)
	} else {
		assignValueIfZero(fieldVal, sourceVal)
	}

	r.visited[fieldPath] = true
	return nil
}

func isSafeConvertible(srcType, dstType reflect.Type) bool {
	if srcType == dstType || srcType.AssignableTo(dstType) {
		return true
	}
	// Do not allow raw int64 <-> time.Duration silent conversion.
	if srcType == durationType || dstType == durationType {
		return false
	}
	// Allow named-type conversion only within the same underlying kind
	// (e.g. string <-> CustomString), blocking Go's lossy int -> string / float -> int conversions.
	return srcType.Kind() == dstType.Kind() && srcType.ConvertibleTo(dstType)
}

func assignValueIfZero(dst, src reflect.Value) {
	if !dst.CanSet() {
		return
	}
	if src.Kind() == reflect.Ptr {
		if src.IsNil() {
			return
		}
		src = src.Elem()
	}
	if isZeroValue(src) {
		return
	}

	if dst.Kind() == reflect.Ptr {
		if !dst.IsNil() {
			if !isZeroValue(dst.Elem()) {
				return
			}
		} else {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		dst = dst.Elem()
	} else if !isZeroValue(dst) {
		return
	}

	copied := deepCopyValue(src)
	if copied.Type().AssignableTo(dst.Type()) {
		dst.Set(copied)
	} else if isSafeConvertible(copied.Type(), dst.Type()) {
		dst.Set(copied.Convert(dst.Type()))
	}
}

func deepCopyValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		cp := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			cp.Index(i).Set(deepCopyValue(v.Index(i)))
		}
		return cp
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		cp := reflect.MakeMapWithSize(v.Type(), v.Len())
		for _, k := range v.MapKeys() {
			cp.SetMapIndex(k, deepCopyValue(v.MapIndex(k)))
		}
		return cp
	default:
		return v
	}
}

func mergeStructs(dst, src reflect.Value) {
	if !dst.IsValid() || !src.IsValid() {
		return
	}
	if src.Kind() == reflect.Ptr {
		if src.IsNil() {
			return
		}
		src = src.Elem()
	}
	if dst.Kind() == reflect.Ptr {
		if dst.IsNil() {
			if !dst.CanSet() || isZeroValue(src) {
				return
			}
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		dst = dst.Elem()
	}

	if dst.Kind() != reflect.Struct || src.Kind() != reflect.Struct {
		return
	}

	t := dst.Type()
	for i := 0; i < dst.NumField(); i++ {
		dstField := dst.Field(i)
		structField := t.Field(i)
		if shouldSkipStructField(structField) {
			continue
		}

		if structField.Anonymous && !isScalarType(structField.Type) {
			if dstField.Kind() == reflect.Ptr && dstField.IsNil() {
				if !dstField.CanSet() {
					continue
				}
				tmp := reflect.New(dstField.Type().Elem())
				mergeStructs(tmp.Elem(), src)
				if !isZeroValue(tmp.Elem()) {
					dstField.Set(tmp)
				}
			} else {
				mergeStructs(dstField, src)
			}
			continue
		}

		srcField := src.FieldByName(structField.Name)
		if !srcField.IsValid() || isZeroValue(srcField) {
			continue
		}
		if !dstField.CanSet() {
			continue
		}

		if !isScalarType(dstField.Type()) && !isScalarType(srcField.Type()) {
			mergeStructs(dstField, srcField)
			continue
		}

		assignValueIfZero(dstField, srcField)
	}
}

// findFieldInStruct recursively searches exported fields, including anonymous promoted structs.
func findFieldInStruct(current reflect.Value, part string) (reflect.Value, reflect.StructField, bool) {
	if !current.IsValid() {
		return reflect.Value{}, reflect.StructField{}, false
	}
	for current.Kind() == reflect.Ptr {
		if current.IsNil() {
			return reflect.Value{}, reflect.StructField{}, false
		}
		current = current.Elem()
	}
	if current.Kind() != reflect.Struct {
		return reflect.Value{}, reflect.StructField{}, false
	}

	t := current.Type()
	for i := 0; i < current.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" {
			continue
		}
		tomlRaw := field.Tag.Get("toml")
		if tomlRaw == "-" {
			continue
		}
		tomlTag := strings.Split(tomlRaw, ",")[0]
		if tomlTag == part || (tomlTag == "" && strings.EqualFold(field.Name, part)) || strings.EqualFold(field.Name, part) {
			return current.Field(i), field, true
		}
	}

	for i := 0; i < current.NumField(); i++ {
		field := t.Field(i)
		if !field.Anonymous || isScalarType(field.Type) {
			continue
		}
		subVal, subField, found := findFieldInStruct(current.Field(i), part)
		if found {
			return subVal, subField, true
		}
	}

	return reflect.Value{}, reflect.StructField{}, false
}

func getFieldAndTypeByPath(root reflect.Value, path string) (reflect.Value, reflect.StructField, bool) {
	parts := strings.Split(path, ".")
	current := root
	var lastField reflect.StructField
	var exists bool

	for _, part := range parts {
		current, lastField, exists = findFieldInStruct(current, part)
		if !exists {
			return reflect.Value{}, reflect.StructField{}, false
		}
	}
	return current, lastField, true
}

func isZeroValue(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Map:
		return v.IsNil() || v.Len() == 0
	case reflect.Ptr, reflect.Interface:
		return v.IsNil()
	default:
		return v.IsZero()
	}
}
