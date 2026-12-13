package reportschema

import (
	"bytes"
	"encoding/json"
)

// List is an array in a JSON report. It encodes a nil list as [], so a report
// never carries null where its schema says array (docs/CLI.md § Output Rules).
type List[T any] []T

// MarshalJSON writes l as an array, [] when nil, without escaping HTML so the
// report encoder's setting holds inside it too.
func (l List[T]) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode([]T(l)); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// Map is an object of values in a JSON report. It encodes a nil map as {}.
type Map[K comparable, V any] map[K]V

// MarshalJSON writes m as an object, {} when nil, without escaping HTML.
func (m Map[K, V]) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("{}"), nil
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(map[K]V(m)); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
