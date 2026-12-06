package processing

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ValidAttemptPurpose limits receiver-bound checks to external model boundaries.
func ValidAttemptPurpose(p Purpose) bool {
	return p == PurposeIndexSearch || p == PurposeIndexUpsert || p == PurposeConsolidation
}

// ValidAttemptOrigin accepts only a canonical HTTP(S) origin, with no content,
// path, credentials, query or fragment. Receiver eligibility belongs to the
// source authority; private HTTP deployments remain possible for independent Core.
func ValidAttemptOrigin(origin string) bool {
	if len(origin) == 0 || len(origin) > 2048 {
		return false
	}
	for _, r := range origin {
		if r < 33 || r > 126 {
			return false
		}
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.User != nil || u.Host == "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.ContainsAny(host, "%\\") {
		return false
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
		port = strconv.Itoa(n)
	}
	if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return origin == u.Scheme+"://"+host
}
