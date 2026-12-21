package collector

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kit/kit/log"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"

	"github.com/gopaytech/patroni_exporter/client"
)

type fakeClient struct {
	resp client.PatroniResponse
	err  error
}

func (f fakeClient) GetMetrics() (client.PatroniResponse, error) { return f.resp, f.err }

func newTestCollector(c client.PatroniClient) prometheus.Collector {
	return createPatroniCollectorFactory(c, log.NewNopLogger())
}

func TestCollectSuccess(t *testing.T) {
	resp := client.PatroniResponse{State: "running", Role: "replica"}
	resp.Patroni.Scope = "pg-test"
	resp.Patroni.Version = "3.0.0"

	err := testutil.CollectAndCompare(newTestCollector(fakeClient{resp: resp}), strings.NewReader(`
# HELP patroni_node_up The current status of Patroni service
# TYPE patroni_node_up gauge
patroni_node_up 1
`), "patroni_node_up")
	assert.NoError(t, err)

	err = testutil.CollectAndCompare(newTestCollector(fakeClient{resp: resp}), strings.NewReader(`
# HELP patroni_cluster_node_static The collection of static value as reported by Patroni
# TYPE patroni_cluster_node_static gauge
patroni_cluster_node_static{version="3.0.0"} 1
`), "patroni_cluster_node_static")
	assert.NoError(t, err)
}

func TestCollectOneHotStateAndRole(t *testing.T) {
	resp := client.PatroniResponse{State: "start failed", Role: "master"}
	resp.Patroni.Scope = "pg-test"
	c := newTestCollector(fakeClient{resp: resp})

	assert.Equal(t, len(possiblePatroniState), testutil.CollectAndCount(c, "patroni_cluster_node_state"))
	assert.Equal(t, len(possiblePatroniRole), testutil.CollectAndCount(c, "patroni_cluster_node_role"))

	err := testutil.CollectAndCompare(c, strings.NewReader(`
# HELP patroni_cluster_node_role The current PostgreSQL role of Patroni node
# TYPE patroni_cluster_node_role gauge
patroni_cluster_node_role{role="DEMOTED",scope="pg-test"} 0
patroni_cluster_node_role{role="MASTER",scope="pg-test"} 1
patroni_cluster_node_role{role="PRIMARY",scope="pg-test"} 0
patroni_cluster_node_role{role="REPLICA",scope="pg-test"} 0
patroni_cluster_node_role{role="STANDBY_LEADER",scope="pg-test"} 0
patroni_cluster_node_role{role="UNINITIALIZED",scope="pg-test"} 0
`), "patroni_cluster_node_role")
	assert.NoError(t, err)
}

func TestCollectClientError(t *testing.T) {
	c := newTestCollector(fakeClient{err: errors.New("boom")})
	err := testutil.CollectAndCompare(c, strings.NewReader(`
# HELP patroni_node_up The current status of Patroni service
# TYPE patroni_node_up gauge
patroni_node_up 0
`))
	assert.NoError(t, err)
}

func TestDescribeIncludesAllDescs(t *testing.T) {
	ch := make(chan *prometheus.Desc, 10)
	newTestCollector(fakeClient{}).Describe(ch)
	close(ch)
	n := 0
	for range ch {
		n++
	}
	assert.Equal(t, 4, n)
}
