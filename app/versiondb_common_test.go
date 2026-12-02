package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"cosmossdk.io/log"
	"cosmossdk.io/store"
	"cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"

	abci "github.com/cometbft/cometbft/abci/types"

	dbm "github.com/cosmos/cosmos-db"
)

// fakeVersionDBStore records the versions that reach the wrapped store.
type fakeVersionDBStore struct {
	storetypes.MultiStore
	requested []int64
}

func (f *fakeVersionDBStore) CacheMultiStoreWithVersion(version int64) (storetypes.CacheMultiStore, error) {
	f.requested = append(f.requested, version)
	return nil, nil
}

func (f *fakeVersionDBStore) Close() error { return nil }

func TestEarliestGuard(t *testing.T) {
	inner := &fakeVersionDBStore{}
	guard := earliestGuard{versionDBStore: inner, earliest: 100}

	_, err := guard.CacheMultiStoreWithVersion(99)
	require.ErrorContains(t, err, "no state below height 100")
	require.Empty(t, inner.requested, "a rejected query must not reach versiondb")

	for _, version := range []int64{100, 101} {
		_, err := guard.CacheMultiStoreWithVersion(version)
		require.NoError(t, err)
	}
	require.Equal(t, []int64{100, 101}, inner.requested)
}

func TestSetupVersionDBRejectsNegativeEarliest(t *testing.T) {
	_, _, err := (&OsmosisApp{}).setupVersionDB(t.TempDir(), -1)
	require.ErrorContains(t, err, "must not be negative")
}

type fakeListener struct{ err error }

func (l fakeListener) ListenFinalizeBlock(context.Context, abci.RequestFinalizeBlock, abci.ResponseFinalizeBlock) error {
	return l.err
}

func (l fakeListener) ListenCommit(context.Context, abci.ResponseCommit, []*storetypes.StoreKVPair) error {
	return l.err
}

func newTestListener(inner storetypes.ABCIListener, flat, tree int64) mustListener {
	return mustListener{inner: inner, flat: func() int64 { return flat }, tree: func() int64 { return tree }}
}

func TestMustListener(t *testing.T) {
	ctx := context.Background()

	ok := newTestListener(fakeListener{}, 6, 6)
	require.NoError(t, ok.ListenFinalizeBlock(ctx, abci.RequestFinalizeBlock{Height: 7}, abci.ResponseFinalizeBlock{}))
	require.NoError(t, ok.ListenCommit(ctx, abci.ResponseCommit{}, nil))

	failing := newTestListener(fakeListener{err: errors.New("disk full")}, 6, 6)
	require.PanicsWithError(t, "versiondb: finalize block 7: disk full", func() {
		_ = failing.ListenFinalizeBlock(ctx, abci.RequestFinalizeBlock{Height: 7}, abci.ResponseFinalizeBlock{})
	})
	require.PanicsWithError(t, "versiondb: persist change set: disk full", func() {
		_ = failing.ListenCommit(ctx, abci.ResponseCommit{}, nil)
	})
}

// A block may only be recorded when both stores are at the height before it.
func TestMustListenerRefusesGap(t *testing.T) {
	tests := map[string]struct {
		flat, tree int64
		gap        bool
	}{
		"first block of the chain":        {flat: 0, tree: 0},
		"normal block":                    {flat: 41, tree: 41},
		"state sync into empty versiondb": {flat: 0, tree: 41, gap: true},
		"state sync over old versiondb":   {flat: 12, tree: 41, gap: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			listener := newTestListener(fakeListener{}, tc.flat, tc.tree)
			record := func() {
				_ = listener.ListenFinalizeBlock(context.Background(), abci.RequestFinalizeBlock{Height: tc.tree + 1}, abci.ResponseFinalizeBlock{})
			}
			if !tc.gap {
				require.NotPanics(t, record)
				return
			}
			require.PanicsWithError(t, fmt.Sprintf("versiondb: recording block %d would leave a gap: versiondb is at height %d, iavl at %d. "+
				"IAVL state was loaded without versiondb (state sync or a snapshot restore): "+
				"seed versiondb at height %d before starting the node", tc.tree+1, tc.flat, tc.tree, tc.tree), record)
		})
	}
}

