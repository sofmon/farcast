package planck

import (
	"context"
	"errors"
)

// ClusterReader is an optional capability (the install wizard's design, 5.6
// and 11, W4): one read that says what CreateCluster would do with the
// cluster it finds under a spec's name. Callers type-assert it on a
// Provider, as they assert RegistryProvider. A plan reads it as the
// instance's reader, before anything is asked of the operator, so that a
// cluster a create would refuse is met in the plan and not after the yes.
//
// The cloud can change between the read and the create, so CreateCluster
// still reads and decides for itself.
type ClusterReader interface {
	// ReadCluster looks the cluster up under spec's name, in spec's
	// location or the provider's default, once, and changes nothing. It
	// refuses, before anything is sent, a spec that CreateCluster refuses,
	// in CreateCluster's words. A cluster that does not exist is a finding,
	// ClusterAbsent, and not an error. A cloud that refuses the credential
	// the read is an error that wraps ErrReadForbidden or
	// ErrReadUnauthorized.
	ReadCluster(ctx context.Context, spec ClusterSpec) (ClusterFinding, error)
}

// ClusterFinding is what ReadCluster found. Its zero value is no finding,
// which ReadCluster returns only beside an error.
type ClusterFinding struct {
	State ClusterState
	// Why says, for ClusterStopping, ClusterFailed, ClusterOther,
	// ClusterForeign and ClusterUnknown, what stands in the way. It is a clause about the
	// cluster, as "it is being deleted", in the provider adapter's own fixed
	// words: it quotes nothing the cloud sent, so it names no account. It is
	// empty for the other states.
	Why string
}

// ClusterState is what CreateCluster would do with the cluster found under a
// spec's name.
type ClusterState string

const (
	// ClusterAbsent is no cluster under the name: a create makes one.
	ClusterAbsent ClusterState = "absent"
	// ClusterAdoptable is a cluster that runs as asked, with system logs
	// only and the asked node account: a create returns it and makes none.
	ClusterAdoptable ClusterState = "adoptable"
	// ClusterStarting is a cluster the cloud is still making or changing: a
	// create waits until it runs, and only then checks that it is as asked.
	ClusterStarting ClusterState = "starting"
	// ClusterStopping is a cluster the cloud is deleting. A create waits,
	// and it makes no new one once this one is gone.
	ClusterStopping ClusterState = "stopping"
	// ClusterFailed is a cluster in an error state: a create refuses it.
	ClusterFailed ClusterState = "failed"
	// ClusterOther is a cluster that runs as the node account asked for and
	// with other logging, which a create refuses.
	ClusterOther ClusterState = "other"
	// ClusterForeign is a cluster whose nodes run as another account than
	// asked, and that is neither being deleted nor in a state the adapter
	// does not know: a create refuses it, or, while it is still being made or
	// changed, waits for it and then refuses it. Each
	// install asks for a node account of its own, so this one is another
	// install's, or nobody's of FarCast, and must not be deleted as one's own.
	ClusterForeign ClusterState = "foreign"
	// ClusterUnknown is a cluster whose status the adapter does not know: a
	// create waits for a status it does know.
	ClusterUnknown ClusterState = "unknown"
)

// ErrClusterForeign is CreateCluster's refusal of a cluster under the spec's
// name that is a ClusterForeign one, and what ended its wait for one that was
// there before it. It is matched with errors.Is and adds no words of its own.
var ErrClusterForeign = errors.New("planck: the cluster of that name is not this spec's")

// The cloud's two refusals of ReadCluster's credential. Each is matched with
// errors.Is and adds no words of its own to the error that wraps it.
var (
	// ErrReadForbidden is a credential the cloud knows and does not let read
	// the cluster, such as one whose role is not granted, or not yet in
	// effect.
	ErrReadForbidden = errors.New("planck: the credential may not read the cluster")
	// ErrReadUnauthorized is a credential the cloud did not accept. A token
	// source that gives no token can read as this too, since the GKE
	// client's transport reports both as one code, so a caller that must
	// tell the two apart asks its source for a token first.
	ErrReadUnauthorized = errors.New("planck: the cloud did not accept the credential")
)
