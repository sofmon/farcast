package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// kernelRecord is one of the two documents that the operator's machine writes
// and TechnoCore only reads: the provider's confirmed figures, and what is
// public.
type kernelRecord struct {
	name string
	doc  []byte
}

// kernelRecords are both, empty, as 'kernel deploy' creates them where the
// instance has none (the operator's decision of 2026-12-25). TechnoCore may make
// a ConfigMap of any name, because Kubernetes cannot pin that right to one. So
// they are there before it gets the right, and it can never write a figure or a
// route of its own. They are created and never applied: an apply would empty a
// record that is in use.
func kernelRecords() ([]kernelRecord, error) {
	published, err := routes.EmptyConfigMap()
	if err != nil {
		return nil, fmt.Errorf("render the empty route record: %w", err)
	}
	confirmed, err := kernel.EmptyConfigMap()
	if err != nil {
		return nil, fmt.Errorf("render the empty document of confirmed figures: %w", err)
	}
	return []kernelRecord{{routes.ConfigMapName, published}, {kernel.DefaultConfirmationsName, confirmed}}, nil
}

// kernelRecordFacts are their writes in a plan. Whether the instance has one
// already is not read: the reader may not read the confirmed figures.
func kernelRecordFacts() ([]plan.Fact, error) {
	records, err := kernelRecords()
	if err != nil {
		return nil, err
	}
	var facts []plan.Fact
	for _, r := range records {
		facts = append(facts, r.fact())
	}
	return facts, nil
}

// fact is the write of an empty record that is made only when it is missing.
func (r kernelRecord) fact() plan.WriteFact {
	sum := sha256.Sum256(r.doc)
	return plan.WriteFact{
		Type: plan.TypeWrite, API: "v1", Kind: "ConfigMap", Namespace: routes.Namespace, Name: r.name,
		Method: plan.WriteCreateMissing, SHA256: hex.EncodeToString(sum[:]),
	}
}

// createKernelRecords makes each record that is missing.
func createKernelRecords(ctx context.Context, cl clusterApplier) error {
	records, err := kernelRecords()
	if err != nil {
		return err
	}
	for _, r := range records {
		if err := cl.CreateMissingConfigMap(ctx, r.doc); err != nil {
			return fmt.Errorf("create the empty record %s/%s: %w", routes.Namespace, r.name, err)
		}
	}
	return nil
}
