package collector

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kit/kit/log"
	"github.com/prometheus/client_golang/prometheus"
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

func (f fakeAuthClient) GetClusterMembers(context.Context) ([]client.ClusterMember, error) {
	return f.members, f.membersErr
}

func (f fakeAuthClient) ProbeAuth(_ context.Context, m client.ClusterMember, creds bool) (client.AuthProbeResult, error) {
	k := probeKey{m.Name, creds}
	if err := f.errs[k]; err != nil {
		return client.AuthProbeInconclusive, err
	}
	return f.results[k], nil
}

// newAuth builds a collector that checks on every scrape and has no deadline.
func newAuth(c client.AuthClient) prometheus.Collector {
	return NewAuthCollector(c, log.NewNopLogger(), 0, 0)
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
	err := testutil.CollectAndCompare(newAuth(f), strings.NewReader(want), names...)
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
	assert.Equal(t, 1, testutil.CollectAndCount(newAuth(f), "patroni_cluster_auth_member_enabled"))
	assert.Equal(t, 1, testutil.CollectAndCount(newAuth(f), "patroni_cluster_auth_member_credentials_valid"))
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
	assert.Equal(t, 0, testutil.CollectAndCount(newAuth(f), "patroni_cluster_auth_synced"))
}

func TestAuthNoMembersIsNotSynced(t *testing.T) {
	expect(t, fakeAuthClient{}, `
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`, "patroni_cluster_auth_synced")
}

// countingClient counts the calls it receives, to show what is cached.
type countingClient struct {
	fakeAuthClient
	listCalls  int32
	probeCalls int32
	failList   int32 // while non-zero, GetClusterMembers fails
}

func (c *countingClient) GetClusterMembers(ctx context.Context) ([]client.ClusterMember, error) {
	atomic.AddInt32(&c.listCalls, 1)
	if atomic.LoadInt32(&c.failList) != 0 {
		return nil, errors.New("boom")
	}
	return c.fakeAuthClient.GetClusterMembers(ctx)
}

func (c *countingClient) ProbeAuth(ctx context.Context, m client.ClusterMember, creds bool) (client.AuthProbeResult, error) {
	atomic.AddInt32(&c.probeCalls, 1)
	return c.fakeAuthClient.ProbeAuth(ctx, m, creds)
}

func syncedClient() *countingClient {
	return &countingClient{fakeAuthClient: fakeAuthClient{
		members: members("a", "b"),
		results: map[probeKey]client.AuthProbeResult{
			{"a", false}: client.AuthRejected, {"a", true}: client.AuthAccepted,
			{"b", false}: client.AuthRejected, {"b", true}: client.AuthAccepted,
		},
	}}
}

func TestAuthResultIsCachedForTheInterval(t *testing.T) {
	cc := syncedClient()
	col := NewAuthCollector(cc, log.NewNopLogger(), time.Minute, 0).(*authCollector)
	now := time.Unix(1_700_000_000, 0)
	col.now = func() time.Time { return now }

	for i := 0; i < 5; i++ { // five scrapes within the interval
		assert.Equal(t, 1, testutil.CollectAndCount(col, "patroni_cluster_auth_synced"))
		now = now.Add(10 * time.Second)
	}
	assert.Equal(t, int32(1), atomic.LoadInt32(&cc.listCalls), "one check for the five scrapes")
	assert.Equal(t, int32(4), atomic.LoadInt32(&cc.probeCalls), "2 probes for each of the 2 members, once")

	now = now.Add(time.Minute) // interval over
	assert.Equal(t, 1, testutil.CollectAndCount(col, "patroni_cluster_auth_synced"))
	assert.Equal(t, int32(2), atomic.LoadInt32(&cc.listCalls))
	assert.Equal(t, int32(8), atomic.LoadInt32(&cc.probeCalls))
}

func TestAuthIntervalZeroChecksEveryScrape(t *testing.T) {
	cc := syncedClient()
	col := newAuth(cc)
	for i := 0; i < 3; i++ {
		testutil.CollectAndCount(col, "patroni_cluster_auth_synced")
	}
	assert.Equal(t, int32(3), atomic.LoadInt32(&cc.listCalls))
	assert.Equal(t, int32(12), atomic.LoadInt32(&cc.probeCalls))
}

func TestAuthFailedCheckIsNotCached(t *testing.T) {
	cc := syncedClient()
	atomic.StoreInt32(&cc.failList, 1)
	col := NewAuthCollector(cc, log.NewNopLogger(), time.Minute, 0)

	assert.Equal(t, 0, testutil.CollectAndCount(col, "patroni_cluster_auth_synced"))
	atomic.StoreInt32(&cc.failList, 0)
	// recovers on the very next scrape, without waiting for the interval
	assert.Equal(t, 1, testutil.CollectAndCount(col, "patroni_cluster_auth_synced"))
}

func TestAuthLastCheckTimestamp(t *testing.T) {
	col := NewAuthCollector(syncedClient(), log.NewNopLogger(), time.Minute, 0).(*authCollector)
	checked := time.Unix(1_700_000_000, 0)
	col.now = func() time.Time { return checked }
	testutil.CollectAndCount(col) // first check

	col.now = func() time.Time { return checked.Add(30 * time.Second) } // still cached
	err := testutil.CollectAndCompare(col, strings.NewReader(`
# HELP patroni_cluster_auth_last_check_timestamp_seconds Unix time of the last authentication check against the cluster members. The check is cached, so this can be older than the scrape
# TYPE patroni_cluster_auth_last_check_timestamp_seconds gauge
patroni_cluster_auth_last_check_timestamp_seconds 1.7e+09
`), "patroni_cluster_auth_last_check_timestamp_seconds")
	assert.NoError(t, err)
}

// blockingClient answers like a cluster whose members never respond: every
// probe waits until the context is done.
type blockingClient struct{ fakeAuthClient }

func (blockingClient) ProbeAuth(ctx context.Context, m client.ClusterMember, creds bool) (client.AuthProbeResult, error) {
	<-ctx.Done()
	return client.AuthProbeInconclusive, ctx.Err()
}

func TestAuthWholeCheckIsBoundedByTheDeadline(t *testing.T) {
	bc := blockingClient{fakeAuthClient{members: members("a", "b", "c")}}
	col := NewAuthCollector(bc, log.NewNopLogger(), 0, 200*time.Millisecond)

	start := time.Now()
	n := testutil.CollectAndCount(col, "patroni_cluster_auth_member_probe_success")
	elapsed := time.Since(start)

	assert.Equal(t, 3, n, "every member is still reported, as inconclusive")
	assert.Less(t, int64(elapsed), int64(2*time.Second), "the check ran past its deadline")
	err := testutil.CollectAndCompare(col, strings.NewReader(`
# HELP patroni_cluster_auth_synced 1 only if every cluster member was verified to enforce authentication and accept the configured credentials
# TYPE patroni_cluster_auth_synced gauge
patroni_cluster_auth_synced 0
`), "patroni_cluster_auth_synced")
	assert.NoError(t, err)
}

func TestAuthDescribe(t *testing.T) {
	ch := make(chan *prometheus.Desc, 10)
	newAuth(fakeAuthClient{}).Describe(ch)
	close(ch)
	n := 0
	for range ch {
		n++
	}
	assert.Equal(t, 6, n)
}
