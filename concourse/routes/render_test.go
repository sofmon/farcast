package routes

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type configMap struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Metadata   map[string]any    `yaml:"metadata"`
	Data       map[string]string `yaml:"data"`
}

func rendered(t *testing.T, d *Document, resourceVersion string) (string, configMap) {
	t.Helper()
	out, err := RenderConfigMap(d, resourceVersion)
	if err != nil {
		t.Fatal(err)
	}
	var cm configMap
	if err := yaml.UnmarshalWithOptions(out, &cm, yaml.Strict()); err != nil {
		t.Fatalf("%v in\n%s", err, out)
	}
	return string(out), cm
}

func TestRenderConfigMap(t *testing.T) {
	d := testDocument()
	record, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	out, cm := rendered(t, d, "")
	if cm.APIVersion != "v1" || cm.Kind != "ConfigMap" {
		t.Errorf("it is a %s %s", cm.APIVersion, cm.Kind)
	}
	wantMeta := map[string]any{
		"name": "farcast-routes", "namespace": "farcast-system",
		"labels": map[string]any{"app.kubernetes.io/name": "concourse", "app.kubernetes.io/managed-by": "farcast"},
	}
	if !reflect.DeepEqual(cm.Metadata, wantMeta) {
		t.Errorf("its metadata is %v, want %v", cm.Metadata, wantMeta)
	}
	if len(cm.Data) != 1 || cm.Data["routes.json"] != string(record) {
		t.Errorf("its data is %q, want the record as Marshal writes it", cm.Data)
	}
	if back, err := Parse([]byte(cm.Data[Key])); err != nil || !reflect.DeepEqual(back, d) {
		t.Errorf("the record reads back as %+v, %v", back, err)
	}
	// Hostnames stay out of everything that an audit log can keep (ADR 0026
	// decision 2).
	if head, _, ok := strings.Cut(out, "\ndata:\n"); !ok || strings.Contains(head, "site.example") {
		t.Errorf("a hostname stands before data:\n%s", out)
	}

	if _, cm := rendered(t, &Document{Version: Version, Revision: 1, Since: testSince}, ""); cm.Data[Key] != goldenEmpty {
		t.Errorf("a record without a route is rendered as %q", cm.Data)
	}
}

// ADR 0026 decision 2: a record is written at the version it was read at, so
// two machines cannot overwrite each other.
func TestRenderConfigMapCarriesTheResourceVersionItWasReadAt(t *testing.T) {
	none, _ := rendered(t, testDocument(), "")
	if strings.Contains(none, "resourceVersion") {
		t.Errorf("read at no resourceVersion, the record carries one:\n%s", none)
	}
	at, cm := rendered(t, testDocument(), "41")
	if want := strings.Replace(none, "  namespace: farcast-system\n", "  namespace: farcast-system\n  resourceVersion: \"41\"\n", 1); at != want {
		t.Errorf("read at 41, the record renders\n%s\nwant\n%s", at, want)
	}
	if cm.Metadata["resourceVersion"] != "41" {
		t.Errorf("metadata.resourceVersion decodes as %#v; want the string \"41\"", cm.Metadata["resourceVersion"])
	}
	for _, rv := range []string{`4"1`, `4\1`, "4\n1", "4é1", "4\x001", "4 1"} {
		if out, err := RenderConfigMap(testDocument(), rv); err == nil || out != nil {
			t.Errorf("resourceVersion %q rendered\n%s\nwant it refused", rv, out)
		}
	}
}

func TestRenderConfigMapRefuses(t *testing.T) {
	d := testDocument()
	d.Routes[0].Hostname = d.Routes[1].Hostname
	if out, err := RenderConfigMap(d, "41"); err == nil || out != nil {
		t.Errorf("a record with one hostname twice is rendered:\n%s", out)
	}
	// Parse reads the empty record, and this must not write it over one in use.
	if out, err := RenderConfigMap(&Document{Version: Version}, "41"); err == nil || out != nil {
		t.Errorf("the empty record is rendered:\n%s", out)
	}
}

// The empty record is created as JSON, and is the object that RenderConfigMap
// writes later.
func TestEmptyConfigMap(t *testing.T) {
	raw, err := EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	var made configMap
	if err := json.Unmarshal(raw, &made); err != nil {
		t.Fatalf("%v in\n%s", err, raw)
	}
	d, err := Parse([]byte(made.Data[Key]))
	if err != nil || d.EverPublished() {
		t.Errorf("the record in it is %+v, %v", d, err)
	}
	_, later := rendered(t, testDocument(), "")
	later.Data = made.Data
	if len(made.Data) != 1 || !reflect.DeepEqual(made, later) {
		t.Errorf("it is\n%+v\nand farcast writes\n%+v", made, later)
	}
}
