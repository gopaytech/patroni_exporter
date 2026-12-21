package collector

import (
	"sync"

	"github.com/go-kit/kit/log"
	"github.com/go-kit/kit/log/level"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/gopaytech/patroni_exporter/client"
)

// authCollector verifies that the Patroni REST API authentication is enabled
// and uses the same credentials on every member of the cluster.
//
// It is not registered through init(): it only makes sense, and only sends
// credentials, when the operator enables --patroni.auth.enabled.
type authCollector struct {
	checkSuccessDesc *prometheus.Desc
	probeSuccessDesc *prometheus.Desc
	enabledDesc      *prometheus.Desc
	validDesc        *prometheus.Desc
	syncedDesc       *prometheus.Desc
	logger           log.Logger
	client           client.AuthClient
}

func NewAuthCollector(client client.AuthClient, logger log.Logger) prometheus.Collector {
	return &authCollector{
		checkSuccessDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth", "check_success"),
			"1 if the cluster member list could be fetched for the authentication check",
			nil, nil),
		probeSuccessDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth_member", "probe_success"),
			"1 if both authentication probes against the member gave a conclusive answer",
			[]string{"member"}, nil),
		enabledDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth_member", "enabled"),
			"1 if REST API authentication is enabled on the member (it rejects unauthenticated requests), 0 if it accepts them",
			[]string{"member"}, nil),
		validDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth_member", "credentials_valid"),
			"1 if the member accepts the configured REST API credentials, 0 if it rejects them",
			[]string{"member"}, nil),
		syncedDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth", "synced"),
			"1 only if every cluster member was verified to enforce authentication and accept the configured credentials",
			nil, nil),
		logger: logger,
		client: client,
	}
}

func (a *authCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- a.checkSuccessDesc
	ch <- a.probeSuccessDesc
	ch <- a.enabledDesc
	ch <- a.validDesc
	ch <- a.syncedDesc
}

type memberAuthState struct {
	name       string
	unauthRes  client.AuthProbeResult
	authRes    client.AuthProbeResult
	unauthDone bool // the unauthenticated probe gave a conclusive answer
	authDone   bool // the authenticated probe gave a conclusive answer
}

func (a *authCollector) probeMember(m client.ClusterMember) memberAuthState {
	state := memberAuthState{name: m.Name}
	logger := log.With(a.logger, "member", m.Name)

	res, err := a.client.ProbeAuth(m, false)
	if err != nil {
		level.Warn(logger).Log("msg", "Unauthenticated probe failed", "err", err)
		return state
	}
	state.unauthRes, state.unauthDone = res, true

	res, err = a.client.ProbeAuth(m, true)
	if err != nil {
		level.Warn(logger).Log("msg", "Authenticated probe failed", "err", err)
		return state
	}
	state.authRes, state.authDone = res, true
	return state
}

func (a *authCollector) Collect(ch chan<- prometheus.Metric) {
	members, err := a.client.GetClusterMembers()
	if err != nil {
		level.Error(a.logger).Log("msg", "Unable to get cluster members from Patroni", "err", err)
		ch <- prometheus.MustNewConstMetric(a.checkSuccessDesc, prometheus.GaugeValue, 0)
		return
	}
	ch <- prometheus.MustNewConstMetric(a.checkSuccessDesc, prometheus.GaugeValue, 1)

	// Members are probed concurrently so one unreachable member does not
	// stretch the scrape by its timeout for every other member.
	states := make([]memberAuthState, len(members))
	var wg sync.WaitGroup
	for i, m := range members {
		wg.Add(1)
		go func(i int, m client.ClusterMember) {
			defer wg.Done()
			states[i] = a.probeMember(m)
		}(i, m)
	}
	wg.Wait()

	synced := len(states) > 0
	for _, s := range states {
		if s.unauthDone {
			ch <- prometheus.MustNewConstMetric(a.enabledDesc, prometheus.GaugeValue, boolToFloat(s.unauthRes == client.AuthRejected), s.name)
		}
		if s.authDone {
			ch <- prometheus.MustNewConstMetric(a.validDesc, prometheus.GaugeValue, boolToFloat(s.authRes == client.AuthAccepted), s.name)
		}
		conclusive := s.unauthDone && s.authDone &&
			s.unauthRes != client.AuthProbeInconclusive && s.authRes != client.AuthProbeInconclusive
		ch <- prometheus.MustNewConstMetric(a.probeSuccessDesc, prometheus.GaugeValue, boolToFloat(conclusive), s.name)

		if !conclusive || s.unauthRes != client.AuthRejected || s.authRes != client.AuthAccepted {
			synced = false
		}
	}
	ch <- prometheus.MustNewConstMetric(a.syncedDesc, prometheus.GaugeValue, boolToFloat(synced))
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
