package v33

// CollectHolders exposes collectHolders so tests can check which holders the migration visits.
var CollectHolders = collectHolders

// ParseAddresses and the WBTC lists expose the embedded holder lists.
var (
	ParseAddresses         = parseAddresses
	WBTCUnindexedHolders   = wbtcUnindexedHolders
	WBTCNeverSignedHolders = wbtcNeverSignedHolders
	WBTCLPShareHolders     = wbtcLPShareHolders
)
