package opts

type PatroniOpts struct {
	Host string
	Port string

	// AuthEnabled turns on the REST API authentication consistency check.
	AuthEnabled bool
	Username    string
	Password    string

	// AllowAnyMemberEndpoint lets the auth check probe member api_urls whose
	// scheme or port differ from the local Patroni endpoint (Host and Port).
	// By default such members are skipped, so credentials are never sent to an
	// endpoint the operator did not configure.
	AllowAnyMemberEndpoint bool
}
