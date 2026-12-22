package collector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-kit/kit/log"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/client"
)

type fakeAuthClient struct {
	results map[bool]client.AuthProbeResult // keyed by withCredentials
	errs    map[bool]error
}

func (f fakeAuthClient) ProbeAuth(_ context.Context, withCreds bool) (client.AuthProbeResult, error) {
	if err := f.errs[withCreds]; err != nil {
		return client.AuthProbeInconclusive, err
	}
	return f.results[withCreds], nil
}

func newAuth(c client.AuthClient) prometheus.Collector {
	return NewAuthCollector(c, log.NewNopLogger(), 0)
}

const (
	helpEnabled = "# HELP patroni_node_auth_enabled 1 if REST API authentication is enabled on this node (it rejects unauthenticated requests), 0 if it accepts them\n# TYPE patroni_node_auth_enabled gauge\n"
	helpValid   = "# HELP patroni_node_auth_credentials_valid 1 if this node accepts the configured REST API credentials, 0 if it rejects them. Only meaningful together with patroni_node_auth_enabled: a node with authentication disabled accepts any credential\n# TYPE patroni_node_auth_credentials_valid gauge\n"
	helpProbe   = "# HELP patroni_node_auth_probe_success 1 if both authentication probes against this node gave a conclusive answer\n# TYPE patroni_node_auth_probe_success gauge\n"
)

func expect(t *testing.T, f client.AuthClient, want string, names ...string) {
	t.Helper()
	assert.NoError(t, testutil.CollectAndCompare(newAuth(f), strings.NewReader(want), names...))
}

func TestAuthHealthyNode(t *testing.T) {
	f := fakeAuthClient{results: map[bool]client.AuthProbeResult{false: client.AuthRejected, true: client.AuthAccepted}}
	expect(t, f, helpEnabled+"patroni_node_auth_enabled 1\n"+
		helpValid+"patroni_node_auth_credentials_valid 1\n"+
		helpProbe+"patroni_node_auth_probe_success 1\n")
}

func TestAuthCredentialsDiffer(t *testing.T) {
	f := fakeAuthClient{results: map[bool]client.AuthProbeResult{false: client.AuthRejected, true: client.AuthRejected}}
	expect(t, f, helpEnabled+"patroni_node_auth_enabled 1\n"+
		helpValid+"patroni_node_auth_credentials_valid 0\n"+
		helpProbe+"patroni_node_auth_probe_success 1\n")
}

func TestAuthDisabledOnTheNode(t *testing.T) {
	f := fakeAuthClient{results: map[bool]client.AuthProbeResult{false: client.AuthAccepted, true: client.AuthAccepted}}
	expect(t, f, helpEnabled+"patroni_node_auth_enabled 0\n"+
		helpValid+"patroni_node_auth_credentials_valid 1\n"+
		helpProbe+"patroni_node_auth_probe_success 1\n")
}

// An unreachable node, a 403 or a timeout must never look like "auth disabled"
// or "wrong password": no verdict series, probe_success 0.
func TestAuthInconclusiveGivesNoVerdict(t *testing.T) {
	boom := errors.New("connection refused")
	f := fakeAuthClient{errs: map[bool]error{false: boom, true: boom}}
	expect(t, f, helpProbe+"patroni_node_auth_probe_success 0\n")
	assert.Equal(t, 0, testutil.CollectAndCount(newAuth(f), "patroni_node_auth_enabled"))
	assert.Equal(t, 0, testutil.CollectAndCount(newAuth(f), "patroni_node_auth_credentials_valid"))
}

func TestAuthInconclusiveStatus(t *testing.T) { // e.g. 403 from the allowlist
	f := fakeAuthClient{results: map[bool]client.AuthProbeResult{false: client.AuthProbeInconclusive, true: client.AuthProbeInconclusive}}
	assert.Equal(t, 0, testutil.CollectAndCount(newAuth(f), "patroni_node_auth_enabled"))
	expect(t, f, helpProbe+"patroni_node_auth_probe_success 0\n", "patroni_node_auth_probe_success")
}

func TestAuthOneProbeFails(t *testing.T) {
	f := fakeAuthClient{
		results: map[bool]client.AuthProbeResult{false: client.AuthRejected},
		errs:    map[bool]error{true: errors.New("timeout")},
	}
	expect(t, f, helpEnabled+"patroni_node_auth_enabled 1\n"+
		helpProbe+"patroni_node_auth_probe_success 0\n")
}

// blockingClient answers like a node that never responds.
type blockingClient struct{}

func (blockingClient) ProbeAuth(ctx context.Context, _ bool) (client.AuthProbeResult, error) {
	<-ctx.Done()
	return client.AuthProbeInconclusive, ctx.Err()
}

func TestAuthIsBoundedByTheDeadline(t *testing.T) {
	col := NewAuthCollector(blockingClient{}, log.NewNopLogger(), 200*time.Millisecond)

	start := time.Now()
	n := testutil.CollectAndCount(col, "patroni_node_auth_probe_success")
	elapsed := time.Since(start)

	assert.Equal(t, 1, n)
	assert.Less(t, int64(elapsed), int64(2*time.Second), "the check ran past its deadline")
}

func TestAuthDescribe(t *testing.T) {
	ch := make(chan *prometheus.Desc, 10)
	newAuth(fakeAuthClient{}).Describe(ch)
	close(ch)
	n := 0
	for range ch {
		n++
	}
	assert.Equal(t, 3, n)
}
