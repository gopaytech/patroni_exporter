package collector

import (
	"context"
	"sync"
	"time"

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
//
// The check sends two requests to every member, and every unauthenticated one
// is a deliberate 401 that Patroni may log. The result is therefore cached for
// "interval", and a whole check (member list plus all probes) runs under a
// single "deadline", so it can never stretch a scrape past it.
type authCollector struct {
	checkSuccessDesc *prometheus.Desc
	lastCheckDesc    *prometheus.Desc
	probeSuccessDesc *prometheus.Desc
	enabledDesc      *prometheus.Desc
	validDesc        *prometheus.Desc
	syncedDesc       *prometheus.Desc
	logger           log.Logger
	client           client.AuthClient
	interval         time.Duration
	deadline         time.Duration
	now              func() time.Time

	mu    sync.Mutex
	cache *authResult
}

type authResult struct {
	checkedAt time.Time
	states    []memberAuthState
}

// NewAuthCollector returns the collector. A check younger than interval is
// reused (interval <= 0 checks on every scrape), and a check that is not done
// after deadline counts as inconclusive for the members still pending
// (deadline <= 0 means no limit besides the HTTP client timeout).
func NewAuthCollector(client client.AuthClient, logger log.Logger, interval, deadline time.Duration) prometheus.Collector {
	return &authCollector{
		checkSuccessDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth", "check_success"),
			"1 if the cluster member list could be fetched for the authentication check",
			nil, nil),
		lastCheckDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "cluster_auth", "last_check_timestamp_seconds"),
			"Unix time of the last authentication check against the cluster members. The check is cached, so this can be older than the scrape",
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
		logger:   logger,
		client:   client,
		interval: interval,
		deadline: deadline,
		now:      time.Now,
	}
}

func (a *authCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- a.checkSuccessDesc
	ch <- a.lastCheckDesc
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

func (a *authCollector) probeMember(ctx context.Context, m client.ClusterMember) memberAuthState {
	state := memberAuthState{name: m.Name}
	logger := log.With(a.logger, "member", m.Name)

	res, err := a.client.ProbeAuth(ctx, m, false)
	if err != nil {
		level.Warn(logger).Log("msg", "Unauthenticated probe failed", "err", err)
		return state
	}
	state.unauthRes, state.unauthDone = res, true

	res, err = a.client.ProbeAuth(ctx, m, true)
	if err != nil {
		level.Warn(logger).Log("msg", "Authenticated probe failed", "err", err)
		return state
	}
	state.authRes, state.authDone = res, true
	return state
}

// check runs one complete check under a single deadline. It returns an error
// only when the member list is unavailable; unreachable members are reported
// as inconclusive instead.
func (a *authCollector) check() (*authResult, error) {
	ctx := context.Background()
	if a.deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.deadline)
		defer cancel()
	}

	members, err := a.client.GetClusterMembers(ctx)
	if err != nil {
		return nil, err
	}

	// Members are probed concurrently so one slow member does not delay the others.
	states := make([]memberAuthState, len(members))
	var wg sync.WaitGroup
	for i, m := range members {
		wg.Add(1)
		go func(i int, m client.ClusterMember) {
			defer wg.Done()
			states[i] = a.probeMember(ctx, m)
		}(i, m)
	}
	wg.Wait()

	return &authResult{checkedAt: a.now(), states: states}, nil
}

// result returns the cached check while it is fresh, and runs a new one
// otherwise. Concurrent scrapes wait for the check in progress instead of
// starting another. A failed check is never cached, so it is retried on the
// next scrape.
func (a *authCollector) result() (*authResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cache != nil && a.interval > 0 && a.now().Sub(a.cache.checkedAt) < a.interval {
		return a.cache, nil
	}
	res, err := a.check()
	if err != nil {
		a.cache = nil
		return nil, err
	}
	a.cache = res
	return res, nil
}

func (a *authCollector) Collect(ch chan<- prometheus.Metric) {
	res, err := a.result()
	if err != nil {
		level.Error(a.logger).Log("msg", "Unable to get cluster members from Patroni", "err", err)
		ch <- prometheus.MustNewConstMetric(a.checkSuccessDesc, prometheus.GaugeValue, 0)
		return
	}
	ch <- prometheus.MustNewConstMetric(a.checkSuccessDesc, prometheus.GaugeValue, 1)
	ch <- prometheus.MustNewConstMetric(a.lastCheckDesc, prometheus.GaugeValue, float64(res.checkedAt.UnixNano())/1e9)

	synced := len(res.states) > 0
	for _, s := range res.states {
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
