// Package strictjson reads the small documents that Concourse's parts leave for
// one another in the cluster, and refuses one that two programs could read
// differently or that this version does not know in full (ADR 0026 decision 2).
//
// encoding/json alone is not enough for that. It takes the last of two equal
// fields without a word, takes "Hostname" for "hostname", reads null as nothing
// there, and replaces bytes that are not UTF-8. With any of these the entrance
// could send visitors where `run` does not see that they go. So the fields are
// checked by name first, and decoded after that.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Form is what a reader knows of a document before it opens it.
type Form struct {
	// Name is how messages call it, "the route record" for example.
	Name string

	// Version is the one version that this program reads and writes.
	Version int

	// MaxBytes is the longest document that is looked at.
	MaxBytes int
}

// VersionError is a document in a version this program does not know. Nothing
// else in it was read.
type VersionError struct{ Found int }

func (e *VersionError) Error() string {
	return fmt.Sprintf("it is written in version %d, which this program does not know", e.Found)
}

// Decode reads a document into a T, whose fields all have a name in JSON. Every
// field has to be there, unless its tag says omitempty. What the values mean is
// for the caller to check.
//
// The version comes before the rest, because the fields of another version are
// unknown here, and "another version" is the answer that helps.
func Decode[T any](raw []byte, f Form) (*T, error) {
	if len(raw) > f.MaxBytes {
		return nil, f.TooLong(len(raw))
	}
	if !utf8.Valid(raw) {
		return nil, f.Invalid("it holds bytes that are not text")
	}
	// A map, because a struct would also take "Version" for "version". Unmarshal
	// reads to the end, so it also refuses anything after the document.
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	var shape *json.UnmarshalTypeError
	switch {
	case errors.As(err, &shape), err == nil && fields == nil:
		return nil, f.Invalid("it is not a JSON object")
	case err != nil:
		return nil, f.notJSON(err)
	}
	if err := f.checkFields(raw, nil); err != nil {
		return nil, err
	}

	var version *int
	if v, ok := fields["version"]; !ok {
		return nil, f.Invalid("it does not say which version it is written in")
	} else if err := json.Unmarshal(v, &version); err != nil || version == nil {
		return nil, f.Invalid("its version is not a number that a version can have")
	}
	if *version != f.Version {
		return nil, &VersionError{Found: *version}
	}

	if err := f.checkFields(raw, reflect.TypeFor[T]()); err != nil {
		return nil, err
	}
	out := new(T)
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, f.notJSON(err)
	}
	return out, nil
}

// Encode writes a document the way Decode reads it: two spaces for each level,
// and <, > and & as they are.
func Encode(v any, f Form) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("%s cannot be written: %w", f.Name, err)
	}
	if buf.Len() > f.MaxBytes {
		return nil, f.TooLong(buf.Len())
	}
	return buf.Bytes(), nil
}

// Invalid is a fault of the document, in one form for every message about it.
func (f Form) Invalid(format string, args ...any) error {
	return fmt.Errorf(f.Name+" is not valid: "+format, args...)
}

// TooLong is the fault of a document with n bytes.
func (f Form) TooLong(n int) error {
	return f.Invalid("it is %d bytes long, and at most %d are allowed", n, f.MaxBytes)
}

// Show quotes a value for a message. The document may have been written by
// something hostile, and the message goes to a terminal: Quote escapes what
// could change what is shown there, and a very long value is cut.
func Show(s string) string {
	const most = 80
	if len(s) > most {
		s = s[:most] + "..."
	}
	return strconv.Quote(s)
}

// checkFields goes through every object in raw, at every level, and refuses a
// field that is written twice. With a struct type it also refuses a field that
// the type does not have under exactly this name, one that is not there, and
// null: a record without its routes must not read as "nothing is public".
func (f Form) checkFields(raw []byte, t reflect.Type) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	// A number is not looked at here, and as a float a long one would fail.
	dec.UseNumber()
	return f.checkValue(dec, t, "")
}

