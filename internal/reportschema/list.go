package reportschema

import (
	"bytes"
	"encoding/json"
)

// List is an array in a JSON report. It encodes a nil list as [], so a report
// never carries null where its schema says array (docs/CLI.md § Output Rules).
type List[T any] []T

// MarshalJSON writes l as an array, [] when nil.
func (l List[T]) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return encodeNoEscape([]T(l))
}

// ListPtr is a pointer to items as a List, for an optional report list that,
// once present, still writes [] when empty.
func ListPtr[T any](items []T) *List[T] {
	list := List[T](items)
	return &list
}

// Map is an object of values in a JSON report. It encodes a nil map as {}.
type Map[K comparable, V any] map[K]V

// MarshalJSON writes m as an object, {} when nil.
func (m Map[K, V]) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	return encodeNoEscape(map[K]V(m))
}

// encodeNoEscape encodes value without escaping HTML, so the report encoder's
// setting holds inside a List or Map too.
func encodeNoEscape(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
