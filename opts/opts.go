package opts

type PatroniOpts struct {
	Host string
	Port string

	// AuthEnabled turns on the REST API authentication consistency check.
	AuthEnabled bool
	Username    string
	Password    string
}
