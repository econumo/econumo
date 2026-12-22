package model

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const validManifestJSON = `{
  "version": 1,
  "name": "Share",
  "names": { "ru": "Поделиться" },
  "description": "Publish a page from your Econumo data.",
  "descriptions": { "ru": "Опубликуйте страницу." },
  "logo": "/static/logo.svg",
  "icon": "share",
  "website": "https://share.econumo.com",
  "permissions": ["read"],
  "page": "/embed"
}`

func manifestWith(field, value string) string {
	m := map[string]string{
		"version":     `1`,
		"name":        `"Share"`,
		"permissions": `["read"]`,
		"page":        `"/embed"`,
	}
	if value == "" {
		delete(m, field)
	} else {
		m[field] = value
	}
	parts := make([]string, 0, len(m))
	for k, v := range m {
		parts = append(parts, `"`+k+`":`+v)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func TestParseAppManifest_Valid(t *testing.T) {
	m, err := ParseAppManifest([]byte(validManifestJSON))
	if err != nil {
		t.Fatalf("ParseAppManifest: %v", err)
	}
	if m.Version != 1 || m.Name != "Share" || !slices.Equal(m.Permissions, []string{"read"}) || m.Page != "/embed" ||
		m.Logo != "/static/logo.svg" || m.Icon != "share" ||
		m.Website != "https://share.econumo.com" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if m.Names["ru"] != "Поделиться" || m.Descriptions["ru"] != "Опубликуйте страницу." {
		t.Fatalf("translations lost: %+v", m)
	}

	// The list is stored in display order, whatever order the app wrote.
	w, err := ParseAppManifest([]byte(manifestWith("permissions", `["notifications","import","write","read"]`)))
	if err != nil || !slices.Equal(w.Permissions, []string{"read", "write", "import", "notifications"}) {
		t.Fatalf("every permission: %+v, %v", w, err)
	}
	if got := w.Asks("https://a.test"); got != (AppPermissions{Origin: "https://a.test", Requested: "import notifications read write"}) {
		t.Fatalf("Asks = %+v", got)
	}
}

func TestParseAppManifest_Refusals(t *testing.T) {
	cases := map[string]string{
		"version 2":            manifestWith("version", `2`),
		"version missing":      manifestWith("version", ""),
		"permissions missing":  manifestWith("permissions", ""),
		"permissions empty":    manifestWith("permissions", `[]`),
		"permissions null":     manifestWith("permissions", `null`),
		"permissions a string": manifestWith("permissions", `"read"`),
		"permission unknown":   manifestWith("permissions", `["read","admin"]`),
		"permission repeated":  manifestWith("permissions", `["read","write","read"]`),
		"permission upper":     manifestWith("permissions", `["read","Write"]`),
		"write without read":   manifestWith("permissions", `["users", "write"]`),
		"permission no read":   manifestWith("permissions", `["write"]`),
		"only the old access":  `{"version":1,"name":"Share","access":"write","page":"/embed"}`,
		"page missing":         manifestWith("page", ""),
		"page relative":        manifestWith("page", `"embed"`),
		"page host":            manifestWith("page", `"//evil.test/x"`),
		"page dotdot":          manifestWith("page", `"/a/../b"`),
		"page escaped dotdot":  manifestWith("page", `"/a/%2e%2e/b"`),
		"page backslash":       manifestWith("page", `"/a\\b"`),
		"page control":         manifestWith("page", `"/a\u0001b"`),
		"page too long":        manifestWith("page", `"/`+strings.Repeat("a", AppPathMax)+`"`),
		"logo host":            manifestWith("logo", `"//evil.test/logo.svg"`),
		"name empty":           manifestWith("name", `""`),
		"name blank":           manifestWith("name", `" \n "`),
		"name too long":        manifestWith("name", `"`+strings.Repeat("я", AppNameMax+1)+`"`),
		"description too long": manifestWith("description", `"`+strings.Repeat("я", AppDescriptionMax+1)+`"`),
		"names ru too long":    manifestWith("names", `{"ru":"`+strings.Repeat("я", AppNameMax+1)+`"}`),
		"descriptions ru long": manifestWith("descriptions", `{"ru":"`+strings.Repeat("я", AppDescriptionMax+1)+`"}`),
		"website http":         manifestWith("website", `"http://evil.test"`),
		"website javascript":   manifestWith("website", `"javascript:alert(1)"`),
		"website userinfo":     manifestWith("website", `"https://u:p@evil.test"`),
		"website no host":      manifestWith("website", `"https:///x"`),
		"array":                `[]`,
		"not json":             `{`,
		"too big":              manifestWith("description", `"`+strings.Repeat("a", AppManifestMaxBytes)+`"`),
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseAppManifest([]byte(doc))
			if !errors.Is(err, ErrAppManifestInvalid) {
				t.Fatalf("err = %v, want ErrAppManifestInvalid", err)
			}
		})
	}

	big := make([]byte, AppManifestMaxBytes+1)
	for i := range big {
		big[i] = ' '
	}
	copy(big, manifestWith("page", `"/embed"`))
	if _, err := ParseAppManifest(big); !errors.Is(err, ErrAppManifestInvalid) {
		t.Fatalf("64 KB + 1 document: err = %v", err)
	}
}

