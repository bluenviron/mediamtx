package conf

// AuthInternalUser is an user.
type AuthInternalUser struct {
	User          HashableCredential           `json:"user"`
	Pass          HashableCredential           `json:"pass"`
	IPs           IPNetworks                   `json:"ips"`
	SRTPassphrase string                       `json:"srtPassphrase"`
	Permissions   []AuthInternalUserPermission `json:"permissions"`
}
