package ibcdenomalias_test

import (
	"os"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	transfertypes "github.com/cosmos/ibc-go/v8/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v8/modules/core/02-client/types"
	channeltypes "github.com/cosmos/ibc-go/v8/modules/core/04-channel/types"
	ibctesting "github.com/cosmos/ibc-go/v8/testing"
	"github.com/stretchr/testify/suite"

	"github.com/osmosis-labs/osmosis/osmomath"
	"github.com/osmosis-labs/osmosis/v32/app/apptesting"
	"github.com/osmosis-labs/osmosis/v32/app/keepers"
	"github.com/osmosis-labs/osmosis/v32/tests/osmosisibctesting"
	ibcdenomalias "github.com/osmosis-labs/osmosis/v32/x/ibc-denom-alias"
	minttypes "github.com/osmosis-labs/osmosis/v32/x/mint/types"
	txfeetypes "github.com/osmosis-labs/osmosis/v32/x/txfees/types"
)

type DenomAliasIBCTestSuite struct {
	apptesting.KeeperTestHelper

	coordinator *ibctesting.Coordinator
	chainA      *osmosisibctesting.TestChain
	chainB      *osmosisibctesting.TestChain
	path        *ibctesting.Path
}

var oldConsensusMinFee = txfeetypes.ConsensusMinFee

func TestDenomAliasIBCTestSuite(t *testing.T) {
	suite.Run(t, new(DenomAliasIBCTestSuite))
}

func (s *DenomAliasIBCTestSuite) TearDownSuite() {
	txfeetypes.ConsensusMinFee = oldConsensusMinFee
	for _, dir := range osmosisibctesting.TestingDirectories {
		_ = os.RemoveAll(dir)
	}
}

func (s *DenomAliasIBCTestSuite) SetupTest() {
	s.SkipIfWSL()
	txfeetypes.ConsensusMinFee = osmomath.ZeroDec()

	s.Setup()
	ibctesting.DefaultTestingAppInit = osmosisibctesting.SetupTestingApp
	s.coordinator = ibctesting.NewCoordinator(s.T(), 2)
	s.chainA = &osmosisibctesting.TestChain{
		TestChain: s.coordinator.GetChain(ibctesting.GetChainID(1)),
	}
	s.chainB = &osmosisibctesting.TestChain{
		TestChain: s.coordinator.GetChain(ibctesting.GetChainID(2)),
	}
	s.Require().NoError(s.chainA.MoveEpochsToTheFuture())
	s.Require().NoError(s.chainB.MoveEpochsToTheFuture())

	s.path = ibctesting.NewPath(s.chainA.TestChain, s.chainB.TestChain)
	s.path.EndpointA.ChannelConfig.PortID = ibctesting.TransferPort
	s.path.EndpointB.ChannelConfig.PortID = ibctesting.TransferPort
	s.path.EndpointA.ChannelConfig.Version = transfertypes.Version
	s.path.EndpointB.ChannelConfig.Version = transfertypes.Version
	s.coordinator.Setup(s.path)
}

func (s *DenomAliasIBCTestSuite) fundChain(chain *osmosisibctesting.TestChain, addr sdk.AccAddress, coins sdk.Coins) {
	s.T().Helper()
	ctx := chain.GetContext()
	bk := chain.GetOsmosisApp().BankKeeper
	s.Require().NoError(bk.MintCoins(ctx, minttypes.ModuleName, coins))
	s.Require().NoError(bk.SendCoinsFromModuleToAccount(ctx, minttypes.ModuleName, addr, coins))
	chain.NextBlock()
}

func (s *DenomAliasIBCTestSuite) enableAliasOnChainA() {
	appA := s.chainA.GetOsmosisApp()
	appA.DenomAliasTransferStack.SetChainID(s.chainA.ChainID)
	appA.DenomAliasICS4Wrapper.SetChainID(s.chainA.ChainID)
}

