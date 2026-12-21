package opts

type PatroniOpts struct {
	Host string
	Port string

	// AuthEnabled turns on the REST API authentication check of the local node.
	AuthEnabled bool
	Username    string
	Password    string
}
