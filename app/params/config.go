package params

import (
	errorsmod "cosmossdk.io/errors"
	"github.com/cosmos/cosmos-sdk/types/address"

	"github.com/osmosis-labs/osmosis/osmomath"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

const (
	HumanCoinUnit = "osmo"
	BaseCoinUnit  = "uosmo"
	OsmoExponent  = 6

	DefaultBondDenom = BaseCoinUnit

	// Bech32PrefixAccAddr defines the Bech32 prefix of an account's address.
	Bech32PrefixAccAddr = "osmo"
)

var (
	// Bech32PrefixAccPub defines the Bech32 prefix of an account's public key.
	Bech32PrefixAccPub = Bech32PrefixAccAddr + "pub"
	// Bech32PrefixValAddr defines the Bech32 prefix of a validator's operator address.
	Bech32PrefixValAddr = Bech32PrefixAccAddr + "valoper"
	// Bech32PrefixValPub defines the Bech32 prefix of a validator's operator public key.
	Bech32PrefixValPub = Bech32PrefixAccAddr + "valoperpub"
	// Bech32PrefixConsAddr defines the Bech32 prefix of a consensus node address.
	Bech32PrefixConsAddr = Bech32PrefixAccAddr + "valcons"
	// Bech32PrefixConsPub defines the Bech32 prefix of a consensus node public key.
	Bech32PrefixConsPub = Bech32PrefixAccAddr + "valconspub"
)

// CoinDenomRegex is the denom validation regex, set as the cosmos-sdk's by init.
//
// The osmosis-labs cosmos-sdk fork validated denoms with MatchDenom, which accepts Unicode letters
// and digits, where the upstream default regex `[a-zA-Z][a-zA-Z0-9/:._-]{2,127}` accepts only ASCII.
// Mainnet has tokenfactory denoms with non-ASCII subdenoms (such as a Cyrillic "с" or "ó"), which
// the upstream regex rejects, so the fork's rules are kept:
//
//   - the first character is an ASCII letter: MatchDenom checks the first byte, and a multi-byte
//     first character always failed its check of the following runes;
//   - the other characters are Unicode letters (\p{L}, unicode.IsLetter), decimal digits
//     (\p{Nd}, unicode.IsDigit) or one of '/', ':', '.', '_', '-';
//   - MatchDenom bounds the length to 3-128 bytes. A regex counts characters, so the denom has 3 to
//     128 characters, or exactly 2 when the second is not ASCII (3 bytes or more). Every denom the
//     fork accepted is accepted; a denom of more than 128 bytes but at most 128 characters is now
//     accepted too.
const CoinDenomRegex = `[a-zA-Z](?:[\p{L}\p{Nd}/:._-]{2,127}|[^\P{L}\x00-\x7F]|[^\P{Nd}\x00-\x7F])`

func init() {
	SetAddressPrefixes()
	sdk.SetCoinDenomRegex(func() string { return CoinDenomRegex })
	RegisterDenoms()
}

// RegisterDenoms registers token denoms.
func RegisterDenoms() {
	err := sdk.RegisterDenom(HumanCoinUnit, osmomath.OneDec())
	if err != nil {
		panic(err)
	}
	err = sdk.RegisterDenom(BaseCoinUnit, osmomath.NewDecWithPrec(1, OsmoExponent))
	if err != nil {
		panic(err)
	}
}

// SetAddressPrefixes builds the Config with Bech32 addressPrefix and publKeyPrefix for accounts, validators, and consensus nodes and verifies that addreeses have correct format.
func SetAddressPrefixes() {
	config := sdk.GetConfig()
	config.SetBech32PrefixForAccount(Bech32PrefixAccAddr, Bech32PrefixAccPub)
	config.SetBech32PrefixForValidator(Bech32PrefixValAddr, Bech32PrefixValPub)
	config.SetBech32PrefixForConsensusNode(Bech32PrefixConsAddr, Bech32PrefixConsPub)

	// This is copied from the cosmos sdk v0.43.0-beta1
	// source: https://github.com/cosmos/cosmos-sdk/blob/v0.43.0-beta1/types/address.go#L141
	config.SetAddressVerifier(func(bytes []byte) error {
		if len(bytes) == 0 {
			return errorsmod.Wrap(sdkerrors.ErrUnknownAddress, "addresses cannot be empty")
		}

		if len(bytes) > address.MaxAddrLen {
			return errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "address max length is %d, got %d, %x", address.MaxAddrLen, len(bytes), bytes)
		}

		// TODO: Do we want to allow addresses of lengths other than 20 and 32 bytes?
		if len(bytes) != 20 && len(bytes) != 32 {
			return errorsmod.Wrapf(sdkerrors.ErrUnknownAddress, "address length must be 20 or 32 bytes, got %d, %x", len(bytes), bytes)
		}

		return nil
	})
}