// convertChainAEscrow performs the escrow balance and total-escrow transition that the v33 upgrade
// executes on Osmosis mainnet, replacing the channel escrow's WBTC with allBTC 1:1.
func (s *DenomAliasIBCTestSuite) convertChainAEscrow() {
	appA := s.chainA.GetOsmosisApp()
	ctx := s.chainA.GetContext()
	escrow := transfertypes.GetEscrowAddress(s.path.EndpointA.ChannelConfig.PortID, s.path.EndpointA.ChannelID)

	wbtcBal := appA.BankKeeper.GetBalance(ctx, escrow, keepers.WBTCDenom)
	s.Require().True(wbtcBal.IsPositive())
	s.Require().NoError(appA.BankKeeper.SendCoinsFromAccountToModule(ctx, escrow, minttypes.ModuleName, sdk.NewCoins(wbtcBal)))
	s.Require().NoError(appA.BankKeeper.BurnCoins(ctx, minttypes.ModuleName, sdk.NewCoins(wbtcBal)))

	allBTCCoin := sdk.NewCoin(keepers.AllBTCDenom, wbtcBal.Amount)
	s.Require().NoError(appA.BankKeeper.MintCoins(ctx, minttypes.ModuleName, sdk.NewCoins(allBTCCoin)))
	s.Require().NoError(appA.BankKeeper.SendCoinsFromModuleToAccount(ctx, minttypes.ModuleName, escrow, sdk.NewCoins(allBTCCoin)))

	prev := appA.TransferKeeper.GetTotalEscrowForDenom(ctx, keepers.WBTCDenom)
	s.Require().True(wbtcBal.Amount.GTE(prev.Amount))
	appA.TransferKeeper.SetTotalEscrowForDenom(ctx, sdk.NewCoin(keepers.WBTCDenom, osmomath.ZeroInt()))
	allBTCTotal := appA.TransferKeeper.GetTotalEscrowForDenom(ctx, keepers.AllBTCDenom)
	appA.TransferKeeper.SetTotalEscrowForDenom(ctx, allBTCTotal.Add(sdk.NewCoin(keepers.AllBTCDenom, prev.Amount)))

	s.chainA.NextBlock()
}

func (s *DenomAliasIBCTestSuite) sendTransfer(
	from *osmosisibctesting.TestChain,
	ep *ibctesting.Endpoint,
	coin sdk.Coin,
	receiver string,
	timeoutHeight clienttypes.Height,
	timeoutTimestamp uint64,
) (*abci.ExecTxResult, error) {
	msg := transfertypes.NewMsgTransfer(
		ep.ChannelConfig.PortID,
		ep.ChannelID,
		coin,
		from.SenderAccount.GetAddress().String(),
		receiver,
		timeoutHeight,
		timeoutTimestamp,
		"",
	)
	return from.SendMsgsNoCheck(msg)
}

func (s *DenomAliasIBCTestSuite) relayPacket(senderEp, receiverEp *ibctesting.Endpoint, packet channeltypes.Packet) []byte {
	s.T().Helper()
	s.Require().NoError(receiverEp.UpdateClient())
	res, err := receiverEp.RecvPacketWithResult(packet)
	s.Require().NoError(err)
	ack, err := ibctesting.ParseAckFromEvents(res.GetEvents())
	s.Require().NoError(err)
	s.Require().NoError(senderEp.UpdateClient())
	s.Require().NoError(senderEp.AcknowledgePacket(packet, ack))
	return ack
}

