package client_test

import (
	"net/http"
	"testing"

	"github.com/go-resty/resty/v2"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/client"
	"github.com/gopaytech/patroni_exporter/opts"
)

const clusterResponse = `{"members":[
 {"name":"node-1","role":"leader","api_url":"http://10.0.0.1:8008/patroni"},
 {"name":"node-2","role":"replica","api_url":"http://10.0.0.2:8008/patroni"}]}`

func newAuthClient(t *testing.T, o opts.PatroniOpts) (client.AuthClient, func()) {
	httpClient := resty.New()
	httpmock.ActivateNonDefault(httpClient.GetClient())
	o.Host, o.Port = PATRONI_HOST, PATRONI_PORT
	return client.NewPatroniClient(httpClient, o), httpmock.DeactivateAndReset
}

// basicAuthGuard mimics Patroni: 401 unless the expected credentials are sent,
// 400 (empty body) once access is granted.
func basicAuthGuard(user, pass string) httpmock.Responder {
	return func(req *http.Request) (*http.Response, error) {
		u, p, ok := req.BasicAuth()
		if !ok || u != user || p != pass {
			return httpmock.NewStringResponse(401, "no auth"), nil
		}
		return httpmock.NewStringResponse(400, "bad request"), nil
	}
}

func TestGetClusterMembers(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{})
	defer done()
	httpmock.RegisterResponder("GET", "http://localhost:8008/cluster", httpmock.NewStringResponder(200, clusterResponse))

	members, err := c.GetClusterMembers()
	assert.NoError(t, err)
	assert.Equal(t, []client.ClusterMember{
		{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"},
		{Name: "node-2", APIURL: "http://10.0.0.2:8008/patroni"},
	}, members)
}

func TestGetClusterMembersError(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{})
	defer done()
	httpmock.RegisterResponder("GET", "http://localhost:8008/cluster", httpmock.NewStringResponder(500, ""))

	_, err := c.GetClusterMembers()
	assert.Error(t, err)
}

func TestProbeAuth(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(m, false)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)

	res, err = c.ProbeAuth(m, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthAccepted, res)
}

func TestProbeAuthWrongPassword(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "wrong"})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(m, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)
}

func TestProbeAuthStatuses(t *testing.T) {
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	for status, want := range map[int]client.AuthProbeResult{
		400: client.AuthAccepted,
		411: client.AuthAccepted,
		502: client.AuthProbeInconclusive,
		401: client.AuthRejected,
		403: client.AuthProbeInconclusive,
		500: client.AuthProbeInconclusive,
	} {
		c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
		httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", httpmock.NewStringResponder(status, ""))
		res, err := c.ProbeAuth(m, true)
		assert.Equal(t, want, res, "status %d", status)
		assert.Equal(t, want == client.AuthProbeInconclusive, err != nil, "status %d", status)
		done()
	}
}

func TestProbeAuthRequiresCredentials(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}

	res, err := c.ProbeAuth(m, true)
	assert.Error(t, err)
	assert.Equal(t, client.AuthProbeInconclusive, res)
}

func TestProbeAuthInvalidURL(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	for _, u := range []string{"", "10.0.0.1:8008", "ftp://10.0.0.1/patroni", "http://"} {
		_, err := c.ProbeAuth(client.ClusterMember{Name: "n", APIURL: u}, false)
		assert.Error(t, err, u)
	}
}

func TestProbeAuthDoesNotSendCredentialsWhenNotAsked(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	var sawAuthHeader bool
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", func(r *http.Request) (*http.Response, error) {
		sawAuthHeader = r.Header.Get("Authorization") != ""
		return httpmock.NewStringResponse(401, ""), nil
	})

	_, err := c.ProbeAuth(m, false)
	assert.NoError(t, err)
	assert.False(t, sawAuthHeader)
}
