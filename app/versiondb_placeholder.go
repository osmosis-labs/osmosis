//go:build !versiondb

package app

import (
	"errors"

	storetypes "cosmossdk.io/store/types"
)

func (app *OsmosisApp) openVersionDB(_ string) (versionDBStore, storetypes.ABCIListener, error) {
	return nil, nil, errors.New("versiondb is enabled in app.toml but this binary was built without the versiondb build tag")
}
