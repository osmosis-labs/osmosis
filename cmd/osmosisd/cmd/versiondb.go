//go:build versiondb

package cmd

import (
	"fmt"
	"path/filepath"
	"sort"

	dbm "github.com/cosmos/cosmos-db"
	versiondbclient "github.com/crypto-org-chain/cronos-store/versiondb/client"
	"github.com/spf13/cobra"
	"github.com/syndtr/goleveldb/leveldb/opt"

	osmosis "github.com/osmosis-labs/osmosis/v32/app"
)

// addVersionDBCommands adds "osmosisd changeset ...": extract change sets
// from an IAVL application.db, verify them, and build or seed versiondb.
func addVersionDBCommands(rootCmd *cobra.Command, app *osmosis.OsmosisApp) {
	keys := app.GetKVStoreKey()
	stores := make([]string, 0, len(keys))
	for name := range keys {
		stores = append(stores, name)
	}
	sort.Strings(stores)

	changeset := versiondbclient.ChangeSetGroupCmd(versiondbclient.Options{
		DefaultStores:  stores,
		OpenReadOnlyDB: openAppDBReadOnly,
	})
	// These read or write memiavl data, which an Osmosis node does not have.
	// restore-app-db would also write a RocksDB application.db that this
	// binary cannot open.
	for _, name := range []string{"restore-app-db", "dump-memiavl"} {
		for _, sub := range changeset.Commands() {
			if sub.Name() == name {
				changeset.RemoveCommand(sub)
			}
		}
	}
	rootCmd.AddCommand(changeset)
}

// openAppDBReadOnly opens <home>/data/application.db without being able to
// write to it. goleveldb takes a shared lock in this mode, so it fails while
// a node has the database open: stop the node first.
func openAppDBReadOnly(home string, backend dbm.BackendType) (dbm.DB, error) {
	if backend != dbm.GoLevelDBBackend {
		return nil, fmt.Errorf("changeset commands only read a goleveldb application.db, got backend %q", backend)
	}
	return dbm.NewGoLevelDBWithOpts("application", filepath.Join(home, "data"),
		&opt.Options{ReadOnly: true, ErrorIfMissing: true})
}
