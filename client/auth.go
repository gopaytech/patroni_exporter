package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// The authentication probe is an empty PATCH /config, sent to the local
// Patroni node (--patroni.host and --patroni.port) only.
//
// Patroni checks access (allowlist, client certificate, basic auth) before it
// looks at the request, so the probe is answered with 401 when the credentials
// are missing or wrong. Once access is granted the handler reads the JSON body
// first and answers 400 for an empty one, so nothing is ever changed, whether
// or not authentication is enabled on the node.
const authProbePath = "/config"

// AuthProbeResult is the outcome of an authentication probe.
type AuthProbeResult int

const (
	// AuthProbeInconclusive means the node did not give a usable answer,
	// e.g. 403 from an allowlist, or an unexpected status.
	AuthProbeInconclusive AuthProbeResult = iota
	// AuthRejected means the node answered 401.
	AuthRejected
	// AuthAccepted means the node let the request through the access check.
	AuthAccepted
)

// AuthClient is the part of the client needed to check the REST API
// authentication of the local node. Every call honours the context, so the
// caller can bound the whole check with one deadline.
type AuthClient interface {
	// ProbeAuth sends a side-effect free request to the local node, with or
	// without the configured credentials.
	ProbeAuth(ctx context.Context, withCredentials bool) (AuthProbeResult, error)
}

func (p *patroniClient) ProbeAuth(ctx context.Context, withCredentials bool) (AuthProbeResult, error) {
	if p.hostHasCredentials {
		return AuthProbeInconclusive, errors.New("--patroni.host must not contain credentials: they would be sent with the unauthenticated probe too")
	}
	if withCredentials && (p.username == "" || p.password == "") {
		return AuthProbeInconclusive, errors.New("credentials are not configured")
	}

	req := p.resty.R().SetContext(ctx)
	if withCredentials {
		req.SetBasicAuth(p.username, p.password)
	}
	resp, err := req.Patch(authProbePath)
	if err != nil {
		return AuthProbeInconclusive, err
	}

	switch resp.StatusCode() {
	case http.StatusUnauthorized:
		return AuthRejected, nil
	case http.StatusBadRequest, http.StatusLengthRequired:
		return AuthAccepted, nil
	default:
		return AuthProbeInconclusive, fmt.Errorf("unexpected response status %d", resp.StatusCode())
	}
}
