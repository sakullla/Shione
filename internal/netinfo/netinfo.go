// Package netinfo creates user-facing descriptions without exposing host addresses.
package netinfo

import (
	"fmt"
	mmdb "github.com/oschwald/maxminddb-golang"
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
	"net"
	"net/netip"
	"regexp"
	"strings"
)

// Databases is one immutable pair of geo databases. The zero value has no
// databases and only formats the addresses it is given.
type Databases struct{ country, asn *mmdb.Reader }

// Open loads the given database files; an empty path skips that database.
// Long-running services should prefer Manager, which also falls back to
// downloaded and image databases and refreshes them.
func Open(countryPath, asnPath string) (Databases, error) {
	var d Databases
	for _, entry := range []struct {
		path string
		kind string
		db   **mmdb.Reader
	}{{countryPath, KindCountry, &d.country}, {asnPath, KindASN, &d.asn}} {
		if entry.path == "" {
			continue
		}
		reader, err := openDatabase(entry.path, entry.kind)
		if err != nil {
			return d, err
		}
		*entry.db = reader
	}
	return d, nil
}

// HasCountry reports whether a country database is loaded.
func (d Databases) HasCountry() bool { return d.country != nil }

// HasASN reports whether an ASN database is loaded.
func (d Databases) HasASN() bool { return d.asn != nil }

type Network struct {
	Family       string `json:"family"`
	Country      string `json:"country,omitempty"`
	ASN          uint32 `json:"asn,omitempty"`
	Organization string `json:"organization,omitempty"`
	Detail       string `json:"detail,omitempty"`
	CIDR         string `json:"cidr"`
}

func (n Network) String() string {
	parts := []string{}
	if n.Country != "" {
		parts = append(parts, Region(n.Country))
	} else {
		parts = append(parts, "地区未知")
	}
	if n.ASN > 0 {
		parts = append(parts, fmt.Sprintf("AS%d", n.ASN))
	}
	if n.CIDR != "" {
		parts = append(parts, n.CIDR)
	}
	return strings.Join(parts, " · ")
}

// Report the canonical network prefix with host bits cleared.
func (d Databases) Describe(ip netip.Addr, country string) Network {
	ip = ip.Unmap().WithZone("")
	n := Network{Family: "IPv6", Country: country}
	bits := 48
	if ip.Is4() {
		n.Family = "IPv4"
		bits = 24
	}
	prefix := netip.PrefixFrom(ip, bits).Masked()
	n.CIDR = prefix.String()
	addr := net.IP(ip.AsSlice())
	if n.Country == "未知" || n.Country == "XX" {
		n.Country = ""
	}
	if d.country != nil && n.Country == "" {
		var row struct {
			City struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"city"`
			Subdivisions []struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"subdivisions"`
			Country struct {
				ISO string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
			Registered struct {
				ISO string `maxminddb:"iso_code"`
			} `maxminddb:"registered_country"`
		}
		if err := d.country.Lookup(addr, &row); err == nil {
			// meta-rules-dat country.mmdb may carry lower-case codes or list
			// names such as PRIVATE; only real country codes are kept.
			n.Country = tagCountry(row.Country.ISO)
			if n.Country == "" {
				n.Country = tagCountry(row.Registered.ISO)
			}
			var areas []string
			for _, sub := range row.Subdivisions {
				if name := placeName(sub.Names); name != "" {
					areas = append(areas, name)
				}
			}
			if city := placeName(row.City.Names); city != "" && (len(areas) == 0 || areas[len(areas)-1] != city) {
				areas = append(areas, city)
			}
			n.Detail = strings.Join(areas, " · ")
		} else {
			// Meta-geoip0 stores a single country as a string and tagged ranges as arrays.
			var value any
			if d.country.Lookup(addr, &value) == nil {
				switch v := value.(type) {
				case string:
					n.Country = tagCountry(v)
				case []any:
					for _, tag := range v {
						if s, ok := tag.(string); ok {
							if iso := tagCountry(s); iso != "" {
								n.Country = iso
								break
							}
						}
					}
				}
			}
		}
	}
	if d.asn != nil {
		var row struct {
			Number uint32 `maxminddb:"autonomous_system_number"`
			Org    string `maxminddb:"autonomous_system_organization"`
		}
		if d.asn.Lookup(addr, &row) == nil {
			n.ASN = row.Number
			n.Organization = row.Org
			if n.Organization == fmt.Sprintf("AS%d", n.ASN) {
				n.Organization = ""
			}
		}
	}
	return n
}

func placeName(names map[string]string) string {
	if s := names["zh-CN"]; s != "" {
		return s
	}
	return names["en"]
}
func tagCountry(tag string) string {
	tag = strings.ToUpper(tag)
	if len(tag) == 2 && tag[0] >= 'A' && tag[0] <= 'Z' && tag[1] >= 'A' && tag[1] <= 'Z' && tag != "XX" {
		return tag
	}
	return ""
}

var ipv6Tokens = regexp.MustCompile(`[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]+(%[[:alnum:]_.-]+)?`)
var ipv4Tokens = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)

// Mask accepts address literals embedded in URLs, errors, labels and socket endpoints.
func Mask(s string) string {
	s = ipv6Tokens.ReplaceAllStringFunc(s, func(raw string) string {
		v := strings.TrimRight(raw, ".")
		// A label ending in a hex digit (e.g. "node:") may adjoin the address.
		for start := 0; start < len(v); {
			if ip, err := netip.ParseAddr(v[start:]); err == nil && ip.Is6() {
				label := "〔IPv6〕"
				if ip.Unmap().Is4() {
					label = "〔IPv4〕"
				}
				return v[:start] + label + raw[len(v):]
			}
			next := strings.IndexByte(v[start:], ':')
			if next < 0 {
				break
			}
			start += next + 1
		}
		return raw
	})
	return ipv4Tokens.ReplaceAllStringFunc(s, func(v string) string {
		if _, err := netip.ParseAddr(v); err == nil {
			return "〔IPv4〕"
		}
		return v
	})
}

func Flag(code string) string {
	code = tagCountry(code)
	if code == "" {
		return ""
	}
	r, err := language.ParseRegion(code)
	if err != nil || !r.IsCountry() {
		return ""
	}
	return string([]rune{0x1f1e6 + rune(code[0]-'A'), 0x1f1e6 + rune(code[1]-'A')})
}
func Region(code string) string {
	flag := Flag(code)
	if flag == "" {
		return code
	}
	r, _ := language.ParseRegion(code)
	return flag + " " + display.Chinese.Regions().Name(r)
}
