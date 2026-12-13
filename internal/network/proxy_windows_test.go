package network

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"golang.org/x/net/http/httpproxy"
)

func TestResolve(t *testing.T) {
	config := settings{"http=plain:80;https=secure:443", "<local>;*.internal;skip.test"}
	for _, test := range []struct {
		address, env, bypass, want string
	}{
		{"https://example.org", "env:8080", "", "http://env:8080"},
		{"https://example.org", "env:8080", "example.org", ""},
		{"https://example.org", "", ".org", ""},
		{"https://example.org", "", "", "http://secure:443"},
		{"http://example.org", "env:8080", "", "http://plain:80"},
		{"https://localhost", "", "", ""},
		{"https://127.0.0.1", "", "", ""},
		{"https://printer", "", "", ""},
		{"https://service.internal", "", "", ""},
		{"https://SKIP.test", "", "", ""},
	} {
		request := httptest.NewRequest("GET", test.address, nil)
		env := httpproxy.Config{HTTPSProxy: test.env, NoProxy: test.bypass}
		proxy, err := resolve(request, env, func(request *http.Request) (*url.URL, error) {
			return config.forURL(request.URL)
		})
		var got string
		if proxy != nil {
			got = proxy.String()
		}
		if err != nil || got != test.want {
			t.Errorf("%+v got %q, %v", test, got, err)
		}
	}
}

func TestProxySwitch(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "NO_PROXY"} {
		t.Setenv(name, "")
	}
	previous := systemProxy
	defer func() { systemProxy = previous }()
	for _, label := range []string{"first", "second"} {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Proxy-Name", label)
		}))
		defer server.Close()
		systemProxy = func(*http.Request) (*url.URL, error) { return url.Parse(server.URL) }
		request, err := http.NewRequest("GET", "http://example.invalid", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if got := response.Header.Get("Proxy-Name"); got != label {
			t.Fatalf("got %q, want %q", got, label)
		}
	}
}

func TestAutomatic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
		fmt.Fprint(writer, `function FindProxyForURL(url, host) {
			return host == "direct.test" ? "DIRECT" : "PROXY 127.0.0.1:8080";
		}`)
	}))
	defer server.Close()
	for host, want := range map[string]string{"direct.test": "", "proxy.test": "127.0.0.1:8080"} {
		proxy, ok := automatic("https://"+host, server.URL+"/proxy.pac", false)
		if !ok || proxy.proxy != want {
			t.Errorf("%s got %+v, success %v, want %q", host, proxy, ok, want)
		}
	}
}