func TestVersionsInSync(t *testing.T) {
	require.NoError(t, versionsInSync(0, 0))
	require.NoError(t, versionsInSync(50, 50))
	require.ErrorContains(t, versionsInSync(0, 50), "versiondb is empty but the node is at height 50")
	require.ErrorContains(t, versionsInSync(51, 50), "ahead of iavl at 50")
	require.ErrorContains(t, versionsInSync(47, 50), "3 blocks behind iavl at 50")
}

// openTestStore mounts IAVL stores on db without loading a version.
func openTestStore(t *testing.T, db dbm.DB, fastNode bool, keys ...*storetypes.KVStoreKey) storetypes.CommitMultiStore {
	t.Helper()
	ms := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.SetIAVLDisableFastNode(!fastNode)
	for _, key := range keys {
		ms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, nil)
	}
	return ms
}

// commitBlock writes the same data a block at this height always writes, so
// replaying a height must reproduce its hash.
func commitBlock(ms storetypes.CommitMultiStore, height int64, keys ...*storetypes.KVStoreKey) storetypes.CommitID {
	for _, key := range keys {
		kv := ms.GetCommitKVStore(key)
		kv.Set([]byte("latest"), []byte{byte(height)})
		kv.Set([]byte(fmt.Sprintf("height-%d", height)), []byte(key.Name()))
	}
	return ms.Commit()
}

func forEachFastNodeMode(t *testing.T, run func(t *testing.T, fastNode bool)) {
	t.Helper()
	for _, fastNode := range []bool{true, false} {
		t.Run(fmt.Sprintf("fastnode=%t", fastNode), func(t *testing.T) { run(t, fastNode) })
	}
}

// versiondb missed the last block: IAVL is loaded one block back, the block
// is replayed to the same hash, and the chain continues.
func TestStoreLoaderReplaysMissedBlock(t *testing.T) {
	forEachFastNodeMode(t, func(t *testing.T, fastNode bool) {
		db := dbm.NewMemDB()
		key := storetypes.NewKVStoreKey("a")

		ms := openTestStore(t, db, fastNode, key)
		require.NoError(t, ms.LoadLatestVersion())
		var committed storetypes.CommitID
		for height := int64(1); height <= 3; height++ {
			committed = commitBlock(ms, height, key)
		}

		const flat = 2
		ms = openTestStore(t, db, fastNode, key)
		require.NoError(t, versionDBStoreLoader(flat, 0, nil)(ms))
		require.Equal(t, int64(flat), ms.LastCommitID().Version)
		require.Equal(t, []byte{flat}, ms.GetCommitKVStore(key).Get([]byte("latest")))
		require.Nil(t, ms.GetCommitKVStore(key).Get([]byte("height-3")))

		require.Equal(t, committed, commitBlock(ms, 3, key), "replaying block 3 must give the hash of the first run")
		require.Equal(t, int64(4), commitBlock(ms, 4, key).Version)

		ms = openTestStore(t, db, fastNode, key)
		require.NoError(t, versionDBStoreLoader(4, 0, nil)(ms))
		require.Equal(t, int64(4), ms.LastCommitID().Version)
		require.Equal(t, []byte{4}, ms.GetCommitKVStore(key).Get([]byte("latest")))
	})
}

