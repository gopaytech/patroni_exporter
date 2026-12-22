package opts_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/opts"
)

func TestValidateRejectsCredentialsInHostWhenAuthIsEnabled(t *testing.T) {
	for _, host := range []string{"http://u:p@localhost", "https://user@db1.internal", "http://:p@127.0.0.1"} {
		err := opts.PatroniOpts{Host: host, AuthEnabled: true}.Validate()
		assert.Error(t, err, host)
		assert.NotContains(t, err.Error(), "u:p@", "the error must not echo the host")
		assert.NotContains(t, err.Error(), host)
	}
}

func TestValidateAcceptsPlainHosts(t *testing.T) {
	for _, host := range []string{"http://localhost", "https://db1.internal", "http://127.0.0.1", "localhost"} {
		assert.NoError(t, opts.PatroniOpts{Host: host, AuthEnabled: true}.Validate(), host)
	}
}

// Without the auth check no probe is sent, so the host is left alone.
func TestValidateIgnoresHostWhenAuthIsDisabled(t *testing.T) {
	assert.NoError(t, opts.PatroniOpts{Host: "http://u:p@localhost"}.Validate())
}

func TestValidateDoesNotEchoAnUnparsableHost(t *testing.T) {
	err := opts.PatroniOpts{Host: "http://u:p@bad host%zz", AuthEnabled: true}.Validate()
	assert.Error(t, err)
	assert.NotContains(t, err.Error(), "u:p")
}
