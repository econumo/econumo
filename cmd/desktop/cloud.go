package main

import "net/url"

const defaultCloudOrigin = "https://app.econumo.com"

// cloudOriginStamp is set at link time (-X main.cloudOriginStamp=...) for
// builds that point at another Cloud, such as a test environment.
var cloudOriginStamp string

// cloudOrigin is the stamped origin when it is a bare https origin, else the
// default; a malformed stamp must not point the window somewhere odd.
func cloudOrigin() string {
	if cloudOriginStamp == "" {
		return defaultCloudOrigin
	}
	u, err := url.Parse(cloudOriginStamp)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return defaultCloudOrigin
	}
	if o, ok := originOf(cloudOriginStamp); ok {
		return o
	}
	return defaultCloudOrigin
}

func cloudHost() string {
	u, err := url.Parse(cloudOrigin())
	if err != nil {
		return ""
	}
	return u.Host
}