func TestParseAppManifest_AcceptsLoopbackHTTPWebsite(t *testing.T) {
	if _, err := ParseAppManifest([]byte(manifestWith("website", `"http://localhost:9000/about"`))); err != nil {
		t.Fatalf("loopback http website: %v", err)
	}
}

func TestParseAppManifest_WebsiteLengthCap(t *testing.T) {
	base := "https://goals.example.test/"
	fits := base + strings.Repeat("a", AppWebsiteMaxBytes-len(base))
	if _, err := ParseAppManifest([]byte(manifestWith("website", `"`+fits+`"`))); err != nil {
		t.Fatalf("a 2048-byte website: %v", err)
	}
	if _, err := ParseAppManifest([]byte(manifestWith("website", `"`+fits+`a"`))); !errors.Is(err, ErrAppManifestInvalid) {
		t.Fatalf("a 2049-byte website: err = %v", err)
	}
}

func TestParseAppManifest_HTTPWebsiteOnlyWithAllowance(t *testing.T) {
	doc := []byte(manifestWith("website", `"http://192.168.1.5/about"`))
	if _, err := ParseAppManifest(doc); !errors.Is(err, ErrAppManifestInvalid) {
		t.Fatalf("strict: err = %v", err)
	}
	if _, err := ParseAppManifestAllowingHTTP(doc); err != nil {
		t.Fatalf("allowing http: %v", err)
	}
	if _, err := ParseAppManifestAllowingHTTP([]byte(manifestWith("website", `"ftp://h.test/"`))); !errors.Is(err, ErrAppManifestInvalid) {
		t.Fatalf("ftp website: err = %v", err)
	}
}

