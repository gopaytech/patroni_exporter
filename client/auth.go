package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// The authentication probe is an empty PATCH /config.
//
// Patroni checks access (allowlist, client certificate, basic auth) before it
// looks at the request, so the probe is answered with 401 when the credentials
// are missing or wrong. Once access is granted the handler reads the JSON body
// first and answers 400 for an empty one, so nothing is ever changed, whether
// or not authentication is enabled on the member.
//
// PATCH /config is used rather than POST /failsafe because /failsafe skips the
// "allowlist_include_members" check, so with the usual allowlist (127.0.0.1 plus
// cluster members) a probe sent to another member would be answered with 403.
const authProbePath = "/config"

// AuthProbeResult is the outcome of an authentication probe against one member.
type AuthProbeResult int

const (
	// AuthProbeInconclusive means the member did not give a usable answer,
	// e.g. 403 from an allowlist, or an unexpected status.
	AuthProbeInconclusive AuthProbeResult = iota
	// AuthRejected means the member answered 401.
	AuthRejected
	// AuthAccepted means the member let the request through the access check.
	AuthAccepted
)

// ClusterMember is a Patroni cluster member as reported by GET /cluster.
type ClusterMember struct {
	Name   string `json:"name"`
	APIURL string `json:"api_url"`
}

// AuthClient is the part of the client needed to verify that REST API
// credentials are consistent across the cluster.
type AuthClient interface {
	GetClusterMembers() ([]ClusterMember, error)
	// ProbeAuth sends a side-effect free request to the member, with or
	// without the configured credentials.
	ProbeAuth(member ClusterMember, withCredentials bool) (AuthProbeResult, error)
}

func (p *patroniClient) GetClusterMembers() ([]ClusterMember, error) {
	resp, err := p.resty.R().Get("/cluster")
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, fmt.Errorf("got response status %d", resp.StatusCode())
	}

	var body struct {
		Members []ClusterMember `json:"members"`
	}
	if err := json.Unmarshal(resp.Body(), &body); err != nil {
		return nil, err
	}
	return body.Members, nil
}

func (p *patroniClient) ProbeAuth(member ClusterMember, withCredentials bool) (AuthProbeResult, error) {
	if withCredentials && (p.username == "" || p.password == "") {
		return AuthProbeInconclusive, errors.New("credentials are not configured")
	}

	u, err := url.Parse(member.APIURL)
	if err != nil {
		return AuthProbeInconclusive, fmt.Errorf("invalid api_url for member %q", member.Name)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return AuthProbeInconclusive, fmt.Errorf("unsupported api_url for member %q", member.Name)
	}
	u.User, u.Path, u.RawPath, u.RawQuery, u.Fragment = nil, authProbePath, "", "", ""

	req := p.resty.R()
	if withCredentials {
		req.SetBasicAuth(p.username, p.password)
	}
	resp, err := req.Patch(u.String())
	if err != nil {
		return AuthProbeInconclusive, err
	}

	switch resp.StatusCode() {
	case http.StatusUnauthorized:
		return AuthRejected, nil
	case http.StatusBadRequest, http.StatusLengthRequired:
		return AuthAccepted, nil
	default:
		return AuthProbeInconclusive, fmt.Errorf("unexpected response status %d from member %q", resp.StatusCode(), member.Name)
	}
}