// versiondb missed the upgrade block itself, and the upgrade adds a store.
// IAVL already holds the new store at the upgrade height.
func TestStoreLoaderReplaysMissedUpgradeBlock(t *testing.T) {
	forEachFastNodeMode(t, func(t *testing.T, fastNode bool) {
		const upgradeHeight = 3
		db := dbm.NewMemDB()
		old, added := storetypes.NewKVStoreKey("a"), storetypes.NewKVStoreKey("b")
		upgrades := &storetypes.StoreUpgrades{Added: []string{added.Name()}}

		ms := openTestStore(t, db, fastNode, old)
		require.NoError(t, ms.LoadLatestVersion())
		commitBlock(ms, 1, old)
		commitBlock(ms, 2, old)

		// The new binary starts in sync and runs the upgrade block.
		ms = openTestStore(t, db, fastNode, old, added)
		require.NoError(t, versionDBStoreLoader(2, upgradeHeight, upgrades)(ms))
		committed := commitBlock(ms, upgradeHeight, old, added)

		// It crashed before versiondb recorded that block.
		ms = openTestStore(t, db, fastNode, old, added)
		require.NoError(t, versionDBStoreLoader(2, upgradeHeight, upgrades)(ms))
		require.Equal(t, int64(2), ms.LastCommitID().Version)
		require.Equal(t, []byte{2}, ms.GetCommitKVStore(old).Get([]byte("latest")))

		require.Equal(t, committed, commitBlock(ms, upgradeHeight, old, added), "replaying the upgrade block must give the hash of the first run")
		next := commitBlock(ms, 4, old, added)
		require.Equal(t, int64(4), next.Version)

		// Later restarts, in sync, with the upgrade still in upgrade-info.json.
		ms = openTestStore(t, db, fastNode, old, added)
		require.NoError(t, versionDBStoreLoader(4, upgradeHeight, upgrades)(ms))
		require.Equal(t, next, ms.LastCommitID())
		require.Equal(t, []byte{4}, ms.GetCommitKVStore(added).Get([]byte("latest")))
		require.Equal(t, []byte(added.Name()), ms.GetCommitKVStore(added).Get([]byte("height-3")))
	})
}

func TestStoreLoaderOutsideTheReplayWindow(t *testing.T) {
	const committed = 3
	added := &storetypes.StoreUpgrades{Added: []string{"b"}}
	renamed := &storetypes.StoreUpgrades{Renamed: []storetypes.StoreRename{{OldKey: "a", NewKey: "b"}}}

	tests := map[string]struct {
		flat, upgradeHeight int64
		upgrades            *storetypes.StoreUpgrades
		wantVersion         int64
		wantErr             string
	}{
		"versiondb off or empty":                          {flat: 0, wantVersion: committed},
		"in sync":                                         {flat: 3, wantVersion: committed},
		"in sync, upgrade not due":                        {flat: 3, upgradeHeight: 100, upgrades: added, wantVersion: committed},
		"two blocks behind is not rewound":                {flat: 1, wantVersion: committed},
		"ahead after a rollback is not hidden":            {flat: 5, wantVersion: committed},
		"one behind, past upgrade still on file":          {flat: 2, upgradeHeight: 2, upgrades: added, wantVersion: 2},
		"one behind and the store upgrade is next":        {flat: 2, upgradeHeight: 4, upgrades: added, wantErr: "start the previous binary once so it replays block 3"},
		"rename is due":                                   {flat: 3, upgradeHeight: 4, upgrades: renamed, wantErr: "renames stores"},
		"rename is in the block to replay":                {flat: 2, upgradeHeight: 3, upgrades: renamed, wantErr: "renames stores"},
		"rename long past":                                {flat: 3, upgradeHeight: 2, upgrades: renamed, wantVersion: committed},
		"versiondb off ignores renames (standard loader)": {flat: 0, upgradeHeight: 100, upgrades: renamed, wantVersion: committed},
	}

	db := dbm.NewMemDB()
	key := storetypes.NewKVStoreKey("a")
	ms := openTestStore(t, db, true, key)
	require.NoError(t, ms.LoadLatestVersion())
	for height := int64(1); height <= committed; height++ {
		commitBlock(ms, height, key)
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			reopened := openTestStore(t, db, true, key)
			err := versionDBStoreLoader(tc.flat, tc.upgradeHeight, tc.upgrades)(reopened)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantVersion, reopened.LastCommitID().Version)
		})
	}
}
