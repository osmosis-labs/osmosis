package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cast"
	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/baseapp"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
)

// The IAVL fast node module whitelist used to be wired up by the osmosis-labs cosmos-sdk fork
// (server.FlagIAVLFastNodeModuleWhitelist, server.ParseModuleWhitelist and
// baseapp.SetIAVLFastNodeModuleWhitelist). The whitelist itself is implemented by the
// osmosis-labs store fork, which Osmosis still uses, so only the wiring moved here. The flag name,
// app.toml key, default and parsing are unchanged, so existing app.toml files and start scripts
// keep working as before.

// FlagIAVLFastNodeModuleWhitelist is the start flag and app.toml key of the modules whose IAVL
// stores use fast nodes.
const FlagIAVLFastNodeModuleWhitelist = "iavl-fastnode-module-whitelist"

// DefaultIAVLFastNodeModuleWhitelist returns the modules that use fast nodes by default.
func DefaultIAVLFastNodeModuleWhitelist() []string {
	return []string{"lockup"}
}

// iavlFastNodeAnchor is the line of the cosmos-sdk app.toml template that the whitelist follows,
// as it did in the fork's template.
const iavlFastNodeAnchor = "iavl-disable-fastnode = {{ .BaseConfig.IAVLDisableFastNode }}\n"

const iavlFastNodeModuleWhitelistTemplate = `
# IAVLFastNodeModuleWhitelist defines the whitelist of modules that will use fast nodes.
# If this is empty and IAVLDisableFastNode is false, all modules will use fast nodes.
# If this is empty and IAVLDisableFastNode is true, no modules will use fast nodes.
# If this is populated but IAVLDisableFastNode is true, no modules will use fast nodes.
# If this is populated and IAVLDisableFastNode is false, only modules in the whitelist will use fast nodes.
#
# Example:
# ["lockup", "superfluid"]
iavl-fastnode-module-whitelist = [{{ range .IAVLFastNodeModuleWhitelist }}{{ printf "%q, " . }}{{end}}]
`

// withIAVLFastNodeModuleWhitelist adds the whitelist to the cosmos-sdk app.toml template, right
// after iavl-disable-fastnode. It must be in the top-level section of app.toml, before any table,
// so it cannot simply be appended.
func withIAVLFastNodeModuleWhitelist(sdkTemplate string) string {
	if strings.Count(sdkTemplate, iavlFastNodeAnchor) != 1 {
		panic(fmt.Sprintf("app.toml template: expected exactly one %q line", strings.TrimSpace(iavlFastNodeAnchor)))
	}
	return strings.Replace(sdkTemplate, iavlFastNodeAnchor, iavlFastNodeAnchor+iavlFastNodeModuleWhitelistTemplate, 1)
}

// addIAVLFastNodeModuleWhitelistFlag registers the whitelist start flag. When app.toml does not set
// the whitelist, the flag default applies.
func addIAVLFastNodeModuleWhitelistFlag(startCmd *cobra.Command) {
	startCmd.Flags().StringArray(FlagIAVLFastNodeModuleWhitelist, DefaultIAVLFastNodeModuleWhitelist(), "Comma separated list of modules to enable fast node for")
}

// ParseModuleWhitelist reads the whitelist from the app options, as the fork did:
//
//   - a value from the start flag (or its default) is a []string whose first element holds the
//     whole list: surrounding brackets are trimmed and it is split on spaces and commas;
//   - a value from app.toml is a list, read in full.
func ParseModuleWhitelist(appOpts servertypes.AppOptions) []string {
	var whitelist []string
	if wl, ok := appOpts.Get(FlagIAVLFastNodeModuleWhitelist).([]string); ok {
		// The fork read wl[0] unconditionally; an empty slice now means an empty whitelist
		// instead of a panic.
		if len(wl) == 0 {
			return whitelist
		}
		trimmed := strings.Trim(wl[0], "[]")
		if trimmed != "" {
			whitelist = strings.FieldsFunc(trimmed, func(c rune) bool {
				return c == ' ' || c == ','
			})
		}
	} else {
		whitelist = cast.ToStringSlice(appOpts.Get(FlagIAVLFastNodeModuleWhitelist))
	}
	return whitelist
}

// SetIAVLFastNodeModuleWhitelist returns a BaseApp option that sets the modules whose IAVL stores
// use fast nodes. Like the fork's option, it must run before the stores are loaded.
func SetIAVLFastNodeModuleWhitelist(modules []string) func(*baseapp.BaseApp) {
	return func(bapp *baseapp.BaseApp) {
		bapp.CommitMultiStore().SetIAVLFastNodeModuleWhitelist(modules)
	}
}
