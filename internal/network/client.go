package network

import (
	"net/http"
	"net/url"

	"golang.org/x/net/http/httpproxy"
)

var systemProxy = func(*http.Request) (*url.URL, error) { return nil, nil }

var client = newClient()

func newClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(request *http.Request) (*url.URL, error) {
		return resolve(request, *httpproxy.FromEnvironment(), systemProxy)
	}
	return &http.Client{Transport: transport}
}

func Do(request *http.Request) (*http.Response, error) {
	return client.Do(request)
}

func resolve(request *http.Request, config httpproxy.Config, lookup func(*http.Request) (*url.URL, error)) (*url.URL, error) {
	if request.URL.Scheme == "https" && config.HTTPSProxy != "" ||
		request.URL.Scheme == "http" && config.HTTPProxy != "" {
		return config.ProxyFunc()(request.URL)
	}
	bypass := httpproxy.Config{
		HTTPProxy: "http://system.invalid", HTTPSProxy: "http://system.invalid", NoProxy: config.NoProxy,
	}
	if proxy, err := bypass.ProxyFunc()(request.URL); err != nil || proxy == nil {
		return nil, err
	}
	return lookup(request)
}
