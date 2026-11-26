// Package patch implements JSON Pointer reads/writes that preserve every
// other key, plus atomic file writes. It is the only place that mutates
// upstream credential files.
package patch

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/webkaz-labs/kagikae/internal/l10n"
)

// The documents this package parses hold credentials, so a parse diagnostic names
// one of these fixed reasons and never the document's bytes. encoding/json's own
// errors quote input ("invalid character 'S' looking for beginning of value"
// echoes the first byte of a malformed token, and a type error on a number echoes
// the number), and hujson's quote whole literals; every caller that wraps a parse
// error would carry that into output.
var (
	errSyntax          = l10n.Errorf("the document has a syntax error")
	errTruncated       = l10n.Errorf("the document ends before its value is complete")
	errTrailingValue   = l10n.Errorf("unexpected value after top-level value")
	errMemberNotString = l10n.Errorf("object member name is not a string")
	errDuplicateMember = l10n.Errorf("duplicate object member")
	errUnexpectedType  = l10n.Errorf("a member has an unexpected type")
)

// RedactParseError returns the fixed reason for a JSON or JSONC parse error, so
// a caller that parses a credential document itself (an adapter's identity read)
// can say why it failed without quoting the document. A reason this package
// already returns passes through unchanged.
func RedactParseError(err error) error {
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.Is(err, errSyntax), errors.Is(err, errTruncated), errors.Is(err, errTrailingValue),
		errors.Is(err, errMemberNotString), errors.Is(err, errDuplicateMember), errors.Is(err, errUnexpectedType):
		return err
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return errTruncated
	// json.Unmarshal reports a truncated document as this fixed SyntaxError text.
	case errors.As(err, &syntaxErr) && syntaxErr.Error() == "unexpected end of JSON input":
		return errTruncated
	case errors.As(err, &typeErr):
		return errUnexpectedType
	default:
		return errSyntax
	}
}

// decodeDoc parses exactly one strict JSON value, rejects duplicate object
// members at every nesting level, and preserves number formatting via
// json.Number so re-encoding cannot corrupt large integers or floats.
func decodeDoc(doc []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, l10n.Errorf("parse json: %w", RedactParseError(err))
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			err = errTrailingValue
		}
		return nil, l10n.Errorf("parse json: %w", RedactParseError(err))
	}
	return v, nil
}

// decodeValue reads one value through the decoder's tokenizer, which already
// rejects mismatched delimiters; its own checks add duplicate-member rejection.
// Its errors are this package's fixed reasons or the decoder's, which decodeDoc
// redacts.
func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		object := make(map[string]any)
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errMemberNotString
			}
			if _, exists := object[key]; exists {
				return nil, errDuplicateMember
			}
			value, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		if closeToken, err := dec.Token(); err != nil {
			return nil, err
		} else if closeToken != json.Delim('}') {
			return nil, errSyntax
		}
		return object, nil
	case '[':
		array := make([]any, 0)
		for dec.More() {
			value, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		if closeToken, err := dec.Token(); err != nil {
			return nil, err
		} else if closeToken != json.Delim(']') {
			return nil, errSyntax
		}
		return array, nil
	default:
		return nil, errSyntax
	}
}

// EncodeJSON is the single JSON-file encoding policy (2-space indent, no
// HTML escaping, trailing newline). state and backup metadata use it too.
func EncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// splitPointer parses an RFC 6901 pointer like "/oauthAccount" into tokens.
func splitPointer(pointer string) ([]string, error) {
	if pointer == "" || !strings.HasPrefix(pointer, "/") {
		return nil, l10n.Errorf("invalid json pointer %q", pointer)
	}
	raw := strings.Split(pointer[1:], "/")
	tokens := make([]string, len(raw))
	for i, t := range raw {
		var decoded strings.Builder
		for j := 0; j < len(t); j++ {
			if t[j] != '~' {
				decoded.WriteByte(t[j])
				continue
			}
			if j+1 >= len(t) || (t[j+1] != '0' && t[j+1] != '1') {
				return nil, l10n.Errorf("invalid json pointer escape in %q", pointer)
			}
			if t[j+1] == '0' {
				decoded.WriteByte('~')
			} else {
				decoded.WriteByte('/')
			}
			j++
		}
		tokens[i] = decoded.String()
	}
	return tokens, nil
}

// GetPointer returns the raw JSON value at pointer and whether it exists.
func GetPointer(doc []byte, pointer string) (json.RawMessage, bool, error) {
	tokens, err := splitPointer(pointer)
	if err != nil {
		return nil, false, err
	}
	v, err := decodeDoc(doc)
	if err != nil {
		return nil, false, err
	}
	return getDecodedPointer(v, tokens)
}

func getDecodedPointer(v any, tokens []string) (json.RawMessage, bool, error) {
	for _, tok := range tokens {
		switch node := v.(type) {
		case map[string]any:
			child, ok := node[tok]
			if !ok {
				return nil, false, nil
			}
			v = child
		case []any:
			idx, err := strconv.Atoi(tok)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false, nil
			}
			v = node[idx]
		default:
			return nil, false, nil
		}
	}
	raw, err := encodeRaw(v)
	if err != nil {
		return nil, false, err
	}
	return raw, true, nil
}

