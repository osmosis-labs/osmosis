package app

import (
	"context"
	"errors"
	"fmt"

	storetypes "cosmossdk.io/store/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"

	abci "github.com/cometbft/cometbft/abci/types"

	"github.com/cosmos/cosmos-sdk/baseapp"
)

// versiondb keeps every version of the application state as flat key-value
// pairs, with no Merkle tree. An archive node runs it next to a heavily
// pruned IAVL: IAVL drives consensus and recent proofs, versiondb answers
// gRPC and LCD queries at any height. Queries served from it carry no proof.
const (
	// FlagVersionDBEnable turns versiondb on (app.toml: versiondb.enable).
	FlagVersionDBEnable = "versiondb.enable"
	// FlagVersionDBEarliest is the first height versiondb holds full state
	// for: the height it was seeded at, or 0 when it was built from genesis.
	// Queries below it are rejected instead of returning empty results.
	FlagVersionDBEarliest = "versiondb.earliest-version"
)

// versionDBStore is the query multistore backed by versiondb.
type versionDBStore interface {
	storetypes.MultiStore
	Close() error
}

// earliestGuard rejects queries for heights versiondb has no state for.
// Without it such a query would silently read an empty store.
type earliestGuard struct {
	versionDBStore
	earliest int64
}

func (g earliestGuard) CacheMultiStoreWithVersion(version int64) (storetypes.CacheMultiStore, error) {
	if version < g.earliest {
		return nil, fmt.Errorf("versiondb has no state below height %d, requested %d", g.earliest, version)
	}
	return g.versionDBStore.CacheMultiStoreWithVersion(version)
}

// mustListener makes a failed versiondb write fatal. The SDK only logs
// listener errors on commit, which would leave a silent gap in the history.
// Crashing instead leaves versiondb one block behind IAVL; on restart
// maxVersionStoreLoader loads IAVL at versiondb's height and CometBFT replays
// the missing block into both.
type mustListener struct {
	inner storetypes.ABCIListener
}

var _ storetypes.ABCIListener = mustListener{}

func (l mustListener) ListenFinalizeBlock(ctx context.Context, req abci.RequestFinalizeBlock, res abci.ResponseFinalizeBlock) error {
	if err := l.inner.ListenFinalizeBlock(ctx, req, res); err != nil {
		panic(fmt.Errorf("versiondb: finalize block %d: %w", req.Height, err))
	}
	return nil
}

func (l mustListener) ListenCommit(ctx context.Context, res abci.ResponseCommit, changeSet []*storetypes.StoreKVPair) error {
	if err := l.inner.ListenCommit(ctx, res, changeSet); err != nil {
		panic(fmt.Errorf("versiondb: persist change set: %w", err))
	}
	return nil
}

// maxVersionStoreLoader loads IAVL at versiondb's latest version, so the two
// stores always move forward from the same height. Version 0 (versiondb off
// or empty) keeps the default behaviour.
func maxVersionStoreLoader(version int64) baseapp.StoreLoader {
	if version == 0 {
		return baseapp.DefaultStoreLoader
	}
	return func(ms storetypes.CommitMultiStore) error {
		return ms.LoadVersion(version)
	}
}

// maxVersionUpgradeStoreLoader is upgradetypes.UpgradeStoreLoader with the
// same cap applied when no store upgrade is due.
func maxVersionUpgradeStoreLoader(version, upgradeHeight int64, storeUpgrades *storetypes.StoreUpgrades) baseapp.StoreLoader {
	if version == 0 {
		return upgradetypes.UpgradeStoreLoader(upgradeHeight, storeUpgrades)
	}
	return func(ms storetypes.CommitMultiStore) error {
		if upgradeHeight == ms.LastCommitID().Version+1 {
			if len(storeUpgrades.Renamed) > 0 || len(storeUpgrades.Deleted) > 0 || len(storeUpgrades.Added) > 0 {
				return ms.LoadLatestVersionAndUpgrade(storeUpgrades)
			}
		}
		return maxVersionStoreLoader(version)(ms)
	}
}

// setupVersionDB opens versiondb and makes it the store that gRPC queries read
// from. It returns the listener the caller must add to the streaming manager.
func (app *OsmosisApp) setupVersionDB(homePath string, earliest int64) (versionDBStore, storetypes.ABCIListener, error) {
	if earliest < 0 {
		return nil, nil, fmt.Errorf("%s must not be negative, got %d", FlagVersionDBEarliest, earliest)
	}
	store, listener, err := app.openVersionDB(homePath)
	if err != nil {
		return nil, nil, err
	}
	qms := earliestGuard{versionDBStore: store, earliest: earliest}
	app.SetQueryMultiStore(qms)
	return qms, mustListener{inner: listener}, nil
}

// versionDBVersion is versiondb's latest version, 0 when it is off.
func (app *OsmosisApp) versionDBVersion() int64 {
	if app.qms == nil {
		return 0
	}
	return app.qms.LatestVersion()
}

// checkVersionDBInSync refuses to run when versiondb and IAVL disagree on the
// height. Starting anyway would record history with a hole in it.
func (app *OsmosisApp) checkVersionDBInSync() error {
	if app.qms == nil {
		return nil
	}
	flat, tree := app.qms.LatestVersion(), app.LastBlockHeight()
	if flat == tree {
		return nil
	}
	if flat == 0 {
		return fmt.Errorf("versiondb is empty but the node is at height %d: seed it at that height first "+
			"(osmosisd changeset restore-versiondb, or ingest change sets)", tree)
	}
	return fmt.Errorf("versiondb latest version %d does not match iavl latest version %d", flat, tree)
}

// Close shuts the application down and then flushes versiondb.
func (app *OsmosisApp) Close() error {
	err := app.BaseApp.Close()
	if app.qms != nil {
		err = errors.Join(err, app.qms.Close())
	}
	return err
}
