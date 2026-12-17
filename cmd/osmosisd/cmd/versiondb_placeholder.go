//go:build !versiondb

package cmd

import (
	"github.com/spf13/cobra"

	osmosis "github.com/osmosis-labs/osmosis/v32/app"
)

// addVersionDBCommands is a no-op in binaries built without versiondb.
func addVersionDBCommands(_ *cobra.Command, _ *osmosis.OsmosisApp) {}
