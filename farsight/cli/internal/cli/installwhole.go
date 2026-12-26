package cli

import (
	"slices"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// wholeParts are the parts of a whole FarCast, in the order the documents
// name them. All but the reader, which costs nothing, take the words of the
// floor, whose costs they are. Shrike has no word of its own: it runs in
// FatLine's Pod. The image registry has none either: every part that pushes
// ensures it.
var wholeParts = []string{floorCluster, floorCarrier, floorFatLine, partReader, floorTechnoCore, floorKeyholder}

// missingParts are the parts of a whole FarCast that meta does not show up,
// in wholeParts' order, and empty for a whole one. It reads the record and
// nothing else, so what a plan, a run and 'instances' say never differs. A
// part whose apply failed is missing, unlike in floorNow, which counts what
// may be billing.
func missingParts(meta *config.InstanceMetadata) []string {
	up := map[string]bool{
		floorCluster:    (meta.Status == config.InstanceRunning || meta.Status == config.InstanceUnreachable) && meta.Endpoint != "",
		floorCarrier:    meta.Carrier != nil && meta.Carrier.Endpoint != "",
		floorFatLine:    meta.FatLineDeployed,
		partReader:      readerWhole(meta),
		floorTechnoCore: meta.Kernel != nil && meta.Kernel.Applied,
		// Not that it is unsealed: a replica that restarts is sealed again,
		// and the record cannot say that it still is open.
		floorKeyholder: storage.BucketCreated(meta) && meta.Keyholder != nil && meta.Keyholder.Applied,
	}
	missing := []string{}
	for _, part := range wholeParts {
		if !up[part] {
			missing = append(missing, part)
		}
	}
	return missing
}

// partMissing reports whether part is among meta's missingParts.
func partMissing(meta *config.InstanceMetadata, part string) bool {
	return slices.Contains(missingParts(meta), part)
}

// readerWhole reports whether meta shows its reader verified, and granted
// each of the registry and the created bucket that meta names. A resource
// meta does not name yet is none the reader lacks.
func readerWhole(meta *config.InstanceMetadata) bool {
	if meta.Reader == nil || meta.Reader.GrantedAt.IsZero() || meta.Reader.Scope != readerScopeMetered {
		return false
	}
	if recorded, granted, _ := readerTarget(meta, resourceRepository); recorded != granted {
		return false
	}
	recorded, granted, _ := readerTarget(meta, resourceBucket)
	return !storage.BucketCreated(meta) || recorded == granted
}