// TestDenomAliasEndToEnd exercises the full lifecycle over a real two-chain IBC channel:
//  1. Pre-conversion outbound WBTC sends (one completed, one in-flight for timeout, one for error ack).
//  2. Escrow conversion to allBTC and activation of the denom-alias middleware.
//  3. Rejection of new outbound WBTC sends via MsgTransfer with full escrow rollback.
//  4. Returning WBTC voucher settles in allBTC (even after a rejected send).
//  5. Timeout and error-ack refunds for pre-conversion outbound WBTC packets settle in allBTC.
//  6. Non-WBTC denoms on Chain A and native WBTC on a chain with a different chain ID pass through.
func (s *DenomAliasIBCTestSuite) TestDenomAliasEndToEnd() {
	appA := s.chainA.GetOsmosisApp()
	senderA := s.chainA.SenderAccount.GetAddress()
	senderB := s.chainB.SenderAccount.GetAddress()
	escrowA := transfertypes.GetEscrowAddress(s.path.EndpointA.ChannelConfig.PortID, s.path.EndpointA.ChannelID)

	// Fund Chain A with native WBTC and allBTC, and Chain B with native WBTC (for wrong-chain-ID check).
	s.fundChain(s.chainA, senderA, sdk.NewCoins(
		sdk.NewInt64Coin(keepers.WBTCDenom, 1_000_000),
		sdk.NewInt64Coin(keepers.AllBTCDenom, 50_000),
	))
	s.fundChain(s.chainB, senderB, sdk.NewCoins(sdk.NewInt64Coin(keepers.WBTCDenom, 10_000)))

	// 1. Pre-conversion: send 300_000 WBTC to Chain B and relay to completion.
	res, err := s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 300_000), senderB.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktToB, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	ack := s.relayPacket(s.path.EndpointA, s.path.EndpointB, pktToB)
	s.Require().NotContains(string(ack), "error")

	// Send 150_000 WBTC with a short timestamp timeout, kept in flight across conversion.
	timeoutTS := uint64(s.coordinator.CurrentTime.Add(time.Minute).UnixNano())
	res, err = s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 150_000), senderB.String(), clienttypes.ZeroHeight(), timeoutTS)
	s.Require().NoError(err)
	pktTimeout, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)

	// Send 50_000 WBTC to an invalid receiver so Chain B returns an error ack after conversion.
	res, err = s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 50_000), "not-a-valid-address", clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktErrAck, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)

	// 2. Activate alias on Chain A and convert the escrow from WBTC to allBTC.
	s.enableAliasOnChainA()
	s.convertChainAEscrow()

	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())
	s.Require().Equal(osmomath.NewInt(500_000), appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(500_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount)

	// 3. New outbound WBTC send via MsgTransfer is rejected and rolls back escrowToken completely.
	senderWBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount
	escrowWBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.WBTCDenom).Amount
	escrowAllBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount

	_, err = s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 10_000), senderB.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().Error(err)
	s.Require().ErrorContains(err, ibcdenomalias.ErrOutboundTransferDisabled.Error())

	s.Require().Equal(senderWBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount)
	s.Require().Equal(escrowWBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.WBTCDenom).Amount)
	s.Require().Equal(escrowAllBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount)
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())
	s.Require().Equal(osmomath.NewInt(500_000), appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).Amount)

	// 4. After the rejected send, returning WBTC vouchers from Chain B settle in allBTC.
	voucherDenom := transfertypes.ParseDenomTrace(
		transfertypes.GetPrefixedDenom(s.path.EndpointB.ChannelConfig.PortID, s.path.EndpointB.ChannelID, keepers.WBTCDenom),
	).IBCDenom()
	allBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).Amount

	res, err = s.sendTransfer(s.chainB, s.path.EndpointB, sdk.NewInt64Coin(voucherDenom, 300_000), senderA.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktReturn, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	ack = s.relayPacket(s.path.EndpointB, s.path.EndpointA, pktReturn)
	s.Require().NotContains(string(ack), "error")

	s.Require().Equal(allBTCBefore.AddRaw(300_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).Amount)
	s.Require().Equal(senderWBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(200_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(200_000), appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).Amount)
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())

	// 5a. Timeout of pre-conversion outbound WBTC packet refunds allBTC.
	s.chainB.NextBlock()
	s.coordinator.IncrementTimeBy(time.Hour)
	s.Require().NoError(s.path.EndpointA.UpdateClient())
	s.Require().NoError(s.path.EndpointA.TimeoutPacket(pktTimeout))

	s.Require().Equal(allBTCBefore.AddRaw(450_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(50_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(50_000), appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).Amount)

	// 5b. Error acknowledgement of pre-conversion outbound WBTC packet refunds allBTC.
	ack = s.relayPacket(s.path.EndpointA, s.path.EndpointB, pktErrAck)
	s.Require().Contains(string(ack), "error")

	s.Require().Equal(allBTCBefore.AddRaw(500_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).Amount)
	s.Require().True(appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).IsZero())
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).IsZero())
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())

	// 6a. Sending other denoms (bond denom and allBTC) from Chain A passes through.
	for _, coin := range []sdk.Coin{sdk.NewInt64Coin(sdk.DefaultBondDenom, 1_000), sdk.NewInt64Coin(keepers.AllBTCDenom, 2_000)} {
		res, err = s.sendTransfer(s.chainA, s.path.EndpointA, coin, senderB.String(), clienttypes.NewHeight(10, 500), 0)
		s.Require().NoError(err, "denom %s should pass through", coin.Denom)
		pkt, parseErr := ibctesting.ParsePacketFromEvents(res.GetEvents())
		s.Require().NoError(parseErr)
		ack = s.relayPacket(s.path.EndpointA, s.path.EndpointB, pkt)
		s.Require().NotContains(string(ack), "error")
	}

	// 6b. Sending native WBTC on Chain B (different chain ID) passes through.
	res, err = s.sendTransfer(s.chainB, s.path.EndpointB, sdk.NewInt64Coin(keepers.WBTCDenom, 5_000), senderA.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktFromB, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	ack = s.relayPacket(s.path.EndpointB, s.path.EndpointA, pktFromB)
	s.Require().NotContains(string(ack), "error")
}

