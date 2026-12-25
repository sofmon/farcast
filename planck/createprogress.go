package planck

import "time"

// CreateProgress is one thing a CreateCluster under way tells its caller
// (ClusterSpec.Progress). It holds farcast's own words and counts, and
// nothing the cloud said.
type CreateProgress struct {
	Step CreateStep
	// Polls is, for CreateWaiting, how many times the cluster has been read
	// and was not ready, this one counted, and RetryIn how long until the
	// next read. Both are zero for CreateAsked.
	Polls   int
	RetryIn time.Duration
}

// CreateStep is which of a create's two parts a CreateProgress is about.
type CreateStep string

const (
	// CreateAsked is the cloud having taken the request to create the
	// cluster. A cluster found under the name is waited for and not asked
	// for, so it has none.
	CreateAsked CreateStep = "asked"
	// CreateWaiting is a cluster read back and not ready yet, said before
	// the wait for the next read. The read that ends the wait says nothing:
	// CreateCluster returns.
	CreateWaiting CreateStep = "waiting"
)
