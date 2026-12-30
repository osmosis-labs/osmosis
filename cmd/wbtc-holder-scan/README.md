# wbtc-holder-scan

Lists every holder of native WBTC
(`factory/osmo1z0qrq605sjgcqpylfl4aa6s90x738j7m58wyatt0tdzflg2ha26q67k743/wbtc`) by scanning the
bank balances store of a mainnet node directly.

The bank denom index on osmosis-1 was never backfilled (#6923), so `DenomOwners` and any
index-based holder list miss accounts. On 2026-10-27 the index listed 1,457 holders with
81.71 WBTC, against a supply of 85.96 WBTC. This tool finds the rest, so the v33 WBTC to allBTC
migration can use a complete list.

The tool only reads state. It never commits to the database.

## Runbook

1. Use a **stopped** osmosis-1 node, or a copy of a recent snapshot. The tool takes the database
   and wasm cache locks, so it cannot run beside a live node. The home directory must contain
   `data/application.db` and `wasm/`: the WBTC controller contract is queried for its merchants
   and custodian.
2. Build from this branch, using the same Go toolchain as the node build:

   ```sh
   go build -tags pebbledb -o wbtc-holder-scan ./cmd/wbtc-holder-scan
   ```

   Without `-tags pebbledb` the binary can only open goleveldb homes.

3. Run:

   ```sh
   ./wbtc-holder-scan --home /path/to/.osmosisd --out ./wbtc-scan
   ```

   - `--db-backend` defaults to `app-db-backend` from `config/app.toml`, else `goleveldb`. Pass
     `pebbledb` if the node uses pebble and app.toml does not say so.
   - `--height` reads an older retained version. The default is the latest committed height.
   - `--issuer` defaults to the WBTC controller contract. Pass `--issuer=""` for IBC vouchers that
     have no controller contract (such as Noble USDC).

   The full balances store is scanned, so the run takes minutes. A progress line is printed every
   5M balance entries.

### Scanning Noble USDC

Noble USDC is an IBC voucher and has no issuer controller contract, so pass `--issuer=""`:

```sh
./wbtc-holder-scan \
  --home /path/to/.osmosisd \
  --out ./usdc-scan \
  --denom ibc/498A0751C798A0D9A389AA3691123DADA57DAA4FE165D5C75894505B876BA6E4 \
  --transmuter osmo147h5x9pcj7lm0cttlaefx6sqq5vdfnmwfcqxkmjd7exqm9gc7grqhr75m0 \
  --issuer=""
```

4. Check the result. The last line printed must end in `supply_matches=true`, and the exit code
   must be 0. A non-zero exit means the holders did not sum to the total supply. Do not use the
   output in that case.
5. Send back the whole `--out` directory.

## Output

| File | Contents |
|---|---|
| `summary.json` | height, app hash, supply reconciliation, indexed and unindexed counts, per-category totals, issuer merchants and custodian |
| `holders.csv` | every holder: amount, spendable amount, whether it is in the denom index, category, whether v33 would migrate it, account facts, tags |
| `unindexed.txt` | holders missing from the denom index, one `address amount` per line |

`would_migrate` applies the proposed v33 rule. A holder migrates either if it is a user account with
a public key and spendable WBTC (not a module account, contract, ICA host account, CL pool
sub-address, WBTC merchant, WBTC custodian, or the allBTC transmuter), or if it is an IBC transfer
escrow account holding spendable WBTC (converted in place to allBTC). The column does not apply v33's fixed
list of never-signed accounts: those accounts have no public key, so they show `would_migrate=false`
here, but v33 migrates them unless they are contracts.

## Refreshing the v33 unindexed holder list

The v33 upgrade embeds the unindexed holders in `app/upgrades/v33/wbtc_unindexed_holders.txt` (one
address per line, `#` comments allowed). To regenerate it from a scan, take the height and app
hash from `summary.json` and the addresses from `unindexed.txt`:

```sh
f=app/upgrades/v33/wbtc_unindexed_holders.txt
{
  echo "# Native WBTC holders missing from the bank denom index on osmosis-1 at height <height>"
  echo "# (app hash <app hash>), found by a full scan"
  echo "# of the balances store with cmd/wbtc-holder-scan. One address per line."
  cut -d' ' -f1 ./wbtc-scan/unindexed.txt | sort
} > "$f"
go test ./app/upgrades/v33/ -run TestUpgradeTestSuite/TestWBTCUnindexedHoldersList
```