// TestDenomAliasWithoutConversion checks that when the v33 escrow conversion did not run (WBTC
// total escrow remains positive), new outbound WBTC sends are still rejected with full escrow
// rollback, while returning WBTC vouchers still unescrow native WBTC as before v33.
func (s *DenomAliasIBCTestSuite) TestDenomAliasWithoutConversion() {
	appA := s.chainA.GetOsmosisApp()
	senderA := s.chainA.SenderAccount.GetAddress()
	senderB := s.chainB.SenderAccount.GetAddress()
	escrowA := transfertypes.GetEscrowAddress(s.path.EndpointA.ChannelConfig.PortID, s.path.EndpointA.ChannelID)

	s.fundChain(s.chainA, senderA, sdk.NewCoins(sdk.NewInt64Coin(keepers.WBTCDenom, 500_000)))

	// Pre-v33 send of 200_000 WBTC to Chain B.
	res, err := s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 200_000), senderB.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktToB, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	ack := s.relayPacket(s.path.EndpointA, s.path.EndpointB, pktToB)
	s.Require().NotContains(string(ack), "error")

	// Enable middleware on Chain A without converting the escrow (WBTC total stays 200_000).
	s.enableAliasOnChainA()

	senderWBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount
	escrowWBTCBefore := appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.WBTCDenom).Amount
	totalBefore := appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).Amount
	s.Require().Equal(osmomath.NewInt(200_000), totalBefore)

	// New outbound WBTC send is still rejected and leaves balances and total escrow unchanged.
	_, err = s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 10_000), senderB.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().Error(err)
	s.Require().ErrorContains(err, ibcdenomalias.ErrOutboundTransferDisabled.Error())
	s.Require().Equal(senderWBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount)
	s.Require().Equal(escrowWBTCBefore, appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.WBTCDenom).Amount)
	s.Require().Equal(totalBefore, appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).Amount)

	// Returning WBTC voucher still unescrows native WBTC, not allBTC.
	voucherDenom := transfertypes.ParseDenomTrace(
		transfertypes.GetPrefixedDenom(s.path.EndpointB.ChannelConfig.PortID, s.path.EndpointB.ChannelID, keepers.WBTCDenom),
	).IBCDenom()
	res, err = s.sendTransfer(s.chainB, s.path.EndpointB, sdk.NewInt64Coin(voucherDenom, 200_000), senderA.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktReturn, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	ack = s.relayPacket(s.path.EndpointB, s.path.EndpointA, pktReturn)
	s.Require().NotContains(string(ack), "error")

	s.Require().Equal(senderWBTCBefore.AddRaw(200_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.WBTCDenom).Amount)
	s.Require().True(appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).IsZero())
	s.Require().True(appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.WBTCDenom).IsZero())
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())
}

