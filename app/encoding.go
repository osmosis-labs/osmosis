package app

import (
	"github.com/osmosis-labs/osmosis/v33/app/keepers"
	"github.com/osmosis-labs/osmosis/v33/app/params"
	superfluidtypes "github.com/osmosis-labs/osmosis/v33/x/superfluid/types"

	"github.com/cosmos/cosmos-sdk/std"
)

var encodingConfig params.EncodingConfig = MakeEncodingConfig()

func GetEncodingConfig() params.EncodingConfig {
	return encodingConfig
}

// MakeEncodingConfig creates an EncodingConfig.
func MakeEncodingConfig() params.EncodingConfig {
	encodingConfig := params.MakeEncodingConfig()
	std.RegisterLegacyAminoCodec(encodingConfig.Amino)
	std.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	keepers.AppModuleBasics.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	// x/superfluid was removed in v34 and has no module basic, but historical x/gov proposals still
	// hold its gov v1beta1 Content types, so they stay registered (decode-only).
	superfluidtypes.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	return encodingConfig
}
