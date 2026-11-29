package lib

// Field is one field of a decoded JSON value, or nil if the value is not an
// object or has no such field. A JSON null is nil too, so use FieldOK where an
// absent field and a null one mean different things.
func Field(v any, name string) any {
	value, _ := FieldOK(v, name)
	return value
}

// FieldOK is Field with a flag that is false when the value is not an object or
// has no such field. The TypeScript field() gives undefined for an absent field
// and null for a JSON null, and some callers tell them apart.
func FieldOK(v any, name string) (any, bool) {
	object, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	value, present := object[name]
	return value, present
}