func TestNormalizeAppOriginAllowingHTTP(t *testing.T) {
	ok := map[string]string{
		"http://192.168.1.5:8206/x": "http://192.168.1.5:8206",
		"http://notes.lan":          "http://notes.lan",
		"HTTP://Notes.LAN:80":       "http://notes.lan",
		"192.168.1.5":               "https://192.168.1.5",
		"https://h.test":            "https://h.test",
	}
	for in, want := range ok {
		got, err := NormalizeAppOriginAllowingHTTP(in)
		if err != nil || got != want {
			t.Errorf("NormalizeAppOriginAllowingHTTP(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"ftp://h.test", "http://u:p@h.test", "javascript:alert(1)", "http://h_t.test"} {
		if got, err := NormalizeAppOriginAllowingHTTP(in); err == nil {
			t.Errorf("NormalizeAppOriginAllowingHTTP(%q) = %q, want error", in, got)
		}
	}
}

func TestAppOriginNeedsHTTPAllowance(t *testing.T) {
	cases := map[string]bool{
		"https://share.example.test": false,
		"https://8.8.8.8":            false,
		"https://[2606:4700::1111]":  false,
		"http://share.example.test":  true,
		"http://localhost:9000":      true,
		"https://localhost:9000":     true,
		"https://notes.localhost":    true,
		"https://127.0.0.1":          true,
		"https://[::1]":              true,
		"https://10.0.0.2":           true,
		"https://172.16.0.1":         true,
		"https://192.168.1.5:8206":   true,
		"https://169.254.1.1":        true,
		"https://100.64.0.1":         true,
		"https://[fd00::1]":          true,
		"https://[fe80::1]":          true,
		"https://0.0.0.0":            true,
		"https://notes.lan":          false,
		"https://192.0.0.8":          true,
		"https://198.18.0.1":         true,
		"https://240.0.0.1":          true,
		"https://[64:ff9b::a00:1]":   true,
		"https://[::ffff:10.0.0.1]":  true,
		"https://0.0.0.1":            true,
		"https://127.1":              true,
		"https://2130706433":         true,
		"https://0x7f000001":         true,
		"https://notes.lan.":         false,
		"https://app.0x":             true,
		"https://h2o.example":        false,
	}
	for origin, want := range cases {
		if got := AppOriginNeedsHTTPAllowance(origin); got != want {
			t.Errorf("AppOriginNeedsHTTPAllowance(%q) = %v, want %v", origin, got, want)
		}
	}
}

func TestParseAppManifest_DropsUnknownLanguagesAndBadIcon(t *testing.T) {
	doc := manifestWith("names", `{"xx":"X","ru":"Р"}`)
	doc = strings.Replace(doc, "{", `{"icon":"Bad Icon!","descriptions":{"xx":"X","de":"D"},`, 1)
	m, err := ParseAppManifest([]byte(doc))
	if err != nil {
		t.Fatalf("ParseAppManifest: %v", err)
	}
	if len(m.Names) != 1 || m.Names["ru"] != "Р" {
		t.Fatalf("names = %v, want only ru", m.Names)
	}
	if len(m.Descriptions) != 1 || m.Descriptions["de"] != "D" {
		t.Fatalf("descriptions = %v, want only de", m.Descriptions)
	}
	if m.Icon != "" {
		t.Fatalf("icon = %q, want dropped", m.Icon)
	}
}

func TestParseAppManifest_IgnoresUnknownFields(t *testing.T) {
	doc := strings.Replace(manifestWith("page", `"/embed"`), "{", `{"launcher":{},"extra":[1,2],`, 1)
	if _, err := ParseAppManifest([]byte(doc)); err != nil {
		t.Fatalf("unknown fields must be ignored: %v", err)
	}
}

func TestParseAppManifest_CleansText(t *testing.T) {
	m, err := ParseAppManifest([]byte(manifestWith("name", `"  Sh‮are\n "`)))
	if err != nil {
		t.Fatalf("ParseAppManifest: %v", err)
	}
	if m.Name != "Share" {
		t.Fatalf("name = %q, want Share", m.Name)
	}
}

func TestCleanAppText(t *testing.T) {
	if got := CleanAppText(" a​b\u0007c‮\t "); got != "abc" {
		t.Fatalf("CleanAppText = %q", got)
	}
}

func TestValidAppPath(t *testing.T) {
	ok := []string{"/", "/embed", "/embed?x=1#y", "/a/b.c/d", "/embed?next=/a/../b", "/a%20b", "/100%25"}
	for _, p := range ok {
		if !ValidAppPath(p) {
			t.Errorf("ValidAppPath(%q) = false, want true", p)
		}
	}
	bad := []string{"", "x", "//h", "/..", "/a/..", "/../a", "/\\", "/a\tb", "/a‮b", "/%2E%2E", "/a/%2e%2e/b",
		"/a%zz", "https://h.test/x", "/%00", "/a%E2%80%AEb", "/%252e%252e/x", "/a/%252E%252E", "/" + strings.Repeat("a", AppPathMax)}
	for _, p := range bad {
		if ValidAppPath(p) {
			t.Errorf("ValidAppPath(%q) = true, want false", p)
		}
	}
	if !ValidAppPath("/" + strings.Repeat("a", AppPathMax-1)) {
		t.Error("a path of exactly AppPathMax bytes must be valid")
	}
}

func TestNormalizeAppOrigin(t *testing.T) {
	ok := map[string]string{
		"share.example.test":                     "https://share.example.test",
		" share.example.test ":                   "https://share.example.test",
		"HTTPS://Share.Example.Test:443/x?y#z":   "https://share.example.test",
		"https://h.test:8443":                    "https://h.test:8443",
		"http://localhost:9000":                  "http://localhost:9000",
		"http://127.0.0.1":                       "http://127.0.0.1",
		"http://[::1]:8080/x":                    "http://[::1]:8080",
		"http://localhost:80":                    "http://localhost",
		"https://xn--e1a.test":                   "https://xn--e1a.test",
		"localhost:9000":                         "https://localhost:9000",
		"https://share.example.test/embed?x=1#y": "https://share.example.test",
		"https://h.test:0443":                    "https://h.test",
		"https://h.test:08443":                   "https://h.test:8443",
		"http://localhost:080":                   "http://localhost",
		"https://[2001:db8::0001]":               "https://[2001:db8::1]",
		"https://[2001:DB8:0:0::1]:443":          "https://[2001:db8::1]",
		"http://[0:0:0:0:0:0:0:1]":               "http://[::1]",
	}
	for in, want := range ok {
		got, err := NormalizeAppOrigin(in)
		if err != nil || got != want {
			t.Errorf("NormalizeAppOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{"", "   ", "http://h.test", "https://u:p@h.test", "https://u@h.test", "https://п.test", "ftp://h.test",
		"https://", "https://h.test:0", "https://h.test:99999", "https://h.test:x", "https://h_t.test", "https://h..test",
		"javascript:alert(1)", "https://h.test\\@evil.test"}
	for _, in := range bad {
		if got, err := NormalizeAppOrigin(in); err == nil {
			t.Errorf("NormalizeAppOrigin(%q) = %q, want error", in, got)
		}
	}
}

func TestAppLogo_DataURL(t *testing.T) {
	if got := (AppLogo{Type: AppLogoPNG, Data: []byte{1, 2}}).DataURL(); got != "data:image/png;base64,AQI=" {
		t.Fatalf("DataURL = %q", got)
	}
}

func TestInstallCovers(t *testing.T) {
	asks := AppPermissions{Origin: "https://a.test", Requested: "notifications read write"}
	approved := func(requested, granted PermissionSet) *OAuthAppInstall {
		return &OAuthAppInstall{State: AppInstallApproved,
			Approved: &AppPermissions{Origin: "https://a.test", Requested: requested}, Granted: granted}
	}
	for name, c := range map[string]struct {
		in   *OAuthAppInstall
		want bool
	}{
		"granted read write":               {approved("notifications read write", "read write"), true},
		"granted notifications read write": {approved("notifications read write", "notifications read write"), true},
		"granted read":                     {approved("notifications read write", "read"), false},
		"a different requested set":        {approved("read write", "read write"), false},
		"granted an unrequested name":      {approved("notifications read write", "import read write"), false},
		"granted an unknown name":          {approved("notifications read write", "ai read write"), false},
		"another origin": {&OAuthAppInstall{State: AppInstallApproved, Granted: "read write",
			Approved: &AppPermissions{Origin: "https://b.test", Requested: "notifications read write"}}, false},
		"no install":            {nil, false},
		"uninstalled":           {&OAuthAppInstall{State: AppInstallUninstalled}, false},
		"approved, no snapshot": {&OAuthAppInstall{State: AppInstallApproved, Granted: "read write"}, false},
	} {
		if got := c.in.Covers(asks); got != c.want {
			t.Errorf("%s: Covers = %v, want %v", name, got, c.want)
		}
	}
	// A stored manifest whose list does not parse asks for nothing; no approval covers it.
	empty := AppManifest{Permissions: []string{"read", "admin"}}.Asks("https://a.test")
	if empty.Requested != "" || approved("", "").Covers(empty) {
		t.Fatalf("an unparsable list: %+v", empty)
	}
}

func TestPreinstallCovers(t *testing.T) {
	asks := AppPermissions{Origin: "https://a.test", Requested: "notifications read write"}
	p := func(requested, granted PermissionSet) *AppPreinstall {
		return &AppPreinstall{Origin: "https://a.test", Requested: requested, Granted: granted}
	}
	for name, c := range map[string]struct {
		p    *AppPreinstall
		want bool
	}{
		"notifications withheld":      {p("notifications read write", "read write"), true},
		"notifications granted":       {p("notifications read write", "notifications read write"), true},
		"a required name not granted": {p("notifications read write", "notifications read"), false},
		"an unrequested name granted": {p("notifications read write", "import read write"), false},
		"a different requested set":   {p("read write", "read write"), false},
		"no operator approval":        {nil, false},
	} {
		if got := c.p.Covers(asks); got != c.want {
			t.Errorf("%s: Covers = %v, want %v", name, got, c.want)
		}
	}
}

func TestAppGrant(t *testing.T) {
	requested := NewPermissionSet(PermissionRead, PermissionWrite, PermissionNotifications)
	if got, err := AppGrant(requested, nil); err != nil || got != "read write" {
		t.Fatalf("no grant: %q, %v", got, err)
	}
	if got, err := AppGrant(requested, []string{"notifications"}); err != nil || got != "notifications read write" {
		t.Fatalf("notifications: %q, %v", got, err)
	}
	for _, grant := range [][]string{{"write"}, {"import"}, {"admin"}, {""}} {
		if _, err := AppGrant(requested, grant); err == nil {
			t.Errorf("grant %q was accepted", grant)
		}
	}
	if _, err := AppGrant(NewPermissionSet(PermissionRead), []string{"notifications"}); err == nil {
		t.Error("an unrequested optional name was granted")
	}
}

func TestAppManifest_LocalizedName(t *testing.T) {
	m := AppManifest{
		Name: "Share", Names: map[string]string{"ru": "Р"},
		Description: "Publish", Descriptions: map[string]string{"ru": "О"},
	}
	if m.LocalizedName("ru") != "Р" || m.LocalizedName("de") != "Share" {
		t.Fatalf("LocalizedName: ru=%q de=%q", m.LocalizedName("ru"), m.LocalizedName("de"))
	}
	if m.LocalizedDescription("ru") != "О" || m.LocalizedDescription("de") != "Publish" {
		t.Fatalf("LocalizedDescription: ru=%q de=%q", m.LocalizedDescription("ru"), m.LocalizedDescription("de"))
	}
}

func TestParseAppManifest_Issuers(t *testing.T) {
	// Labels of at most 63 bytes, 200 bytes in all.
	long := "https://" + strings.Repeat(strings.Repeat("a", 47)+".", 3) + strings.Repeat("b", AppIssuerMaxBytes-len("https://")-3*48)
	eleven := make([]string, 11)
	for i := range eleven {
		eleven[i] = `"https://e` + strconv.Itoa(i) + `.example.test"`
	}
	for name, c := range map[string]struct {
		issuers string
		ok      bool
		want    []string
	}{
		"absent":        {"", true, nil},
		"null":          {"null", true, nil},
		"one":           {`["https://app.econumo.com"]`, true, []string{"https://app.econumo.com"}},
		"with a port":   {`["https://econumo.example.test:8443"]`, true, []string{"https://econumo.example.test:8443"}},
		"loopback http": {`["http://localhost:8181", "http://127.0.0.1:8181", "http://[::1]:8181"]`, true, nil},
		"ten":           {"[" + strings.Join(eleven[:10], ",") + "]", true, nil},
		"200 bytes":     {`["` + long + `"]`, true, nil},
		"empty list":    {"[]", false, nil},
		"eleven":        {"[" + strings.Join(eleven, ",") + "]", false, nil},
		"201 bytes":     {`["` + long + `a"]`, false, nil},
		"duplicate":     {`["https://a.example.test", "https://a.example.test"]`, false, nil},
		"public http":   {`["http://econumo.example.test"]`, false, nil},
		"a path":        {`["https://econumo.example.test/"]`, false, nil},
		"a deeper path": {`["https://econumo.example.test/app"]`, false, nil},
		"a query":       {`["https://econumo.example.test?x=1"]`, false, nil},
		"upper case":    {`["https://Econumo.example.test"]`, false, nil},
		"default port":  {`["https://econumo.example.test:443"]`, false, nil},
		"no scheme":     {`["econumo.example.test"]`, false, nil},
		"wildcard":      {`["https://*.example.test"]`, false, nil},
		"user info":     {`["https://me@econumo.example.test"]`, false, nil},
		"empty string":  {`[""]`, false, nil},
		"not a list":    {`"https://app.econumo.com"`, false, nil},
		"not strings":   {`[1]`, false, nil},
		"ftp":           {`["ftp://econumo.example.test"]`, false, nil},
	} {
		m, err := ParseAppManifest([]byte(manifestWith("issuers", c.issuers)))
		if c.ok != (err == nil) {
			t.Errorf("%s: err = %v, want ok=%v", name, err, c.ok)
			continue
		}
		if c.ok && c.want != nil && !slices.Equal(m.Issuers, c.want) {
			t.Errorf("%s: issuers = %v", name, m.Issuers)
		}
	}
}

func TestAppManifest_AllowsIssuer(t *testing.T) {
	open := AppManifest{}
	if !open.AllowsIssuer("https://a.example.test") || !open.AllowsIssuer("") {
		t.Fatal("no issuers allows every server")
	}
	listed := AppManifest{Issuers: []string{"https://a.example.test"}}
	if !listed.AllowsIssuer("https://a.example.test") || listed.AllowsIssuer("https://b.example.test") || listed.AllowsIssuer("") {
		t.Fatal("a list allows only its servers")
	}
	if key, ok := CanonicalIssuer("https://A.example.test:443"); !ok || key != "https://a.example.test" {
		t.Fatalf("CanonicalIssuer = %q %v", key, ok)
	}
}

func TestParseAppManifest_Offline(t *testing.T) {
	for value, want := range map[string]bool{"": false, "null": false, "false": false, "true": true} {
		m, err := ParseAppManifest([]byte(manifestWith("offline", value)))
		if err != nil || m.Offline != want {
			t.Errorf("offline %q: Offline %v err %v, want %v", value, m.Offline, err, want)
		}
	}
	for _, value := range []string{`"yes"`, `1`, `"true"`} {
		if _, err := ParseAppManifest([]byte(manifestWith("offline", value))); !errors.Is(err, ErrAppManifestInvalid) {
			t.Errorf("offline %s: err = %v, want ErrAppManifestInvalid", value, err)
		}
	}
}

func TestParseAppManifest_PageNotUnderWellKnown(t *testing.T) {
	for _, page := range []string{"/.well-known", "/.well-known/", "/.well-known/x", "/./.well-known/x", "/%2ewell-known/x",
		"/%2e/.well-known/x", "/%252ewell-known/x", "/.well-known%2fx", "/.well-known?x", "//.well-known/x",
		"/%2f.well-known/x", "/%252ewell-known/%25FF"} {
		if _, err := ParseAppManifest([]byte(manifestWith("page", strconv.Quote(page)))); !errors.Is(err, ErrAppManifestInvalid) {
			t.Errorf("page %q: err = %v, want ErrAppManifestInvalid", page, err)
		}
	}
	for _, page := range []string{"/well-known", "/a/.well-known", "/a/.well-known/x", "/.well-knownx", "/x?p=/.well-known/x", "/100%25"} {
		if _, err := ParseAppManifest([]byte(manifestWith("page", strconv.Quote(page)))); err != nil {
			t.Errorf("page %q: %v", page, err)
		}
	}
	if _, err := ParseAppManifest([]byte(manifestWith("logo", `"/.well-known/logo.svg"`))); err != nil {
		t.Errorf("a logo under /.well-known/ is refused: %v", err)
	}
}

func TestParseAppManifest_DataDeletion(t *testing.T) {
	for _, p := range []string{"/econumo/delete", "/.well-known/econumo-delete"} {
		m, err := ParseAppManifest([]byte(manifestWith("dataDeletion", strconv.Quote(p))))
		if err != nil || m.DataDeletion != p {
			t.Errorf("dataDeletion %q: got %q err %v", p, m.DataDeletion, err)
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var back AppManifest
		if err := json.Unmarshal(raw, &back); err != nil || back.DataDeletion != p {
			t.Errorf("dataDeletion %q lost on re-marshal: %s", p, raw)
		}
	}
	for _, p := range []string{"econumo", "//x", "/a?b", "/a#b", "/../x"} {
		if _, err := ParseAppManifest([]byte(manifestWith("dataDeletion", strconv.Quote(p)))); !errors.Is(err, ErrAppManifestInvalid) {
			t.Errorf("dataDeletion %q: err = %v, want ErrAppManifestInvalid", p, err)
		}
	}
	m, err := ParseAppManifest([]byte(manifestWith("dataDeletion", "")))
	if err != nil || m.DataDeletion != "" {
		t.Errorf("absent: got %q err %v", m.DataDeletion, err)
	}
}

func TestAppManifestMCP(t *testing.T) {
	plain, err := ParseAppManifest([]byte(manifestWith("mcp", "")))
	if err != nil || plain.MCP != "" {
		t.Fatalf("absent: got %q err %v", plain.MCP, err)
	}
	for _, p := range []string{"/mcp", "/api/mcp", "/v1.0/mcp_x~y-z"} {
		m, err := ParseAppManifest([]byte(manifestWith("mcp", strconv.Quote(p))))
		if err != nil || m.MCP != p {
			t.Errorf("mcp %q: got %q err %v", p, m.MCP, err)
			continue
		}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var back AppManifest
		if err := json.Unmarshal(raw, &back); err != nil || back.MCP != p {
			t.Errorf("mcp %q lost on re-marshal: %s", p, raw)
		}
		const origin = "https://checklists.example"
		if m.Asks(origin) != plain.Asks(origin) {
			t.Errorf("mcp %q changes what the user approves", p)
		}
	}
	for _, p := range []string{"/", "mcp", "//x/mcp", "/../mcp", "/mcp?x=1", "/mcp#a", "/.well-known/mcp", "https://x/mcp",
		"/.", "/./mcp", "/mcp/", "/a//b", "/m cp", "/mcp%20x", "/mcpé", "/" + strings.Repeat("a", AppPathMax)} {
		if _, err := ParseAppManifest([]byte(manifestWith("mcp", strconv.Quote(p)))); !errors.Is(err, ErrAppManifestInvalid) {
			t.Errorf("mcp %q: err = %v, want ErrAppManifestInvalid", p, err)
		}
	}
}
