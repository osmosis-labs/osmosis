# Vendored Block SDK

The code under `app/blocksdk/`, `x/auction/`, `proto/sdk/auction/` and
`proto/sdk/proposals/` is vendored from the Osmosis fork of the Skip Block SDK:

- Repository: https://github.com/osmosis-labs/block-sdk (branch `release/v2.x.x`)
- Tag: `v2.1.9-mempool`
- Commit: `fe0ac1af68e4d328a82afc45984a7159b27d4311`
- Upstream: https://github.com/skip-mev/block-sdk

It is licensed under the Apache License, Version 2.0; see `LICENSE` in this
directory and in `x/auction/`.

Changes relative to the source tag are limited to:

- Go import paths rewritten from `github.com/skip-mev/block-sdk/v2/...` to their
  in-repo locations.
- Protobuf `go_package` options updated and Go code regenerated with this
  repository's proto tooling. Proto package names (`sdk.auction.v1`,
  `sdk.proposals.v1`), message names, field numbers,
  amino names, the module name, store key and key prefixes are unchanged.
- Packages not reachable from Osmosis were pruned (free lane, block service,
  build-your-own lane, test app, integration tests, network test suites).
  `app/blocksdk/testutils` (including the free lane in `testutils/free`) is
  retained only to support the ported unit tests.
- The x/auction depinject wiring (`init` registration, `ProvideModule`,
  `Inputs`/`Outputs`) and its app config proto (`sdk.auction.module.v1`,
  `api/sdk/auction/module/v1`) were removed; Osmosis wires the keeper manually.
- Lint fixes that keep behavior: checked type assertions in the priority nonce
  mempool (`mustTxMeta`/`mustTx` panic with an invariant message on an
  impossible state), `IsEmpty` returns an error on an unexpected mempool type,
  `NextSenderTx` returns nil for an empty sender index instead of dereferencing
  a nil element, and `t.Helper()` in a test helper.
- The upstream "Lane Setup" READMEs (default, MEV, free lane) were dropped since
  they document installing the external module; see the upstream repository.

Path mapping:

| Source (`github.com/skip-mev/block-sdk/v2/...`) | In-repo                                  |
| ----------------------------------------------- | ---------------------------------------- |
| `abci`, `abci/checktx`                          | `app/blocksdk/abci`, `.../abci/checktx`  |
| `adapters/signer_extraction_adapter`            | `app/blocksdk/adapters/...`              |
| `block`, `block/...`                            | `app/blocksdk/block`, `.../block/...`    |
| `lanes/base`, `lanes/mev`, `lanes/terminator`   | `app/blocksdk/lanes/...`                 |
| `lanes/free` (tests only)                       | `app/blocksdk/testutils/free`            |
| `testutils`                                     | `app/blocksdk/testutils`                 |
| `x/auction/...`                                 | `x/auction/...`                          |
