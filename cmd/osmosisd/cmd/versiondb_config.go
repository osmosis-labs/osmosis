package cmd

// VersionDBConfig is the [versiondb] section of app.toml.
type VersionDBConfig struct {
	Enable          bool  `mapstructure:"enable"`
	EarliestVersion int64 `mapstructure:"earliest-version"`
}
