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
//
// versiondb only sees what goes through the store listeners. Anything that
// changes IAVL another way leaves it out of step, and the node then refuses
// to run rather than record history with a hole in it:
//   - state sync and snapshot restore write IAVL directly;
//   - "osmosisd rollback" rolls IAVL back but not versiondb;
//   - a store upgrade that renames a store moves its keys below the listeners.
//
// Upgrade authors: StoreUpgrades.Renamed is not supported on a versiondb node
// (see versionDBStoreLoader). Added stores are fine. A deleted store keeps its
// old keys in versiondb; do not add a store under the same name again.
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
// versionDBStoreLoader loads IAVL at versiondb's height and CometBFT replays
// the missing block into both.
type mustListener struct {
	inner storetypes.ABCIListener
	// flat and tree return the latest height of versiondb and of IAVL.
	flat func() int64
	tree func() int64
}

var _ storetypes.ABCIListener = mustListener{}

// ListenFinalizeBlock runs after a block is executed and before it is
// committed, so both stores must still be at the previous height. They are
// not when IAVL was moved without the listeners (state sync): recording this
// block would then mark versiondb as complete while it misses every key the
// block did not touch.
func (l mustListener) ListenFinalizeBlock(ctx context.Context, req abci.RequestFinalizeBlock, res abci.ResponseFinalizeBlock) error {
	if flat, tree := l.flat(), l.tree(); flat != tree {
		panic(fmt.Errorf("versiondb: recording block %d would leave a gap: versiondb is at height %d, iavl at %d. "+
			"IAVL state was loaded without versiondb (state sync or a snapshot restore): "+
			"seed versiondb at height %d before starting the node", req.Height, flat, tree, tree))
	}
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

func changesStores(upgrades *storetypes.StoreUpgrades) bool {
	return upgrades != nil && len(upgrades.Added)+len(upgrades.Renamed)+len(upgrades.Deleted) > 0
}

// versionDBStoreLoader loads IAVL so that it and versiondb move forward from
// the same height. flat is versiondb's latest version; upgrades is nil when
// no upgrade is recorded in upgrade-info.json.
//
// IAVL commits a block before versiondb does, so a crash can leave versiondb
// exactly one block behind. Only then is IAVL loaded at versiondb's height,
// and CometBFT replays the missing block into both. In every other case the
// standard loader runs and checkVersionDBInSync decides whether the node may
// start.
func versionDBStoreLoader(flat, upgradeHeight int64, upgrades *storetypes.StoreUpgrades) baseapp.StoreLoader {
	standard := baseapp.DefaultStoreLoader
	if upgrades != nil {
		standard = upgradetypes.UpgradeStoreLoader(upgradeHeight, upgrades)
	}
	if flat == 0 {
		// versiondb is off or empty.
		return standard
	}
	return func(ms storetypes.CommitMultiStore) error {
		tree := ms.LastCommitID().Version
		if changesStores(upgrades) && len(upgrades.Renamed) > 0 && (upgradeHeight == tree+1 || upgradeHeight == flat+1) {
			// The SDK moves a renamed store's keys while loading, below the
			// listeners: versiondb would never see them under the new name.
			return fmt.Errorf("the store upgrade at height %d renames stores (%v), which versiondb cannot follow: "+
				"set versiondb.enable = false for the upgrade, then seed versiondb again above height %d",
				upgradeHeight, upgrades.Renamed, upgradeHeight)
		}
		if tree != flat+1 {
			return standard(ms)
		}
		// versiondb missed block `tree`: load IAVL one block back.
		switch {
		case !changesStores(upgrades):
			return ms.LoadVersion(flat)
		case upgradeHeight == tree:
			// The missed block is the upgrade block. Its store changes are
			// not in IAVL at flat, so they are applied again for the replay.
			return ms.LoadVersionAndUpgrade(flat, upgrades)
		case upgradeHeight == tree+1:
			// Replaying block `tree` needs the stores as they were before
			// the upgrade, which this binary can no longer load.
			return fmt.Errorf("versiondb is at height %d, one block behind iavl, and the store upgrade at height %d comes next: "+
				"start the previous binary once so it replays block %d, then start this one", flat, upgradeHeight, tree)
		default:
			return ms.LoadVersion(flat)
		}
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
	latest := store.LatestVersion()
	if latest > 0 && earliest > latest {
		return nil, nil, errors.Join(
			fmt.Errorf("%s is %d but versiondb only reaches height %d: every query would be rejected", FlagVersionDBEarliest, earliest, latest),
			store.Close(),
		)
	}
	app.Logger().Info("versiondb enabled", "latest_version", latest, "earliest_version", earliest)

	qms := earliestGuard{versionDBStore: store, earliest: earliest}
	app.SetQueryMultiStore(qms)
	return qms, mustListener{inner: listener, flat: store.LatestVersion, tree: app.LastBlockHeight}, nil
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
	return versionsInSync(app.qms.LatestVersion(), app.LastBlockHeight())
}

// versionsInSync compares versiondb's height (flat) with IAVL's (tree) after
// the store loader ran. The one-block crash gap is already closed by then.
func versionsInSync(flat, tree int64) error {
	switch {
	case flat == tree:
		return nil
	case flat == 0:
		return fmt.Errorf("versiondb is empty but the node is at height %d: seed it at that height first "+
			"(osmosisd changeset restore-versiondb, or ingest change sets)", tree)
	case flat > tree:
		return fmt.Errorf("versiondb is at height %d, ahead of iavl at %d. \"osmosisd rollback\" does not roll versiondb back: "+
			"restore versiondb from a copy at or below height %d, or rebuild it", flat, tree, tree)
	default:
		return fmt.Errorf("versiondb is at height %d, %d blocks behind iavl at %d. Only a one-block gap is repaired by replay: "+
			"seed versiondb at height %d", flat, tree-flat, tree, tree)
	}
}

// Close shuts the application down, then flushes and closes versiondb.
func (app *OsmosisApp) Close() error {
	err := app.BaseApp.Close()
	if app.qms != nil {
		err = errors.Join(err, app.qms.Close())
	}
	return err
}
