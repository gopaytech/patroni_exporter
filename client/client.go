package client

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/go-resty/resty/v2"

	"github.com/gopaytech/patroni_exporter/opts"
)

type PatroniClient interface {
	GetMetrics() (PatroniResponse, error)
}

type PatroniField struct {
	Scope   string `json:"scope"`
	Version string `json:"version"`
}

type PatroniResponse struct {
	State   string       `json:"state"`
	Role    string       `json:"role"`
	Patroni PatroniField `json:"patroni"`
}

type patroniClient struct {
	resty    *resty.Client
	username string
	password string

	// hostHasCredentials is set when --patroni.host contains user:password@.
	// Go would then send them as Basic auth on every request, including the
	// probe that must be unauthenticated.
	hostHasCredentials bool
}

func (p *patroniClient) GetMetrics() (PatroniResponse, error) {
	resp, err := p.resty.R().Get("/patroni")
	if err != nil {
		return PatroniResponse{}, err
	}
	if resp.IsError() {
		return PatroniResponse{}, fmt.Errorf("got response status %d", resp.StatusCode())
	}

	var objmap PatroniResponse
	err = json.Unmarshal(resp.Body(), &objmap)
	if err != nil {
		return PatroniResponse{}, err
	}

	return objmap, nil
}

func NewPatroniClient(httpClient *resty.Client, opts opts.PatroniOpts) *patroniClient {
	httpClient.SetHostURL(fmt.Sprintf("%s:%s", opts.Host, opts.Port))
	// Patroni never answers with a redirect. Following one would send the
	// request, and for the auth probe the credentials, to a host the operator
	// did not configure, so a redirect is an error instead.
	httpClient.SetRedirectPolicy(resty.NoRedirectPolicy())
	client := &patroniClient{resty: httpClient}
	if u, err := url.Parse(opts.Host); err == nil && u.User != nil {
		client.hostHasCredentials = true
	}
	if opts.AuthEnabled {
		client.username, client.password = opts.Username, opts.Password
	}
	return client
}
