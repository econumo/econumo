package model

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	ImportBridgeProviderPrefix  = "bridge:"
	ImportBridgesMax            = 10
	ImportProviderSimpleFINName = "SimpleFIN"
)

var (
	importBridgeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{0,31}$`)
	importBridgeIDRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	bridgeDNSNameRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
)

// The address may carry credentials, so the error never names it.
var errInvalidBridgeOrigin = errors.New("invalid address")

type BridgeOrigin struct {
	Scheme string
	Host   string
	Port   int
}

type ImportBridge struct {
	ID, Name string
	Origin   BridgeOrigin
}

func (b ImportBridge) Provider() string {
	return ImportBridgeProvider(b.ID)
}

func ImportBridgeID(name string) (string, bool) {
	if !importBridgeNameRe.MatchString(name) {
		return "", false
	}
	return strings.ReplaceAll(strings.ToLower(name), " ", "-"), true
}

func ValidImportBridgeID(id string) bool {
	return importBridgeIDRe.MatchString(id)
}

func ImportBridgeProvider(id string) string {
	return ImportBridgeProviderPrefix + id
}

func ImportBridgeProviderID(provider string) (string, bool) {
	id, found := strings.CutPrefix(provider, ImportBridgeProviderPrefix)
	if !found || !ValidImportBridgeID(id) {
		return "", false
	}
	return id, true
}

func ParseBridgeOrigin(raw string) (BridgeOrigin, error) {
	// url.Parse drops an empty fragment, so only the raw text shows a bare "#".
	if strings.Contains(raw, "#") {
		return BridgeOrigin{}, errInvalidBridgeOrigin
	}
	u, err := url.Parse(raw)
	if err != nil {
		return BridgeOrigin{}, errInvalidBridgeOrigin
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return BridgeOrigin{}, errInvalidBridgeOrigin
	}
	o, ok := BridgeOriginOf(u)
	if !ok {
		return BridgeOrigin{}, errInvalidBridgeOrigin
	}
	return o, nil
}

func BridgeOriginOf(u *url.URL) (BridgeOrigin, bool) {
	if u == nil {
		return BridgeOrigin{}, false
	}
	scheme := strings.ToLower(u.Scheme)
	var port int
	switch scheme {
	case "http":
		port = 80
	case "https":
		port = 443
	default:
		return BridgeOrigin{}, false
	}
	if strings.HasSuffix(u.Host, ":") {
		return BridgeOrigin{}, false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return BridgeOrigin{}, false
		}
		port = n
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return BridgeOrigin{}, false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return BridgeOrigin{}, false
		}
		host = addr.Unmap().String()
	} else if len(host) > 253 || !bridgeDNSNameRe.MatchString(host) {
		return BridgeOrigin{}, false
	}
	return BridgeOrigin{Scheme: scheme, Host: host, Port: port}, true
}

func (o BridgeOrigin) BaseURL() string {
	return o.Scheme + "://" + o.Authority()
}

// Authority leaves out the scheme's default port so the Host header matches
// what a strict virtual host or reverse proxy expects.
func (o BridgeOrigin) Authority() string {
	if (o.Scheme == "http" && o.Port == 80) || (o.Scheme == "https" && o.Port == 443) {
		if strings.Contains(o.Host, ":") {
			return "[" + o.Host + "]"
		}
		return o.Host
	}
	return net.JoinHostPort(o.Host, strconv.Itoa(o.Port))
}
