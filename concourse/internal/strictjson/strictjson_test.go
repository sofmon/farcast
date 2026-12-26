package strictjson

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

type inner struct {
	Name string   `json:"name"`
	Tags []string `json:"tags,omitempty"`
}

type sample struct {
	Version int               `json:"version"`
	One     *inner            `json:"one,omitempty"`
	Many    []inner           `json:"many,omitempty"`
	Named   map[string]inner  `json:"named,omitempty"`
	Words   map[string]string `json:"words,omitempty"`
}

var form = Form{Name: "the sample", Version: 1, MaxBytes: 400}

func TestWhatIsWrittenIsReadBack(t *testing.T) {
	in := sample{
		Version: 1, One: &inner{Name: "a<b>&", Tags: []string{"x"}}, Many: []inner{{Name: "c"}},
		Named: map[string]inner{"n": {Name: "d"}}, Words: map[string]string{"w": "e"},
	}
	raw, err := Encode(in, form)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(raw); !strings.Contains(s, `"a<b>&"`) || !strings.HasSuffix(s, "}\n") {
		t.Errorf("written as\n%s", s)
	}
	out, err := Decode[sample](raw, form)
	if err != nil || !reflect.DeepEqual(*out, in) {
		t.Errorf("%+v, %v", out, err)
	}
	if _, err := Encode(sample{Version: 1, Words: map[string]string{"w": strings.Repeat("x", 400)}}, form); err == nil {
		t.Error("a text above the limit was written")
	}
}

func TestWhatIsRefused(t *testing.T) {
	for what, text := range map[string]string{
		"nothing":                    ``,
		"spaces":                     "  \n",
		"null":                       `null`,
		"a word":                     `"x"`,
		"a list":                     `[]`,
		"cut off":                    `{"version":1`,
		"two documents":              `{"version":1}{"version":1}`,
		"text behind it":             `{"version":1} x`,
		"no version":                 `{}`,
		"a version that is text":     `{"version":"1"}`,
		"a version that is null":     `{"version":null}`,
		"a version with a fraction":  `{"version":1.5}`,
		"a field twice":              `{"version":1,"version":1}`,
		"a field twice inside":       `{"version":1,"one":{"name":"a","name":"b"}}`,
		"a field twice in a list":    `{"version":1,"many":[{"name":"a"},{"name":"a","name":"b"}]}`,
		"a name twice in a map":      `{"version":1,"words":{"a":"1","a":"2"}}`,
		"a name written another way": `{"version":1,"words":{"a":"1","\u0061":"2"}}`,
		"an unknown field":           `{"version":1,"extra":1}`,
		"an unknown field inside":    `{"version":1,"one":{"name":"a","extra":1}}`,
		"an unknown field in a map":  `{"version":1,"named":{"n":{"name":"a","extra":1}}}`,
		"a null in a map":            `{"version":1,"named":{"n":null}}`,
		"capital letters":            `{"Version":1}`,
		"capital letters inside":     `{"version":1,"one":{"Name":"a"}}`,
		"not text":                   "{\"version\":1,\"words\":{\"a\":\"\xff\"}}",
		"too long":                   `{"version":1}` + strings.Repeat(" ", 400),
		"too deep":                   `{"version":1,"extra":` + strings.Repeat("[", 150) + strings.Repeat("]", 150) + `}`,
	} {
		if got, err := Decode[sample]([]byte(text), form); err == nil {
			t.Errorf("%s: is read as %+v", what, got)
		} else if s := err.Error(); !strings.Contains(s, "the sample") || strings.ContainsRune(s, '\n') || !utf8.ValidString(s) {
			t.Errorf("%s: %q", what, s)
		}
	}

	var other *VersionError
	if _, err := Decode[sample]([]byte(`{"version":7,"new":{"a":1}}`), form); !errors.As(err, &other) || other.Found != 7 {
		t.Errorf("a newer version with a new field: %v", err)
	}
}

func TestShow(t *testing.T) {
	if got := Show("a\nb\"" + strings.Repeat("x", 500)); strings.Contains(got, "\n") || len(got) > 120 {
		t.Errorf("%q", got)
	}
}

// FuzzDecode holds Decode to Go's own reader: what it accepts, Go reads the
// same way, and it survives being written.
func FuzzDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"one":{"name":"a","tags":["b"]},"words":{"c":"d"}}`))
	f.Add([]byte(`{"version":1,"many":[{"name":"\u00e9"}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, err := Decode[sample](raw, form)
		if err != nil {
			return
		}
		var plain sample
		if err := json.Unmarshal(raw, &plain); err != nil || !reflect.DeepEqual(plain, *got) {
			t.Fatalf("%+v, and Go reads %+v, %v", *got, plain, err)
		}
		again, err := Encode(got, Form{Name: "x", Version: 1, MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Decode[sample](again, Form{Name: "x", Version: 1, MaxBytes: 1 << 20}); err != nil {
			t.Fatalf("written, and not read: %v", err)
		}
	})
}