func encodeRaw(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

// JSONPointerDocument batches strict JSON object reads and edits, preserving
// the original formatting outside edited members.
type JSONPointerDocument struct {
	original   []byte
	root       any
	operations []pointerOperation
}

func ParseJSONPointerDocument(doc []byte) (*JSONPointerDocument, error) {
	root, err := decodeDoc(doc)
	if err != nil {
		return nil, err
	}
	if _, ok := root.(map[string]any); !ok {
		return nil, l10n.Errorf("document root is not a json object")
	}
	return &JSONPointerDocument{original: doc, root: root}, nil
}

func (d *JSONPointerDocument) Get(pointer string) (json.RawMessage, bool, error) {
	tokens, err := splitPointer(pointer)
	if err != nil {
		return nil, false, err
	}
	return getDecodedPointer(d.root, tokens)
}

// Edit replaces a member or removes it when value is nil.
func (d *JSONPointerDocument) Edit(pointer string, value json.RawMessage) error {
	tokens, err := splitPointer(pointer)
	if err != nil {
		return err
	}
	var decoded any
	if value != nil {
		decoded, err = decodeDoc(value)
		if err != nil {
			return l10n.Errorf("pointer value: %w", err)
		}
	}
	ops, changed, err := planPointerRewrite(d.root, tokens, pointer, value, value == nil, true)
	if err != nil || !changed {
		return err
	}
	d.operations = append(d.operations, ops...)
	obj := d.root.(map[string]any)
	for _, token := range tokens[:len(tokens)-1] {
		obj = obj[token].(map[string]any)
	}
	leaf := tokens[len(tokens)-1]
	if value == nil {
		delete(obj, leaf)
	} else {
		obj[leaf] = decoded
	}
	return nil
}

func (d *JSONPointerDocument) Bytes() ([]byte, error) {
	if len(d.operations) == 0 {
		return d.original, nil
	}
	parsed, err := hujson.Parse(d.original)
	if err != nil {
		return nil, l10n.Errorf("parse json: %w", RedactParseError(err))
	}
	return patchAndPack(&parsed, d.operations, d.operations[0].Path)
}

// SetPointer returns the document with the value at pointer replaced (or
// created). All bytes outside the patched member are preserved; missing object
// paths are created. Array index creation is not supported.
func SetPointer(doc []byte, pointer string, value json.RawMessage) ([]byte, error) {
	return rewritePointer(doc, pointer, value, false)
}

// DeletePointer returns the document with the key at pointer removed. A
// missing key is not an error.
func DeletePointer(doc []byte, pointer string) ([]byte, error) {
	return rewritePointer(doc, pointer, nil, true)
}

func rewritePointer(doc []byte, pointer string, value json.RawMessage, remove bool) ([]byte, error) {
	tokens, err := splitPointer(pointer)
	if err != nil {
		return nil, err
	}
	root, err := decodeDoc(doc)
	if err != nil {
		return nil, err
	}
	if !remove {
		if _, err := decodeDoc(value); err != nil {
			return nil, l10n.Errorf("pointer value: %w", err)
		}
	}
	operations, changed, err := planPointerRewrite(root, tokens, pointer, value, remove, true)
	if err != nil {
		return nil, err
	}
	if !changed {
		return append([]byte(nil), doc...), nil
	}
	parsed, err := hujson.Parse(doc)
	if err != nil {
		return nil, l10n.Errorf("parse json: %w", RedactParseError(err))
	}
	return patchAndPack(&parsed, operations, pointer)
}

type pointerOperation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value,omitempty"`
}

func addPointerOperation(path string, value json.RawMessage) pointerOperation {
	return pointerOperation{Op: "add", Path: path, Value: value}
}

func removePointerOperation(path string) pointerOperation {
	return pointerOperation{Op: "remove", Path: path}
}

func planPointerRewrite(
	root any,
	tokens []string,
	pointer string,
	value json.RawMessage,
	remove bool,
	createParents bool,
) ([]pointerOperation, bool, error) {
	node, ok := root.(map[string]any)
	if !ok {
		return nil, false, l10n.Errorf("document root is not a json object")
	}
	operations := make([]pointerOperation, 0, len(tokens))
	for i, tok := range tokens[:len(tokens)-1] {
		child, exists := node[tok]
		if !exists {
			if remove {
				return nil, false, nil
			}
			if !createParents {
				return nil, false, l10n.Errorf("pointer %s parent does not exist", pointer)
			}
			created := map[string]any{}
			operations = append(operations,
				addPointerOperation(joinPointer(tokens[:i+1]), json.RawMessage(`{}`)))
			node[tok] = created
			node = created
			continue
		}
		childObj, isObj := child.(map[string]any)
		if !isObj {
			return nil, false, l10n.Errorf("pointer %s traverses a non-object", pointer)
		}
		node = childObj
	}
	leaf := tokens[len(tokens)-1]
	if remove {
		if _, exists := node[leaf]; !exists {
			return nil, false, nil
		}
		operations = append(operations, removePointerOperation(pointer))
	} else {
		operations = append(operations, addPointerOperation(pointer, value))
	}
	return operations, true, nil
}

func joinPointer(tokens []string) string {
	escaped := make([]string, len(tokens))
	for i, token := range tokens {
		token = strings.ReplaceAll(token, "~", "~0")
		escaped[i] = strings.ReplaceAll(token, "/", "~1")
	}
	return "/" + strings.Join(escaped, "/")
}
