package main

import (
	"errors"
	"fmt"
	"io/ioutil"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/go-kit/kit/log"
	"github.com/go-kit/kit/log/level"
	"github.com/go-resty/resty/v2"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/common/promlog"
	"github.com/prometheus/common/promlog/flag"
	"github.com/prometheus/common/version"
	"gopkg.in/alecthomas/kingpin.v2"

	"github.com/gopaytech/patroni_exporter/client"
	"github.com/gopaytech/patroni_exporter/collector"
	options "github.com/gopaytech/patroni_exporter/opts"
)

var (
	listenAddress = kingpin.Flag("web.listen-address", "Address to listen on for web interface and telemetry.").Default(":9933").String()
	metricsPath   = kingpin.Flag("web.telemetry-path", "Path under which to expose metrics.").Default("/metrics").String()
	timeout       = kingpin.Flag("patroni.timeout", "Timeout for requests to the Patroni API.").Default("5s").Duration()
	opts          = options.PatroniOpts{}
)

func main() {
	kingpin.Flag("patroni.host", "Patroni host or IP Address").Default("http://localhost").StringVar(&opts.Host)
	kingpin.Flag("patroni.port", "Patroni port").Default("8008").StringVar(&opts.Port)
	kingpin.Flag("patroni.auth.enabled", "Check the Patroni REST API authentication of this node: that it rejects unauthenticated requests and accepts the configured credentials. Run one exporter per node with the same credentials.").BoolVar(&opts.AuthEnabled)
	kingpin.Flag("patroni.auth.username", "Patroni REST API username (restapi.authentication.username).").Envar("PATRONI_EXPORTER_AUTH_USERNAME").StringVar(&opts.Username)
	passwordFile := kingpin.Flag("patroni.auth.password-file", "File containing the Patroni REST API password. Alternatively set PATRONI_EXPORTER_AUTH_PASSWORD.").String()

	promlogConfig := &promlog.Config{}
	flag.AddFlags(kingpin.CommandLine, promlogConfig)
	kingpin.HelpFlag.Short('h')
	kingpin.Parse()
	// The logger must be created after the flags are parsed, otherwise
	// --log.level and --log.format have no effect.
	logger := promlog.New(promlogConfig)

	level.Info(logger).Log("msg", "Starting patroni_exporter", "version", version.Info())
	level.Info(logger).Log("msg", "Build context", "context", version.BuildContext())

	if opts.AuthEnabled {
		if err := opts.Validate(); err != nil {
			level.Error(logger).Log("msg", "Invalid authentication configuration", "err", err)
			os.Exit(1)
		}
		if err := loadPassword(*passwordFile); err != nil {
			level.Error(logger).Log("msg", "Invalid authentication configuration", "err", err)
			os.Exit(1)
		}
		// A warning, not an error, so an existing deployment cannot break.
		if *passwordFile != "" && passwordFileReadableByOthers(*passwordFile) {
			level.Warn(logger).Log("msg", "The password file is readable by other users; restrict it to the exporter, for example chmod 600", "file", *passwordFile)
		}
	}

	if opts.AuthEnabled && sendsCredentialsInClear(opts.Host) {
		level.Warn(logger).Log("msg", "Patroni REST API credentials are sent over plain HTTP to a non-local host; use an https --patroni.host if the network is not trusted")
	}

	httpClient := resty.New()
	httpClient.SetLogger(restyLogger{logger}).SetTimeout(*timeout)
	patroniClient := client.NewPatroniClient(httpClient, opts)
	patroniCollector := collector.NewPatroniCollector(patroniClient, logger)
	prometheus.MustRegister(patroniCollector)
	if opts.AuthEnabled {
		prometheus.MustRegister(collector.NewAuthCollector(patroniClient, logger, *timeout))
	}
	prometheus.MustRegister(version.NewCollector("patroni_exporter"))

	setupHandler()
	level.Info(logger).Log("msg", "Listening on address", "address", *listenAddress)
	if err := http.ListenAndServe(*listenAddress, nil); err != nil {
		level.Error(logger).Log("msg", "Error starting HTTP server", "err", err)
		os.Exit(1)
	}
}

func setupHandler() {
	http.Handle(*metricsPath, promhttp.Handler())
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<html>
		<head><title>Patroni Exporter</title></head>
		<body>
		<h1>Patroni Exporter</h1>
		<p><a href="` + *metricsPath + `">Metrics</a></p>
		</body>
		</html>`))
	})
}

// restyLogger sends the HTTP client's own messages to the exporter logger at
// debug level. Its "Basic Auth in HTTP mode is not secure" warning would
// otherwise be printed unstructured on every probe; it is logged once at
// startup instead.
type restyLogger struct{ logger log.Logger }

func (l restyLogger) Errorf(format string, v ...interface{}) {
	level.Error(l.logger).Log("msg", fmt.Sprintf(format, v...))
}
func (l restyLogger) Warnf(format string, v ...interface{}) {
	level.Debug(l.logger).Log("msg", fmt.Sprintf(format, v...))
}
func (l restyLogger) Debugf(format string, v ...interface{}) {
	level.Debug(l.logger).Log("msg", fmt.Sprintf(format, v...))
}

// passwordFileReadableByOthers reports whether the group or anyone else can
// access the file. It is false when the file cannot be inspected, because
// loading it reports that problem separately.
func passwordFileReadableByOthers(file string) bool {
	fi, err := os.Stat(file)
	return err == nil && fi.Mode().Perm()&0077 != 0
}

// sendsCredentialsInClear reports whether basic auth credentials would travel
// unencrypted over the network, that is plain http to a host other than this machine.
func sendsCredentialsInClear(host string) bool {
	u, err := url.Parse(host)
	if err != nil || u.Scheme != "http" {
		return false
	}
	name := u.Hostname()
	if name == "localhost" {
		return false
	}
	if ip := net.ParseIP(name); ip != nil && ip.IsLoopback() {
		return false
	}
	return true
}

// loadPassword reads the REST API password from the file or, if no file is
// given, from the environment, and checks that credentials are complete.
func loadPassword(file string) error {
	if file != "" {
		b, err := ioutil.ReadFile(file)
		if err != nil {
			return err
		}
		opts.Password = strings.TrimRight(string(b), "\r\n")
	} else {
		opts.Password = os.Getenv("PATRONI_EXPORTER_AUTH_PASSWORD")
	}
	if opts.Username == "" || opts.Password == "" {
		return errors.New("--patroni.auth.enabled requires a username (--patroni.auth.username) and a password (--patroni.auth.password-file or PATRONI_EXPORTER_AUTH_PASSWORD)")
	}
	return nil
}
