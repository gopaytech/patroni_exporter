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

const probeURL = "http://localhost:8008/config"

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

func TestProbeAuth(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	httpmock.RegisterResponder("PATCH", probeURL, basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, false)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)

	res, err = c.ProbeAuth(ctx, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthAccepted, res)
}

func TestProbeAuthWrongPassword(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "wrong"})
	defer done()
	httpmock.RegisterResponder("PATCH", probeURL, basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)
}

func TestProbeAuthWrongUsername(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "other", Password: "p"})
	defer done()
	httpmock.RegisterResponder("PATCH", probeURL, basicAuthGuard("u", "p"))

	res, err := c.ProbeAuth(ctx, true)
	assert.NoError(t, err)
	assert.Equal(t, client.AuthRejected, res)
}

func TestProbeAuthStatuses(t *testing.T) {
	for status, want := range map[int]client.AuthProbeResult{
		400: client.AuthAccepted,
		411: client.AuthAccepted,
		401: client.AuthRejected,
		403: client.AuthProbeInconclusive,
		500: client.AuthProbeInconclusive,
		502: client.AuthProbeInconclusive,
	} {
		c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
		httpmock.RegisterResponder("PATCH", probeURL, httpmock.NewStringResponder(status, ""))
		res, err := c.ProbeAuth(ctx, true)
		assert.Equal(t, want, res, "status %d", status)
		assert.Equal(t, want == client.AuthProbeInconclusive, err != nil, "status %d", status)
		done()
	}
}

func TestProbeAuthRequiresCredentials(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{})
	defer done()

	res, err := c.ProbeAuth(ctx, true)
	assert.Error(t, err)
	assert.Equal(t, client.AuthProbeInconclusive, res)
}

func TestProbeAuthDoesNotSendCredentialsWhenNotAsked(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	var sawAuthHeader bool
	httpmock.RegisterResponder("PATCH", probeURL, func(r *http.Request) (*http.Response, error) {
		sawAuthHeader = r.Header.Get("Authorization") != ""
		return httpmock.NewStringResponse(401, ""), nil
	})

	_, err := c.ProbeAuth(ctx, false)
	assert.NoError(t, err)
	assert.False(t, sawAuthHeader)
}

// The probe only ever goes to the configured node: there is no member list and
// no other host involved.
func TestProbeAuthOnlyTalksToTheConfiguredNode(t *testing.T) {
	c, done := newAuthClient(t, opts.PatroniOpts{AuthEnabled: true, Username: "u", Password: "p"})
	defer done()
	httpmock.RegisterResponder("PATCH", probeURL, basicAuthGuard("u", "p"))

	_, _ = c.ProbeAuth(ctx, false)
	_, _ = c.ProbeAuth(ctx, true)

	assert.Equal(t, 2, httpmock.GetTotalCallCount())
	assert.Equal(t, map[string]int{"PATCH " + probeURL: 2}, httpmock.GetCallCountInfo())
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
	res, err := c.ProbeAuth(deadline, false)

	assert.Error(t, err)
	assert.Equal(t, client.AuthProbeInconclusive, res)
	assert.Less(t, int64(time.Since(start)), int64(2*time.Second))
}

// A redirect must never be followed: the probe carries credentials and is a
// PATCH, so following one could send both to a host the operator did not
// configure. Two ports on the same host are used because that is the case Go's
// own "drop Authorization on cross-domain redirects" rule does not cover.
func TestProbeAuthDoesNotFollowRedirects(t *testing.T) {
	for _, code := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		var targetRequests int
		var sawAuthHeader bool
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetRequests++
			sawAuthHeader = sawAuthHeader || r.Header.Get("Authorization") != ""
			w.WriteHeader(http.StatusBadRequest) // what an accepting Patroni answers
		}))
		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/config", code)
		}))

		c := client.NewPatroniClient(resty.New(), opts.PatroniOpts{
			Host: "http://127.0.0.1", Port: redirector.Listener.Addr().String()[len("127.0.0.1:"):],
			AuthEnabled: true, Username: "u", Password: "p",
		})
		for _, withCreds := range []bool{false, true} {
			res, err := c.ProbeAuth(ctx, withCreds)
			assert.Error(t, err, "redirect %d, credentials=%v", code, withCreds)
			assert.Equal(t, client.AuthProbeInconclusive, res, "redirect %d, credentials=%v", code, withCreds)
		}
		assert.Equal(t, 0, targetRequests, "redirect %d was followed", code)
		assert.False(t, sawAuthHeader, "credentials were forwarded by redirect %d", code)
		redirector.Close()
		target.Close()
	}
}

// The same applies to the status and role request: a redirect is an error, not a detour.
func TestGetMetricsDoesNotFollowRedirects(t *testing.T) {
	var targetRequests int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetRequests++ }))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/patroni", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()

	c := client.NewPatroniClient(resty.New(), opts.PatroniOpts{Host: "http://127.0.0.1", Port: redirector.Listener.Addr().String()[len("127.0.0.1:"):]})
	_, err := c.GetMetrics()
	assert.Error(t, err)
	assert.Equal(t, 0, targetRequests)
}

// Go sends the userinfo of a URL as Basic auth on its own. With credentials in
// --patroni.host the "unauthenticated" probe would carry them too, a protected
// node would answer 400, and it would be reported as having auth disabled.
func TestProbeAuthRefusesCredentialsInHost(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized) // a protected node
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	c := client.NewPatroniClient(resty.New(), opts.PatroniOpts{
		Host: "http://u:p@127.0.0.1", Port: srv.Listener.Addr().String()[len("127.0.0.1:"):],
		AuthEnabled: true, Username: "u", Password: "p",
	})
	for _, withCreds := range []bool{false, true} {
		res, err := c.ProbeAuth(ctx, withCreds)
		assert.Error(t, err, "credentials=%v", withCreds)
		assert.Equal(t, client.AuthProbeInconclusive, res, "a protected node must not be reported as unprotected (credentials=%v)", withCreds)
	}
	assert.Equal(t, 0, requests, "nothing may be sent")
}
