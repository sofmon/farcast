//go:build unix

package cli

import (
	"context"
	"fmt"
	"io/fs"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// Merged saves at release: two commands that do not look at the status, as a scheduled
// 'kernel confirm' does not, write the record while one release runs, one
// while its question waits and one while the cluster is deleted, moving the
// same field each time. The release's second save is merged against what its
// first one wrote, so its cloud_deleted mark is saved before this machine's
// keys are erased, and the release finishes.
func TestReleaseMarksARecordThatChangedTwice(t *testing.T) {
	r := newM3b13bRig(t, config.RouteCertificate, config.RouteCertificate)
	setInteractive(t, true)
	rel := r.run(output.ModeHuman, "atlas\n")
	asked := rel.answers.at
	rel.answers.at = func() {
		asked()
		r.edit(func(m *config.InstanceMetadata) { m.Version = "v-one" })
	}
	open, deleted := r.opener(), false
	c := &releaseCommand{openProvider: func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		p, err := open(meta, src)
		if err != nil {
			return nil, err
		}
		return deleteHook{p.(m3b13bProvider), func() {
			deleted = true
			r.edit(func(m *config.InstanceMetadata) { m.Version = "v-two" })
		}}, nil
	}}
	if err := c.Run(t.Context(), rel.env, []string{"atlas"}); err != nil {
		t.Fatalf("release: %s", m3b9dSaid(err))
	}
	if !rel.asked || !deleted {
		t.Fatal("one of the two writes was not made")
	}
	if marks := r.erasesSeen(); len(marks) != 1 || !marks[0] {
		t.Errorf("the keys were erased %d times, the record marked cloud_deleted before: %v; want once, marked", len(marks), marks)
	}
	if exists, _ := r.dir.InstanceExists("atlas"); exists {
		t.Error("instances/atlas/ is still there")
	}
}

// deleteHook is a rig's provider that runs before as the cluster is deleted.
type deleteHook struct {
	m3b13bProvider
	before func()
}

func (p deleteHook) DeleteCluster(ctx context.Context, ref planck.ClusterRef) error {
	p.before()
	return p.m3b13bProvider.DeleteCluster(ctx, ref)
}

// A record that two commands moved is told of as that, and not as a file
// system's refusal.
func TestLocalWordsOfAConflict(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("instances/atlas/metadata.yaml: %w", config.ErrMetadataConflict): "another farcast command changed the record at the same time",
		fs.ErrPermission: "permission denied",
		fs.ErrInvalid:    "the file system refused it",
	} {
		if got := localWords(err); got != want {
			t.Errorf("localWords = %q; want %q", got, want)
		}
	}
}
