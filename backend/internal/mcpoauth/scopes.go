package mcpoauth

// Scope retains the original subscription-summary grant.
const (
	Scope               = "subscriptions:read"
	DiscoveryRead       = "discovery:read"
	SubscriptionDetails = "subscriptions:details"
	SubscriptionWrite   = "subscriptions:write"
	DownloadRead        = "downloads:read"
	DownloadWrite       = "downloads:write"
	MediaRead           = "media:read"
	MediaWrite          = "media:write"
	DeleteFiles         = "library:delete"
	SettingsRead        = "settings:read"
	SettingsWrite       = "settings:write"
	SystemRead          = "system:read"
)
