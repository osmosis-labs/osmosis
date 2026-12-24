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
	// The removed module has no module basic to register historical transactions and proposals.
	superfluidtypes.RegisterInterfaces(encodingConfig.InterfaceRegistry)
	return encodingConfig
}
