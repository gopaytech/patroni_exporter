package opts

import (
	"errors"
	"net/url"
)

type PatroniOpts struct {
	Host string
	Port string

	// AuthEnabled turns on the REST API authentication check of the local node.
	AuthEnabled bool
	Username    string
	Password    string
}

// Validate checks the combination of options. Errors never contain the host,
// because it could hold a password.
func (o PatroniOpts) Validate() error {
	if !o.AuthEnabled {
		return nil
	}
	u, err := url.Parse(o.Host)
	if err != nil {
		return errors.New("--patroni.host is not a valid URL")
	}
	if u.User != nil {
		return errors.New("--patroni.host must not contain credentials (user:password@) when --patroni.auth.enabled is set: the unauthenticated probe would carry them too. Use --patroni.auth.username and --patroni.auth.password-file")
	}
	return nil
}
