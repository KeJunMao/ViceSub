package network

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winHTTP      = windows.NewLazySystemDLL("winhttp.dll")
	getConfig    = winHTTP.NewProc("WinHttpGetIEProxyConfigForCurrentUser")
	openSession  = winHTTP.NewProc("WinHttpOpen")
	closeSession = winHTTP.NewProc("WinHttpCloseHandle")
	getProxy     = winHTTP.NewProc("WinHttpGetProxyForUrl")
	globalFree   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalFree")
)

type userConfig struct {
	autoDetect            uint32
	script, proxy, bypass *uint16
}

type autoOptions struct {
	flags, detect            uint32
	script                   *uint16
	reserved                 uintptr
	reservedFlags, autoLogon uint32
}

type proxyInfo struct {
	access        uint32
	proxy, bypass *uint16
}

func init() {
	systemProxy = windowsProxy
}

func takeString(value *uint16) string {
	if value == nil {
		return ""
	}
	defer globalFree.Call(uintptr(unsafe.Pointer(value)))
	return windows.UTF16PtrToString(value)
}

type settings struct {
	proxy, bypass string
}

func windowsProxy(request *http.Request) (*url.URL, error) {
	var config userConfig
	if ok, _, _ := getConfig.Call(uintptr(unsafe.Pointer(&config))); ok == 0 {
		return nil, nil
	}
	manual := settings{takeString(config.proxy), takeString(config.bypass)}
	script := takeString(config.script)
	detect := config.autoDetect != 0
	if script == "" && !detect {
		return manual.forURL(request.URL)
	}
	target := request.URL.String()
	result := make(chan settings, 1)
	go func() {
		if proxy, ok := automatic(target, script, detect); ok {
			result <- proxy
		} else {
			result <- manual
		}
	}()
	select {
	case <-request.Context().Done():
		return nil, request.Context().Err()
	case proxy := <-result:
		return proxy.forURL(request.URL)
	}
}

func automatic(target, script string, detect bool) (settings, bool) {
	const (
		noProxy    = 1
		autoDetect = 1
		configURL  = 2
		dhcpAndDNS = 3
	)
	session, _, _ := openSession.Call(0, noProxy, 0, 0, 0)
	if session == 0 {
		return settings{}, false
	}
	defer closeSession.Call(session)
	var options autoOptions
	if script != "" {
		options.flags = configURL
		options.script, _ = windows.UTF16PtrFromString(script)
	}
	if detect {
		options.flags |= autoDetect
		options.detect = dhcpAndDNS
	}
	address, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return settings{}, false
	}
	var info proxyInfo
	ok, _, _ := getProxy.Call(session, uintptr(unsafe.Pointer(address)), uintptr(unsafe.Pointer(&options)), uintptr(unsafe.Pointer(&info)))
	return settings{takeString(info.proxy), takeString(info.bypass)}, ok != 0
}

func entries(list string) []string {
	return strings.FieldsFunc(list, func(char rune) bool {
		return char == ';' || char == ' ' || char == '\t' || char == ','
	})
}

func (config settings) forURL(target *url.URL) (*url.URL, error) {
	host := strings.ToLower(target.Hostname())
	for _, pattern := range entries(strings.ToLower(config.bypass)) {
		if pattern == "<local>" && !strings.ContainsAny(host, ".:") {
			return nil, nil
		}
		if pattern == host || pattern == strings.ToLower(target.Host) {
			return nil, nil
		}
		if match, _ := path.Match(pattern, host); match {
			return nil, nil
		}
	}
	for _, entry := range entries(config.proxy) {
		if scheme, address, found := strings.Cut(entry, "="); found {
			if !strings.EqualFold(scheme, target.Scheme) {
				continue
			}
			entry = address
		}
		if !strings.Contains(entry, "://") {
			entry = "http://" + entry
		}
		proxy, err := url.Parse(entry)
		if err != nil || proxy.Hostname() == "" {
			return nil, fmt.Errorf("Windows 代理地址无效")
		}
		return proxy, nil
	}
	return nil, nil
}
