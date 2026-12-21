package collector

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kit/kit/log"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/client"
)

type probeKey struct {
	member string
	creds  bool
}

type fakeAuthClient struct {
	members    []client.ClusterMember
	membersErr error
	results    map[probeKey]client.AuthProbeResult
	errs       map[probeKey]error
}

func (f fakeAuthClient) GetClusterMembers() ([]client.ClusterMember, error) {
	return f.members, f.membersErr
}

func (f fakeAuthClient) ProbeAuth(m client.ClusterMember, creds bool) (client.AuthProbeResult, error) {
	k := probeKey{m.Name, creds}
	if err := f.errs[k]; err != nil {
		return client.AuthProbeInconclusive, err
	}
	return f.results[k], nil
}

func members(names ...string) []client.ClusterMember {
	var ms []client.ClusterMember
	for _, n := range names {
		ms = append(ms, client.ClusterMember{Name: n, APIURL: "http://" + n + ":8008/patroni"})
	}
	return ms
}

func expect(t *testing.T, f fakeAuthClient, want string, names ...string) {
	t.Helper()
	err := testutil.CollectAndCompare(NewAuthCollector(f, log.NewNopLogger()), strings.NewReader(want), names...)
	assert.NoError(t, err)
}

func TestAuthSynced(t *testing.T) {
	f := fakeAuthClient{
		members: members("a", "b"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthRejected, {"a", true}: client.AuthAccepted,
			{"b", false}: client.AuthRejected, {"b", true}: client.AuthAccepted,
		},
	}
	expect(t, f, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 1
`, "patroni_cluster_auth_synced")
}

func TestAuthPasswordMismatch(t *testing.T) {
	f := fakeAuthClient{
		members: members("a", "b"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthRejected, {"a", true}: client.AuthAccepted,
			{"b", false}: client.AuthRejected, {"b", true}: client.AuthRejected,
		},
	}
	expect(t, f, `
# HELP patroni_cluster_auth_member_credentials_valid 1 if the member accepts the configured REST API credentials, 0 if it rejects them
# TYPE patroni_cluster_auth_member_credentials_valid gauge
patroni_cluster_auth_member_credentials_valid{member="a"} 1
patroni_cluster_auth_member_credentials_valid{member="b"} 0
`, "patroni_cluster_auth_member_credentials_valid")
	expect(t, f, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}

func TestAuthDisabledOnOneMember(t *testing.T) {
	f := fakeAuthClient{
		members: members("a", "b"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthRejected, {"a", true}: client.AuthAccepted,
			{"b", false}: client.AuthAccepted, {"b", true}: client.AuthAccepted,
		},
	}
	expect(t, f, `
# HELP patroni_cluster_auth_member_enabled 1 if REST API authentication is enabled on the member (it rejects unauthenticated requests), 0 if it accepts them
# TYPE patroni_cluster_auth_member_enabled gauge
patroni_cluster_auth_member_enabled{member="a"} 1
patroni_cluster_auth_member_enabled{member="b"} 0
`, "patroni_cluster_auth_member_enabled")
	expect(t, f, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}

func TestAuthUnreachableMemberIsNotCountedAsMismatch(t *testing.T) {
	f := fakeAuthClient{
		members: members("a", "b"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthRejected, {"a", true}: client.AuthAccepted,
		},
		errs: map[probeKey]error{{"b", false}: errors.New("connection refused")},
	}
	expect(t, f, `
# HELP patroni_cluster_auth_member_probe_success 1 if both authentication probes against the member gave a conclusive answer
# TYPE patroni_cluster_auth_member_probe_success gauge
patroni_cluster_auth_member_probe_success{member="a"} 1
patroni_cluster_auth_member_probe_success{member="b"} 0
`, "patroni_cluster_auth_member_probe_success")
	// No verdict series for the unreachable member, and the cluster is not reported as synced.
	assert.Equal(t, 1, testutil.CollectAndCount(NewAuthCollector(f, log.NewNopLogger()), "patroni_cluster_auth_member_enabled"))
	assert.Equal(t, 1, testutil.CollectAndCount(NewAuthCollector(f, log.NewNopLogger()), "patroni_cluster_auth_member_credentials_valid"))
	expect(t, f, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}

func TestAuthInconclusiveProbe(t *testing.T) {
	f := fakeAuthClient{
		members: members("a"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthProbeInconclusive, {"a", true}: client.AuthProbeInconclusive,
		},
	}
	expect(t, f, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}

func TestAuthMembersUnavailable(t *testing.T) {
	f := fakeAuthClient{membersErr: errors.New("boom")}
	expect(t, f, `
# HELP patroni_cluster_auth_check_success 1 if the cluster member list could be fetched for the authentication check
# TYPE patroni_cluster_auth_check_success gauge
patroni_cluster_auth_check_success 0
`, "patroni_cluster_auth_check_success")
	assert.Equal(t, 0, testutil.CollectAndCount(NewAuthCollector(f, log.NewNopLogger()), "patroni_cluster_auth_synced"))
}

func TestAuthNoMembersIsNotSynced(t *testing.T) {
	expect(t, fakeAuthClient{}, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}
