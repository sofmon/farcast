package routes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// Parse reads a record, and refuses one that two programs could read
// differently or that this version does not know in full (ADR 0026 decision 2).
//
// encoding/json alone is not enough for that. It takes the last of two equal
// fields without a word, takes "Hostname" for "hostname", reads null as nothing
// there, and replaces bytes that are not UTF-8. With any of these the entrance
// could send visitors where `run` does not see that they go. So the fields are
// checked by name first, and decoded after that.
//
// The version comes before the rest, because the fields of another version are
// unknown here, and "another version" is the answer that helps.
func Parse(raw []byte) (*Document, error) {
	if len(raw) > MaxBytes {
		return nil, tooLong(len(raw))
	}
	if !utf8.Valid(raw) {
		return nil, invalid("it holds bytes that are not text")
	}
	// A map, because a struct would also take "Version" for "version". Unmarshal
	// reads to the end, so it also refuses anything after the document.
	var fields map[string]json.RawMessage
	err := json.Unmarshal(raw, &fields)
	var shape *json.UnmarshalTypeError
	switch {
	case errors.As(err, &shape), err == nil && fields == nil:
		return nil, invalid("it is not a JSON object")
	case err != nil:
		return nil, notJSON(err)
	}
	if err := checkFields(raw, nil); err != nil {
		return nil, err
	}

	var version *int
	if v, ok := fields["version"]; !ok {
		return nil, invalid("it does not say which version it is written in")
	} else if err := json.Unmarshal(v, &version); err != nil || version == nil {
		return nil, invalid("its version is not a number that a version can have")
	}
	if *version != Version {
		return nil, &VersionError{Found: *version}
	}

	if err := checkFields(raw, reflect.TypeFor[Document]()); err != nil {
		return nil, err
	}
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, notJSON(err)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	// The order of routes means nothing. In one order, every reader has the
	// same document.
	sortRoutes(d.Routes)
	if len(d.Routes) == 0 {
		d.Routes = nil
	}
	return &d, nil
}

// checkFields goes through every object in raw, at every level, and refuses a
// field that is written twice. With a struct type it also refuses a field that
// the type does not have under exactly this name, one that is not there, and
// null: a record without its routes must not read as "nothing is public".
func checkFields(raw []byte, t reflect.Type) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	// A number is not looked at here, and as a float a long one would fail.
	dec.UseNumber()
	return checkValue(dec, t, "")
}

// checkValue reads one value from dec. t is the type it will be decoded into,
// or nil when that is not known, and name is the field it stands in.
func checkValue(dec *json.Decoder, t reflect.Type, name string) error {
	tok, err := dec.Token()
	if err != nil {
		return notJSON(err)
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch tok {
	case nil:
		if t != nil {
			return invalid("the field %s is null, and a value belongs there", show(name))
		}
	case json.Delim('{'):
		known := fieldsOf(t)
		seen := map[string]bool{}
		for dec.More() {
			tok, err := dec.Token()
			if err != nil {
				return notJSON(err)
			}
			// The decoder has undone any \u escapes by now, so a field cannot
			// be written twice in two spellings.
			key, _ := tok.(string)
			if seen[key] {
				return invalid("the field %s is written twice, so it is not clear which one counts", show(key))
			}
			seen[key] = true
			f, ok := known[key]
			if known != nil && !ok {
				return unknownField(key, known)
			}
			if err := checkValue(dec, f.typ, key); err != nil {
				return err
			}
		}
		if err := missingField(known, seen, name); err != nil {
			return err
		}
		_, err = dec.Token() // the closing }
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && t.Kind() == reflect.Slice {
			elem = t.Elem()
		}
		for dec.More() {
			if err := checkValue(dec, elem, name); err != nil {
				return err
			}
		}
		_, err = dec.Token() // the closing ]
	}
	if err != nil {
		return notJSON(err)
	}
	return nil
}

// field is one field of a struct, as the record has to write it.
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
// name is reported, so one record always gives one message.
func missingField(known map[string]field, seen map[string]bool, in string) error {
	for _, name := range slices.Sorted(maps.Keys(known)) {
		if seen[name] || known[name].optional {
			continue
		}
		if in == "" {
			return invalid("it lacks the field %q, so it was not written by farcast, or was damaged", name)
		}
		return invalid("its field %q lacks the field %q, so it was not written by farcast, or was damaged", in, name)
	}
	return nil
}

func unknownField(key string, known map[string]field) error {
	for name := range known {
		if strings.EqualFold(name, key) {
			return invalid("it has the field %s, which must be written %q", show(key), name)
		}
	}
	return invalid("it has the field %s, which version %d does not have", show(key), Version)
}

// notJSON puts a decoding error into words, without the names of Go types that
// encoding/json would use.
func notJSON(err error) error {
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
			// record.
			what = "a number of the wrong size or shape"
		}
		return invalid("the field %s holds %s, which does not belong there", show(shape.Field), what)
	}
	return fmt.Errorf("the route record cannot be read, because it is not correct JSON: %w", err)
}
