package cli

import (
	"fmt"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/planck/translate"
)

// liveWorkload is a running application in the form that farcast renders one
// from, without a door and with the number of copies left out. at is
// <namespace>/<application>.
//
// Nobody but the application's own Deployment knows its image and its origin: it
// may have been deployed from another machine. A container that farcast did not
// write there is refused: rendering the application again would leave it where
// it is, inside the Pod that visitors reach. What else somebody has changed in
// the Deployment is not looked at.
func liveWorkload(namespace, app string, st cluster.DeploymentState) (translate.Workload, error) {
	at := namespace + "/" + app
	refuse := func(what string) (translate.Workload, error) {
		return translate.Workload{}, fmt.Errorf("%s %s. Deploy it with 'farcast run', and run this command again", at, what)
	}
	switch {
	case !st.Present:
		return refuse("is not deployed on this instance")
	case st.Images[app] == "":
		return refuse("has no container of its own name, so farcast did not deploy it")
	case !routes.ValidOrigin(st.Origin):
		return refuse("does not say which repository it came from")
	case st.PartOf == "":
		return refuse("does not say which deployment it belongs to")
	}
	for container := range st.Images {
		if container != app && container != translate.DoorContainer {
			return refuse("has a container that farcast does not know beside it")
		}
	}
	if len(st.InitContainers) > 0 {
		return refuse("has a container that farcast does not know and that starts before it")
	}
	size := st.Requests[app]
	if size.CPUMilli <= 0 || size.MemMiB <= 0 {
		return refuse("does not say how much processor and memory it asks for")
	}
	return translate.Workload{
		Namespace: namespace, Deployment: st.PartOf, App: app, Image: st.Images[app], Origin: st.Origin,
		CPUMilli: int(size.CPUMilli), MemMiB: int(size.MemMiB),
	}, nil
}

// stopped reports an application with no copy, and with none wanted.
func stoppedApplication(st cluster.DeploymentState) bool {
	return st.Replicas != nil && *st.Replicas == 0
}
