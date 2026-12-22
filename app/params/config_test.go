package params_test

import (
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/osmosis-labs/osmosis/v33/app/params"
)

// Non-ASCII tokenfactory denoms in the mainnet bank supply, created under the cosmos-sdk fork.
const (
	// "btс" ends with a Cyrillic small letter es (U+0441).
	mainnetCyrillicDenom = "factory/osmo1q77cw0mmlluxu0wr29fcdd0tdnh78gzhkvhe4n6ulal9qvrtu43qtd0nh8/bt\u0441"
	// "bóbr" has a Latin small letter o with acute (U+00F3).
	mainnetAccentDenom = "factory/osmo1q77cw0mmlluxu0wr29fcdd0tdnh78gzhkvhe4n6ulal9qvrtu43qtd0nh8/b\u00f3br"
)

// forkMatchDenom is the denom check of the osmosis-labs cosmos-sdk fork (types.MatchDenom), copied
// to check that the regex accepts everything the fork accepted.
func forkMatchDenom(s string) bool {
	if len(s) < 3 || len(s) > 128 {
		return false
	}
	if !unicode.IsLetter(rune(s[0])) {
		return false
	}
	for _, r := range s[1:] {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '/' || r == ':' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func TestMainnetUnicodeDenoms(t *testing.T) {
	for _, denom := range []string{mainnetCyrillicDenom, mainnetAccentDenom} {
		require.NoError(t, sdk.ValidateDenom(denom), denom)

		// sdk.NewCoin panics on an invalid denom; the bank TotalSupply query builds coins with it.
		coin := sdk.NewCoin(denom, math.NewInt(42))
		require.NoError(t, coin.Validate())
		require.NoError(t, sdk.NewCoins(coin, sdk.NewInt64Coin(params.BaseCoinUnit, 1)).Validate())

		parsed, err := sdk.ParseCoinNormalized("42" + denom)
		require.NoError(t, err)
		require.Equal(t, coin, parsed)

		parsedWithSpace, err := sdk.ParseCoinNormalized("42 " + denom)
		require.NoError(t, err)
		require.Equal(t, coin, parsedWithSpace)

		decCoin, err := sdk.ParseDecCoin("1.5" + denom)
		require.NoError(t, err)
		require.Equal(t, sdk.NewDecCoinFromDec(denom, math.LegacyMustNewDecFromStr("1.5")), decCoin)

		coins, err := sdk.ParseCoinsNormalized("1uosmo,42" + denom)
		require.NoError(t, err)
		require.Equal(t, math.NewInt(42), coins.AmountOf(denom))
	}
}

func TestValidDenoms(t *testing.T) {
	for _, denom := range []string{
		params.BaseCoinUnit,
		params.HumanCoinUnit,
		"ibc/27394FB092D2ECCD56123C74F36E4C1F926001CEADA9CA97EA622B25F41E5EB2",
		"factory/osmo1q77cw0mmlluxu0wr29fcdd0tdnh78gzhkvhe4n6ulal9qvrtu43qtd0nh8/alloyed/allBTC",
		"gamm/pool/1",
		"cl/pool/1094",
		"cl/pool/1094/position/1",
		"weth-wei",
		"a:b.c_d-e",
		"abc",
		"a" + strings.Repeat("b", 127),
		// Three bytes: an ASCII letter and a two-byte letter or digit, accepted by the fork.
		"b\u00f3",
		"a\u0663", // ARABIC-INDIC DIGIT THREE
		"a\u0441\u0441",
	} {
		require.NoError(t, sdk.ValidateDenom(denom), denom)
		require.True(t, forkMatchDenom(denom), denom)
	}
}

func TestInvalidDenoms(t *testing.T) {
	for _, denom := range []string{
		"",
		"a",
		"ab",
		"a/",
		"a" + strings.Repeat("b", 128),
		"1abc",
		"/abc",
		"abc def",
		"abc\tdef",
		" abc",
		"abc ",
		"abc!",
		"abc@def",
		"abc#",
		"abc,def",
		"abc+def",
		"abc$",
		"\u00f3bc",     // non-ASCII first letter
		"\u0441bc",     // non-ASCII first letter
		"a\u00b2c",     // superscript two is a number, not a decimal digit
		"a\u2028c",     // line separator
		"a\U0001F600c", // emoji
		"a\u00a0c",     // no-break space
		"a\u0301",      // combining mark: two bytes, not a letter
	} {
		require.Error(t, sdk.ValidateDenom(denom), "%q", denom)
		require.False(t, forkMatchDenom(denom), "%q", denom)
		require.Panics(t, func() { sdk.NewCoin(denom, math.OneInt()) }, "%q", denom)
	}
}

func TestInvalidCoinStrings(t *testing.T) {
	for _, coinStr := range []string{
		"",
		"uosmo",
		"10",
		"10 ",
		"-10uosmo",
		"10uosmo!",
		"10 abc def",
		"1.2.3uosmo",
		"10\u00f3bc",
		"10" + strings.Repeat("a", 129),
	} {
		_, err := sdk.ParseCoinNormalized(coinStr)
		require.Error(t, err, "%q", coinStr)
		_, err = sdk.ParseDecCoin(coinStr)
		require.Error(t, err, "%q", coinStr)
	}
}

// TestRegexAcceptsEveryForkDenom checks that every denom the fork accepted is still valid, for
// short denoms over a set of runes covering ASCII, letters and digits of each UTF-8 length, and
// runes the fork rejected.
func TestRegexAcceptsEveryForkDenom(t *testing.T) {
	runes := []rune{
		'a', 'Z', '0', '9', '/', ':', '.', '_', '-', ' ', '!', ',',
		'\u00f3', '\u00aa', '\u00b5', '\u00b2', '\u00a0', '\u0441', '\u0663', '\u0301',
		'\u4e2d', '\uff10', '\u2028', '\U00010400', '\U0001D7CE', '\U0001F600',
	}
	checked := 0
	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		if prefix != "" {
			want := forkMatchDenom(prefix)
			got := sdk.ValidateDenom(prefix) == nil
			if want {
				require.True(t, got, "fork accepts %q", prefix)
			} else if len(prefix) <= 128 {
				require.False(t, got, "fork rejects %q", prefix)
			}
			checked++
		}
		if depth == 0 {
			return
		}
		for _, r := range runes {
			walk(prefix+string(r), depth-1)
		}
	}
	walk("", 4)
	require.Greater(t, checked, 400_000)
}

func TestCoinDenomRegexIsSet(t *testing.T) {
	// app/params sets the regex at init, so every binary and test importing it validates denoms
	// with it.
	require.NoError(t, sdk.ValidateDenom(mainnetCyrillicDenom))
	sdk.SetCoinDenomRegex(sdk.DefaultCoinDenomRegex)
	t.Cleanup(func() { sdk.SetCoinDenomRegex(func() string { return params.CoinDenomRegex }) })
	require.Error(t, sdk.ValidateDenom(mainnetCyrillicDenom), "the upstream regex rejects the mainnet denom")
}
