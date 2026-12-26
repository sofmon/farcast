package routes

import (
	"errors"
	"slices"

	"github.com/sofmon/farcast/concourse/internal/strictjson"
)

// form is how the record is written.
var form = strictjson.Form{Name: "the route record", Version: Version, MaxBytes: MaxBytes}

// Parse reads a record, and refuses one that two programs could read
// differently or that this version does not know in full (ADR 0026 decision 2).
func Parse(raw []byte) (*Document, error) {
	d, err := strictjson.Decode[Document](raw, form)
	var other *strictjson.VersionError
	switch {
	case errors.As(err, &other):
		return nil, &VersionError{Found: other.Found}
	case err != nil:
		return nil, err
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	// The order of hostnames means nothing. In one order, every reader has the
	// same document.
	sortRoutes(d.Routes)
	slices.Sort(d.Former)
	if len(d.Routes) == 0 {
		d.Routes = nil
	}
	if len(d.Former) == 0 {
		d.Former = nil
	}
	return d, nil
}

func invalid(format string, args ...any) error { return form.Invalid(format, args...) }

func show(s string) string { return strictjson.Show(s) }
