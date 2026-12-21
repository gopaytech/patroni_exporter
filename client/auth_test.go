package client_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/client"
	"github.com/gopaytech/patroni_exporter/opts"
)

var ctx = context.Background()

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

	members, err := c.GetClusterMembers(ctx)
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

	_, err := c.GetClusterMembers(ctx)
	assert.Error(t, err)
}

func TestProbeAuth(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, m, false)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)

	res, err = c.ProbeAuth(ctx, m, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthAccepted, res)
}

func TestProbeAuthWrongPassword(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "wrong"})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:8008/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, m, true)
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
		res, err := c.ProbeAuth(ctx, m, true)
		assert.Equal(t, want, res, "status %d", status)
		assert.Equal(t, want == client.AuthProbeInconclusive, err != nil, "status %d", status)
		done()
	}
}

func TestProbeAuthRequiresCredentials(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{})
	defer done()
	m := client.ClusterMember{Name: "node-1", APIURL: "http://10.0.0.1:8008/patroni"}

	res, err := c.ProbeAuth(ctx, m, true)
	assert.Error(t, err)
	assert.Equal(t, client.AuthProbeInconclusive, res)
}

func TestProbeAuthInvalidURL(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	for _, u := range []string{"", "10.0.0.1:8008", "ftp://10.0.0.1/patroni", "http://"} {
		_, err := c.ProbeAuth(ctx, client.ClusterMember{Name: "n", APIURL: u}, false)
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

	_, err := c.ProbeAuth(ctx, m, false)
	assert.NoError(t, err)
	assert.False(t, sawAuthHeader)
}

func TestProbeAuthSkipsMembersOnAnotherSchemeOrPort(t *testing.T) {
	for _, apiURL := range []string{
		"http://evil.example.com:9999/patroni", // another port
		"https://10.0.0.1:8008/patroni",        // another scheme
		"http://10.0.0.1/patroni",              // default port 80
	} {
		c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
		requests := 0
		httpmock.RegisterNoResponder(func(*http.Request) (*http.Response, error) {
			requests++
			return httpmock.NewStringResponse(401, ""), nil
		})
		for _, withCreds := range []bool{false, true} {
			res, err := c.ProbeAuth(ctx, client.ClusterMember{Name: "n", APIURL: apiURL}, withCreds)
			assert.Error(t, err, apiURL)
			assert.Contains(t, err.Error(), "allow-any-member-endpoint")
			assert.Equal(t, client.AuthProbeInconclusive, res, apiURL)
		}
		assert.Equal(t, 0, requests, "no request, with or without credentials, may be sent to %s", apiURL)
		done()
	}
}

func TestProbeAuthAllowAnyMemberEndpoint(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p", AllowAnyMemberEndpoint: true})
	defer done()
	httpmock.RegisterResponder("PATCH", "http://10.0.0.1:9999/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, client.ClusterMember{Name: "n", APIURL: "http://10.0.0.1:9999/patroni"}, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthAccepted, res)
}

func TestProbeAuthAllowsDefaultPortWhenConfigured(t *testing.T) {
	httpClient := resty.New()
	httpmock.ActivateNonDefault(httpClient.GetClient())
	defer httpmock.DeactivateAndReset()
	c := client.NewPatroniClient(httpClient, opts.PatroniOpts{Host: "https://localhost", Port: "443", AuthEnabled: true, Username: "u", Password: "p"})
	httpmock.RegisterResponder("PATCH", "https://10.0.0.1/config", basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, client.ClusterMember{Name: "n", APIURL: "https://10.0.0.1/patroni"}, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthAccepted, res)
}

func TestProbeAuthHonoursContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	httpClient := resty.New() // no client timeout: only the context may stop the request
	c := client.NewPatroniClient(httpClient, opts.PatroniOpts{Host: "http://127.0.0.1", Port: srv.Listener.Addr().String()[len("127.0.0.1:"):], AuthEnabled: true, Username: "u", Password: "p"})

	deadline, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := c.ProbeAuth(deadline, client.ClusterMember{Name: "slow", APIURL: srv.URL + "/patroni"}, false)

	assert.Error(t, err)
	assert.Equal(t, client.AuthProbeInconclusive, res)
	assert.Less(t, int64(time.Since(start)), int64(2*time.Second))

	_, err = c.GetClusterMembers(deadline)
	assert.Error(t, err)
}