// TestDenomAliasRefusesForwardedReturn checks that a returning WBTC voucher with a packet-forward
// memo is refused once the alias is active: the acknowledgement is an error, the voucher is refunded
// on the sending chain and the converted escrow is untouched. The same voucher without the memo is
// then paid out in allBTC.
func (s *DenomAliasIBCTestSuite) TestDenomAliasRefusesForwardedReturn() {
	appA := s.chainA.GetOsmosisApp()
	appB := s.chainB.GetOsmosisApp()
	senderA := s.chainA.SenderAccount.GetAddress()
	senderB := s.chainB.SenderAccount.GetAddress()
	escrowA := transfertypes.GetEscrowAddress(s.path.EndpointA.ChannelConfig.PortID, s.path.EndpointA.ChannelID)

	s.fundChain(s.chainA, senderA, sdk.NewCoins(sdk.NewInt64Coin(keepers.WBTCDenom, 300_000)))
	res, err := s.sendTransfer(s.chainA, s.path.EndpointA, sdk.NewInt64Coin(keepers.WBTCDenom, 300_000), senderB.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktToB, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	s.Require().NotContains(string(s.relayPacket(s.path.EndpointA, s.path.EndpointB, pktToB)), "error")

	s.enableAliasOnChainA()
	s.convertChainAEscrow()

	voucherDenom := transfertypes.ParseDenomTrace(
		transfertypes.GetPrefixedDenom(s.path.EndpointB.ChannelConfig.PortID, s.path.EndpointB.ChannelID, keepers.WBTCDenom),
	).IBCDenom()
	voucher := sdk.NewInt64Coin(voucherDenom, 300_000)
	s.Require().Equal(voucher, appB.BankKeeper.GetBalance(s.chainB.GetContext(), senderB, voucherDenom))

	// A return that asks Chain A to forward the funds back to Chain B is refused and refunded.
	forwardMemo := `{"forward":{"receiver":"` + senderB.String() + `","port":"transfer","channel":"` + s.path.EndpointA.ChannelID + `"}}`
	msg := transfertypes.NewMsgTransfer(
		s.path.EndpointB.ChannelConfig.PortID, s.path.EndpointB.ChannelID, voucher,
		senderB.String(), senderA.String(), clienttypes.NewHeight(10, 500), 0, forwardMemo,
	)
	res, err = s.chainB.SendMsgsNoCheck(msg)
	s.Require().NoError(err)
	pktForward, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	s.Require().True(appB.BankKeeper.GetBalance(s.chainB.GetContext(), senderB, voucherDenom).IsZero())

	ack := s.relayPacket(s.path.EndpointB, s.path.EndpointA, pktForward)
	s.Require().Contains(string(ack), "error")

	s.Require().Equal(voucher, appB.BankKeeper.GetBalance(s.chainB.GetContext(), senderB, voucherDenom))
	s.Require().Equal(osmomath.NewInt(300_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).Amount)
	s.Require().Equal(osmomath.NewInt(300_000), appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.AllBTCDenom).Amount)
	s.Require().True(appA.TransferKeeper.GetTotalEscrowForDenom(s.chainA.GetContext(), keepers.WBTCDenom).IsZero())
	s.Require().True(appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).IsZero())

	// The same voucher without the memo is paid out in allBTC.
	res, err = s.sendTransfer(s.chainB, s.path.EndpointB, voucher, senderA.String(), clienttypes.NewHeight(10, 500), 0)
	s.Require().NoError(err)
	pktReturn, err := ibctesting.ParsePacketFromEvents(res.GetEvents())
	s.Require().NoError(err)
	s.Require().NotContains(string(s.relayPacket(s.path.EndpointB, s.path.EndpointA, pktReturn)), "error")

	s.Require().Equal(osmomath.NewInt(300_000), appA.BankKeeper.GetBalance(s.chainA.GetContext(), senderA, keepers.AllBTCDenom).Amount)
	s.Require().True(appA.BankKeeper.GetBalance(s.chainA.GetContext(), escrowA, keepers.AllBTCDenom).IsZero())
}
