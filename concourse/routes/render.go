package routes

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"
)

// RenderConfigMap renders the ConfigMap that holds the record.
//
// It is here, beside the document, so that its name and its key are written
// once: a reader that looked under another name would find nothing public and
// say so.
//
// resourceVersion is the ConfigMap's as it was read, or "" when there was none.
// When it is not "", the API server holds the write to it, so a record that
// another machine changed since then is answered 409 and not overwritten
// (ADR 0026 decision 2, as fatline/deploy.RenderPolicyConfigMap does it for the
// egress policy). A record that was not there carries none, and the API server
// cannot be told "only if it is still not there" this way.
//
// The document goes into data and nowhere else. In a label or an annotation a
// hostname could stay in the provider's audit log for 400 days.
func RenderConfigMap(d *Document, resourceVersion string) ([]byte, error) {
	if !quotable(resourceVersion) {
		return nil, fmt.Errorf("the route record cannot be written: the version it was read at, %s, "+
			"has a character in it that Kubernetes does not use", show(resourceVersion))
	}
	body, err := d.Marshal()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := configMapTemplate.Execute(&buf, map[string]string{
		"Name":            ConfigMapName,
		"Namespace":       Namespace,
		"ResourceVersion": resourceVersion,
		"Key":             Key,
		"Record":          indent(string(body)),
	}); err != nil {
		return nil, fmt.Errorf("the route record cannot be written: %w", err)
	}
	return buf.Bytes(), nil
}

// quotable reports whether s can stand between double quotes in YAML as it is:
// printable ASCII with no quote and no backslash.
func quotable(s string) bool {
	return printable(s) && !strings.ContainsAny(s, `"\`)
}

// indent moves the record to its place in the block below. JSON as Marshal
// writes it has no empty line and no line break inside a value.
func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n    ")
}

var configMapTemplate = template.Must(template.New("routes").Parse(`apiVersion: v1
kind: ConfigMap
metadata:
  name: {{.Name}}
  namespace: {{.Namespace}}
{{- if .ResourceVersion}}
  resourceVersion: "{{.ResourceVersion}}"
{{- end}}
  labels:
    app.kubernetes.io/name: concourse
    app.kubernetes.io/managed-by: farcast
# The route record (ADR 0026 decision 2): which hostnames of this instance are
# open to the internet, which application each one leads to, and what their
# traffic may cost. Only farcast writes it.
#
# It holds no secret. The key in it is the public half of each door's pair.
data:
  {{.Key}}: |
{{.Record}}
`))