// checkValue reads one value from dec. t is the type it will be decoded into,
// or nil when that is not known, and name is the field it stands in.
func (f Form) checkValue(dec *json.Decoder, t reflect.Type, name string) error {
	tok, err := dec.Token()
	if err != nil {
		return f.notJSON(err)
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch tok {
	case nil:
		if t != nil {
			return f.Invalid("the field %s is null, and a value belongs there", Show(name))
		}
	case json.Delim('{'):
		known := fieldsOf(t)
		var elem reflect.Type
		if t != nil && t.Kind() == reflect.Map {
			elem = t.Elem()
		}
		seen := map[string]bool{}
		for dec.More() {
			tok, err := dec.Token()
			if err != nil {
				return f.notJSON(err)
			}
			// The decoder has undone any \u escapes by now, so a field cannot
			// be written twice in two spellings.
			key, _ := tok.(string)
			if seen[key] {
				return f.Invalid("the field %s is written twice, so it is not clear which one counts", Show(key))
			}
			seen[key] = true
			at, ok := known[key]
			if known != nil && !ok {
				return f.unknownField(key, known)
			}
			if at.typ == nil {
				at.typ = elem
			}
			if err := f.checkValue(dec, at.typ, key); err != nil {
				return err
			}
		}
		if err := f.missingField(known, seen, name); err != nil {
			return err
		}
		_, err = dec.Token() // the closing }
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && t.Kind() == reflect.Slice {
			elem = t.Elem()
		}
		for dec.More() {
			if err := f.checkValue(dec, elem, name); err != nil {
				return err
			}
		}
		_, err = dec.Token() // the closing ]
	}
	if err != nil {
		return f.notJSON(err)
	}
	return nil
}

// field is one field of a struct, as the document has to write it.
type field struct {
	typ      reflect.Type
	optional bool
}

// fieldsOf is a struct's fields by the names they have in JSON, or nil for
// anything else. A value of the wrong shape is refused when it is decoded.
func fieldsOf(t reflect.Type) map[string]field {
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	out := make(map[string]field, t.NumField())
	for f := range t.Fields() {
		name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
		out[name] = field{typ: f.Type, optional: options == "omitempty"}
	}
	return out
}

// missingField refuses an object that lacks one of its fields. The first by
// name is reported, so one document always gives one message.
func (f Form) missingField(known map[string]field, seen map[string]bool, in string) error {
	for _, name := range slices.Sorted(maps.Keys(known)) {
		if seen[name] || known[name].optional {
			continue
		}
		if in == "" {
			return f.Invalid("it lacks the field %q, so it was not written by farcast, or was damaged", name)
		}
		return f.Invalid("its field %q lacks the field %q, so it was not written by farcast, or was damaged", in, name)
	}
	return nil
}

func (f Form) unknownField(key string, known map[string]field) error {
	for name := range known {
		if strings.EqualFold(name, key) {
			return f.Invalid("it has the field %s, which must be written %q", Show(key), name)
		}
	}
	return f.Invalid("it has the field %s, which version %d does not have", Show(key), f.Version)
}

// notJSON puts a decoding error into words, without the names of Go types that
// encoding/json would use.
func (f Form) notJSON(err error) error {
	var shape *json.UnmarshalTypeError
	if errors.As(err, &shape) {
		var what string
		switch shape.Value {
		case "object":
			what = "a group of fields"
		case "array":
			what = "a list"
		case "string":
			what = "text in quotes"
		case "bool":
			what = "the value true or false"
		default:
			// "number 1.5". The number is left out: it can be as long as the
			// document.
			what = "a number of the wrong size or shape"
		}
		return f.Invalid("the field %s holds %s, which does not belong there", Show(shape.Field), what)
	}
	return fmt.Errorf("%s cannot be read, because it is not correct JSON: %w", f.Name, err)
}
