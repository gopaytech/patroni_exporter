package client

import (
	"context"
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
// credentials are consistent across the cluster. Every call honours the
// context, so the caller can bound a whole check with one deadline.
type AuthClient interface {
	GetClusterMembers(ctx context.Context) ([]ClusterMember, error)
	// ProbeAuth sends a side-effect free request to the member, with or
	// without the configured credentials.
	ProbeAuth(ctx context.Context, member ClusterMember, withCredentials bool) (AuthProbeResult, error)
}

func (p *patroniClient) GetClusterMembers(ctx context.Context) ([]ClusterMember, error) {
	resp, err := p.resty.R().SetContext(ctx).Get("/cluster")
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

// checkMemberEndpoint refuses to probe a member whose scheme or port differ
// from the Patroni endpoint the operator configured (--patroni.host and
// --patroni.port), unless --patroni.auth.allow-any-member-endpoint is set.
//
// api_url comes from the DCS, so whoever can write there could otherwise point
// a member at a host of their choosing and receive the REST API password.
// This does not stop a host on the same port, so it narrows the exposure
// rather than removing it.
func (p *patroniClient) checkMemberEndpoint(u *url.URL, member string) error {
	if p.allowAnyMemberEndpoint {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if u.Scheme != p.scheme || port != p.port {
		return fmt.Errorf("api_url of member %q has scheme %q and port %q, which differ from --patroni.host and --patroni.port; skipping it (use --patroni.auth.allow-any-member-endpoint to probe it anyway)", member, u.Scheme, port)
	}
	return nil
}

func (p *patroniClient) ProbeAuth(ctx context.Context, member ClusterMember, withCredentials bool) (AuthProbeResult, error) {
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
	if err := p.checkMemberEndpoint(u, member.Name); err != nil {
		return AuthProbeInconclusive, err
	}
	u.User, u.Path, u.RawPath, u.RawQuery, u.Fragment = nil, authProbePath, "", "", ""

	req := p.resty.R().SetContext(ctx)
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
