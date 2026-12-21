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

// authCollector checks the REST API authentication of the node this exporter
// is pointed at, and only that node. Run one exporter per node, all with the
// same credential, and compare the nodes in Prometheus to see whether the
// cluster is consistent.
//
// It is not registered through init(): it only makes sense, and only sends
// credentials, when the operator enables --patroni.auth.enabled.
type authCollector struct {
	probeSuccessDesc *prometheus.Desc
	enabledDesc      *prometheus.Desc
	validDesc        *prometheus.Desc
	logger           log.Logger
	client           client.AuthClient
	deadline         time.Duration
}

// NewAuthCollector returns the collector. Both probes run under one deadline
// (deadline <= 0 means no limit besides the HTTP client timeout), and a probe
// that has not answered by then is inconclusive.
func NewAuthCollector(client client.AuthClient, logger log.Logger, deadline time.Duration) prometheus.Collector {
	return &authCollector{
		probeSuccessDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "node_auth", "probe_success"),
			"1 if both authentication probes against this node gave a conclusive answer",
			nil, nil),
		enabledDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "node_auth", "enabled"),
			"1 if REST API authentication is enabled on this node (it rejects unauthenticated requests), 0 if it accepts them",
			nil, nil),
		validDesc: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "node_auth", "credentials_valid"),
			"1 if this node accepts the configured REST API credentials, 0 if it rejects them. Only meaningful together with patroni_node_auth_enabled: a node with authentication disabled accepts any credential",
			nil, nil),
		logger:   logger,
		client:   client,
		deadline: deadline,
	}
}

func (a *authCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- a.probeSuccessDesc
	ch <- a.enabledDesc
	ch <- a.validDesc
}

func (a *authCollector) probe(ctx context.Context, withCredentials bool) (client.AuthProbeResult, bool) {
	res, err := a.client.ProbeAuth(ctx, withCredentials)
	if err != nil {
		level.Warn(a.logger).Log("msg", "Authentication probe failed", "with_credentials", withCredentials, "err", err)
		return client.AuthProbeInconclusive, false
	}
	return res, true
}

func (a *authCollector) Collect(ch chan<- prometheus.Metric) {
	ctx := context.Background()
	if a.deadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.deadline)
		defer cancel()
	}

	var (
		wg                   sync.WaitGroup
		unauth, auth         client.AuthProbeResult
		unauthDone, authDone bool
	)
	wg.Add(2)
	go func() { defer wg.Done(); unauth, unauthDone = a.probe(ctx, false) }()
	go func() { defer wg.Done(); auth, authDone = a.probe(ctx, true) }()
	wg.Wait()

	// A series is only emitted when its probe gave a conclusive answer, so an
	// unreachable node or a 403 never looks like "auth disabled" or "wrong password".
	unauthOK := unauthDone && unauth != client.AuthProbeInconclusive
	authOK := authDone && auth != client.AuthProbeInconclusive
	if unauthOK {
		ch <- prometheus.MustNewConstMetric(a.enabledDesc, prometheus.GaugeValue, boolToFloat(unauth == client.AuthRejected))
	}
	if authOK {
		ch <- prometheus.MustNewConstMetric(a.validDesc, prometheus.GaugeValue, boolToFloat(auth == client.AuthAccepted))
	}
	ch <- prometheus.MustNewConstMetric(a.probeSuccessDesc, prometheus.GaugeValue, boolToFloat(unauthOK && authOK))
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
