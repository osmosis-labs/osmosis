package cmd

import (
	"bytes"
	"strings"
	"testing"
	"text/template"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	dbm "github.com/cosmos/cosmos-db"

	"github.com/cosmos/cosmos-sdk/baseapp"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
)

// renderAppToml renders the default app.toml and reads it back with viper.
func renderAppToml(t *testing.T) (string, *viper.Viper) {
	t.Helper()
	appTemplate, appConfig := initAppConfig()
	tmpl, err := template.New("app").Parse(appTemplate)
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, tmpl.Execute(&buf, appConfig))

	v := viper.New()
	v.SetConfigType("toml")
	require.NoError(t, v.ReadConfig(bytes.NewReader(buf.Bytes())))
	return buf.String(), v
}

func TestAppTomlHasIAVLFastNodeModuleWhitelist(t *testing.T) {
	rendered, v := renderAppToml(t)

	// Same line as the fork's template, in the top-level section right after iavl-disable-fastnode.
	require.Equal(t, 1, strings.Count(rendered, `iavl-fastnode-module-whitelist = ["lockup", ]`))
	require.Less(t, strings.Index(rendered, "iavl-disable-fastnode = "), strings.Index(rendered, "iavl-fastnode-module-whitelist = "))
	require.Less(t, strings.Index(rendered, "iavl-fastnode-module-whitelist = "), strings.Index(rendered, "\n["))

	require.True(t, v.IsSet(FlagIAVLFastNodeModuleWhitelist), "the key must be top level, not in a table")
	require.Equal(t, []string{"lockup"}, ParseModuleWhitelist(v))
}

func TestWithIAVLFastNodeModuleWhitelistPanicsWithoutAnchor(t *testing.T) {
	require.Panics(t, func() { withIAVLFastNodeModuleWhitelist("minimum-gas-prices = \"\"\n") })
	require.NotPanics(t, func() { withIAVLFastNodeModuleWhitelist(serverconfig.DefaultConfigTemplate) })
}

func TestParseModuleWhitelist(t *testing.T) {
	fromToml := func(value string) *viper.Viper {
		v := viper.New()
		v.SetConfigType("toml")
		require.NoError(t, v.ReadConfig(strings.NewReader(FlagIAVLFastNodeModuleWhitelist+" = "+value+"\n")))
		return v
	}
	fromFlag := func(args ...string) *viper.Viper {
		cmd := &cobra.Command{Use: "start"}
		addIAVLFastNodeModuleWhitelistFlag(cmd)
		require.NoError(t, cmd.Flags().Parse(args))
		v := viper.New()
		require.NoError(t, v.BindPFlags(cmd.Flags()))
		return v
	}

	tests := map[string]struct {
		opts *viper.Viper
		want []string
	}{
		"app.toml default":          {fromToml(`["lockup", ]`), []string{"lockup"}},
		"app.toml several modules":  {fromToml(`["lockup", "superfluid", ]`), []string{"lockup", "superfluid"}},
		"app.toml empty":            {fromToml(`[]`), []string{}},
		"flag default":              {fromFlag(), []string{"lockup"}},
		"flag set":                  {fromFlag("--" + FlagIAVLFastNodeModuleWhitelist + "=superfluid"), []string{"superfluid"}},
		"flag set to empty":         {fromFlag("--" + FlagIAVLFastNodeModuleWhitelist + "="), nil},
		"flag comma separated list": {fromFlag("--" + FlagIAVLFastNodeModuleWhitelist + "=lockup,superfluid"), []string{"lockup", "superfluid"}},
		"unset":                     {viper.New(), nil},
		"empty string slice":        {func() *viper.Viper { v := viper.New(); v.Set(FlagIAVLFastNodeModuleWhitelist, []string{}); return v }(), nil},
		"bracketed string slice": {func() *viper.Viper {
			v := viper.New()
			v.Set(FlagIAVLFastNodeModuleWhitelist, []string{"[lockup superfluid]"})
			return v
		}(), []string{"lockup", "superfluid"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, ParseModuleWhitelist(tc.opts))
		})
	}
}

func TestSetIAVLFastNodeModuleWhitelistOption(t *testing.T) {
	require.NotPanics(t, func() {
		baseapp.NewBaseApp("test", log.NewNopLogger(), dbm.NewMemDB(), nil,
			baseapp.SetIAVLDisableFastNode(false),
			SetIAVLFastNodeModuleWhitelist(DefaultIAVLFastNodeModuleWhitelist()),
		)
	})
}
