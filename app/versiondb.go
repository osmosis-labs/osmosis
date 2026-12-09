//go:build versiondb

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/crypto-org-chain/cronos-store/versiondb"
	"github.com/crypto-org-chain/cronos-store/versiondb/tsrocksdb"

	storetypes "cosmossdk.io/store/types"
)

// openVersionDB opens <home>/data/versiondb and subscribes it to every KV
// store's writes. It returns the query store and the listener that feeds it.
func (app *OsmosisApp) openVersionDB(homePath string) (versionDBStore, storetypes.ABCIListener, error) {
	dataDir := filepath.Join(homePath, "data", "versiondb")
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, nil, err
	}
	store, err := tsrocksdb.NewStore(dataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("open versiondb at %s: %w", dataDir, err)
	}
	// Entries written with timestamp 0 are placeholders, not state. See
	// https://github.com/crypto-org-chain/cronos/issues/1683.
	store.SetSkipVersionZero(true)

	keys := app.GetKVStoreKey()
	listened := make([]storetypes.StoreKey, 0, len(keys))
	for _, key := range keys {
		listened = append(listened, key)
	}
	app.CommitMultiStore().AddListeners(listened)

	// Transient and memory stores hold no history; reads go to the live store.
	delegated := make(map[storetypes.StoreKey]struct{})
	for _, key := range app.GetTransientStoreKey() {
		delegated[key] = struct{}{}
	}
	for _, key := range app.GetMemoryStoreKey() {
		delegated[key] = struct{}{}
	}

	qms := closingStore{
		MultiStore: versiondb.NewMultiStore(app.CommitMultiStore(), store, keys, delegated),
		db:         store,
	}
	return qms, versiondb.NewStreamingService(store), nil
}

// closingStore also closes RocksDB. versiondb.MultiStore.Close only flushes,
// which would leave the database and its LOCK file open.
type closingStore struct {
	*versiondb.MultiStore
	db tsrocksdb.Store
}

func (s closingStore) Close() error {
	return errors.Join(s.MultiStore.Close(), s.db.Close())
}
