package firstrun

import "github.com/nwylynko/clubhouse-cli/starter"

// PublishedBoxImage mirrors the toolchain box/Dockerfile.ci installs.
var PublishedBoxImage = starter.Set{"node": true, "npm": true}

func ToolchainFor(p Plan) starter.Toolchain {
	switch {
	case p.BoxTarget != "":
		return PublishedBoxImage
	case p.Box:
		return starter.Everything{}
	case p.Toolchain != nil:
		return p.Toolchain
	}
	return starter.Local{}
}
