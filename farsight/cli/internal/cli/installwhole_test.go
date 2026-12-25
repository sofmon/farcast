package cli

import (
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// wholeRecord is a record that lacks no part.
func wholeRecord() *config.InstanceMetadata {
	at := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	return &config.InstanceMetadata{
		Name: "atlas", Status: config.InstanceRunning, Endpoint: "https://cluster.test",
		FatLineDeployed: true, Carrier: &config.Carrier{Endpoint: "203.0.113.10:443"},
		Registry:  &config.Registry{Prefix: "registry.test/p/farcast-atlas"},
		Reader:    &config.Reader{GrantedAt: at, Scope: readerScopeMetered, Repository: "registry.test/p/farcast-atlas", Bucket: "farcast-b"},
		Kernel:    &config.Kernel{Deployed: true, Applied: true},
		Storage:   &config.Storage{Bucket: "farcast-b", CreatedAt: at},
		Keyholder: &config.Keyholder{Deployed: true, Applied: true},
	}
}

func TestMissingParts(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*config.InstanceMetadata)
		want   []string
	}{
		"whole":                             {func(*config.InstanceMetadata) {}, []string{}},
		"nothing but a name":                {func(m *config.InstanceMetadata) { *m = config.InstanceMetadata{Name: "atlas"} }, wholeParts},
		"a cluster that did not answer":     {func(m *config.InstanceMetadata) { m.Status = config.InstanceUnreachable }, []string{}},
		"a create under way":                {func(m *config.InstanceMetadata) { m.Status, m.Endpoint = config.InstanceProvisioning, "" }, []string{floorCluster}},
		"a failed create":                   {func(m *config.InstanceMetadata) { m.Status = config.InstanceError }, []string{floorCluster}},
		"running with no endpoint":          {func(m *config.InstanceMetadata) { m.Endpoint = "" }, []string{floorCluster}},
		"no address yet":                    {func(m *config.InstanceMetadata) { m.Carrier.Endpoint = "" }, []string{floorCarrier}},
		"no FatLine":                        {func(m *config.InstanceMetadata) { m.FatLineDeployed, m.Carrier = false, nil }, []string{floorCarrier, floorFatLine}},
		"no reader":                         {func(m *config.InstanceMetadata) { m.Reader = nil }, []string{partReader}},
		"a reader never verified":           {func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} }, []string{partReader}},
		"a reader of an older scope":        {func(m *config.InstanceMetadata) { m.Reader.Scope = "cluster" }, []string{partReader}},
		"a reader not on the registry":      {func(m *config.InstanceMetadata) { m.Reader.Repository = "" }, []string{partReader}},
		"a reader not on the bucket":        {func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }, []string{partReader}},
		"a reader on no registry there":     {func(m *config.InstanceMetadata) { m.Registry, m.Reader.Repository = nil, "" }, []string{}},
		"a kernel tried and not applied":    {func(m *config.InstanceMetadata) { m.Kernel.Applied = false }, []string{floorTechnoCore}},
		"a keyholder tried and not applied": {func(m *config.InstanceMetadata) { m.Keyholder.Applied = false }, []string{floorKeyholder}},
		"a bucket only named": {func(m *config.InstanceMetadata) {
			m.Storage.CreatedAt, m.Keyholder, m.Reader.Bucket = time.Time{}, nil, ""
		}, []string{floorKeyholder}},
		"a keyholder never unsealed": {func(m *config.InstanceMetadata) { m.Keyholder.Generation = 0 }, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			m := wholeRecord()
			tc.change(m)
			got := missingParts(m)
			if !slices.Equal(got, tc.want) {
				t.Errorf("missing %q, want %q", got, tc.want)
			}
			for _, part := range wholeParts {
				if partMissing(m, part) != slices.Contains(tc.want, part) {
					t.Errorf("partMissing(%q) differs from the list", part)
				}
			}
		})
	}
}
