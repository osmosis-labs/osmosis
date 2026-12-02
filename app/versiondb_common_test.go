package app

import (
	"context"
	"errors"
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

type fakeListener struct{ err error }

func (l fakeListener) ListenFinalizeBlock(context.Context, abci.RequestFinalizeBlock, abci.ResponseFinalizeBlock) error {
	return l.err
}

func (l fakeListener) ListenCommit(context.Context, abci.ResponseCommit, []*storetypes.StoreKVPair) error {
	return l.err
}

func TestMustListener(t *testing.T) {
	ctx := context.Background()

	ok := mustListener{inner: fakeListener{}}
	require.NoError(t, ok.ListenFinalizeBlock(ctx, abci.RequestFinalizeBlock{}, abci.ResponseFinalizeBlock{}))
	require.NoError(t, ok.ListenCommit(ctx, abci.ResponseCommit{}, nil))

	failing := mustListener{inner: fakeListener{err: errors.New("disk full")}}
	require.PanicsWithError(t, "versiondb: finalize block 7: disk full", func() {
		_ = failing.ListenFinalizeBlock(ctx, abci.RequestFinalizeBlock{Height: 7}, abci.ResponseFinalizeBlock{})
	})
	require.PanicsWithError(t, "versiondb: persist change set: disk full", func() {
		_ = failing.ListenCommit(ctx, abci.ResponseCommit{}, nil)
	})
}

// openTestStore mounts one IAVL store on db without loading a version.
func openTestStore(t *testing.T, db dbm.DB, key *storetypes.KVStoreKey) storetypes.CommitMultiStore {
	t.Helper()
	ms := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, nil)
	return ms
}

func TestMaxVersionStoreLoaders(t *testing.T) {
	const committed = 3
	db := dbm.NewMemDB()
	key := storetypes.NewKVStoreKey("test")

	ms := openTestStore(t, db, key)
	require.NoError(t, ms.LoadLatestVersion())
	for version := byte(1); version <= committed; version++ {
		ms.GetCommitKVStore(key).Set([]byte("k"), []byte{version})
		ms.Commit()
	}

	noUpgrades := &storetypes.StoreUpgrades{}
	tests := map[string]struct {
		loader func(storetypes.CommitMultiStore) error
		want   int64
	}{
		"versiondb off or empty loads the latest version": {maxVersionStoreLoader(0), committed},
		"versiondb one block behind caps the version":     {maxVersionStoreLoader(2), 2},
		"upgrade loader, versiondb off":                   {maxVersionUpgradeStoreLoader(0, 100, noUpgrades), committed},
		"upgrade loader, no upgrade due, caps":            {maxVersionUpgradeStoreLoader(2, 100, noUpgrades), 2},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			reopened := openTestStore(t, db, key)
			require.NoError(t, tc.loader(reopened))
			require.Equal(t, tc.want, reopened.LastCommitID().Version)
			require.Equal(t, []byte{byte(tc.want)}, reopened.GetCommitKVStore(key).Get([]byte("k")))
		})
	}
}
