package cli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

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

// createKernelRecords makes each record that is missing, and reports whether the
// route record was one of them.
func createKernelRecords(ctx context.Context, cl clusterApplier) (madeRoutes bool, err error) {
	records, err := kernelRecords()
	if err != nil {
		return false, err
	}
	for _, r := range records {
		made, err := cl.CreateMissingConfigMap(ctx, r.doc)
		if err != nil {
			return madeRoutes, fmt.Errorf("create the empty record %s/%s: %w", routes.Namespace, r.name, err)
		}
		madeRoutes = madeRoutes || made && r.name == routes.ConfigMapName
	}
	return madeRoutes, nil
}

const (
	msgRoutesRemade = "Warning: the record of what is public on instance %q was gone, and this command has just made an empty one. TechnoCore has seen that something was public. " +
		"So somebody deleted it, nobody can say what was public, and visitors cannot come in. 'farcast publish rm %s --everything' clears the rest away. Then open your sites again\n"
	msgRoutesRemadeUnsure = "Warning: instance %q had no record of what is public, and this command has just made an empty one. TechnoCore's checkpoint could not be read (%s), " +
		"so nobody can say whether something was public before. 'farcast publish check %s' looks again\n"
)

// sayRoutesRemade tells an instance that never published from one whose route
// record somebody deleted. The new empty record is the same for both, and
// TechnoCore alone knows better. hadKernel says that one was deployed already: on
// a new instance a checkpoint that could not be read is nothing to warn of.
func sayRoutesRemade(ctx context.Context, env *Env, cl configMapReader, name string, hadKernel bool, now time.Time) {
	guard, err := readGuard(ctx, cl, now)
	if !hadKernel {
		err = nil
	}
	if guard.sawPublic() {
		fprintf(env.Err, msgRoutesRemade, name, name)
	} else if err = cmp.Or(err, guard.unread); err != nil {
		fprintf(env.Err, msgRoutesRemadeUnsure, name, terminalText(err.Error()), name)
	}
}
